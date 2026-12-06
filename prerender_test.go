package static_test

import (
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"regexp"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/andybalholm/brotli"
	"github.com/fletchhq/fletch/router/secure"
	"github.com/fletchhq/static"
)

var padding = strings.Repeat("<p>Prerendered pages compress well because layouts repeat.</p>", 40)

// hybridApp puts the prerender middleware inside secure.New, the order
// app.Use gives on a Fletch app.
func hybridApp(a *testApp, pre *static.Prerenderer) {
	cfg := secure.Default()
	cfg.CSP = map[string][]string{
		"default-src": {"'self'"},
		"script-src":  {"'self'", secure.NonceSource},
		"style-src":   {"'self'", secure.NonceSource},
	}
	a.h = secure.New(cfg)(pre.Middleware()(a.r))
}

// counted registers a nonce'd page and counts the renders the engine makes.
func counted(a *testApp, path string, n *atomic.Int32, body func() string) {
	a.html("", path, func(r *http.Request) string {
		if static.Exporting(r.Context()) {
			n.Add(1)
		}
		return doc(r, "", body()+padding)
	})
}

func send(h http.Handler, method, target string, hdr ...string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, nil)
	for i := 0; i+1 < len(hdr); i += 2 {
		req.Header.Add(hdr[i], hdr[i+1])
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func warm(t *testing.T, pre *static.Prerenderer) {
	t.Helper()
	if err := pre.Warm(context.Background()); err != nil {
		t.Fatalf("Warm: %v", err)
	}
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var r io.Reader = rec.Body
	switch enc := rec.Header().Get("Content-Encoding"); enc {
	case "br":
		r = brotli.NewReader(rec.Body)
	case "gzip":
		zr, err := gzip.NewReader(rec.Body)
		if err != nil {
			t.Fatal(err)
		}
		r = zr
	case "":
	default:
		t.Fatalf("unexpected Content-Encoding %q", enc)
	}
	b, err := io.ReadAll(r)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPrerenderServesSnapshotsWithETagAndEncodings(t *testing.T) {
	a := &testApp{r: newApp().r}
	var renders atomic.Int32
	counted(a, "/pricing", &renders, func() string { return "<h1>Pricing</h1>" })
	a.r.Handle(http.MethodGet, "/max-age", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Cache-Control", "public, max-age=60")
		fmt.Fprint(w, doc(r, "", "max-age"))
	}))
	pre := static.Prerender(a, static.Routes("/pricing", "/max-age"))
	hybridApp(a, pre)
	warm(t, pre)

	id := send(a.Handler(), http.MethodGet, "/pricing")
	if id.Code != http.StatusOK || id.Header().Get("Content-Encoding") != "" {
		t.Fatalf("identity: %d %q", id.Code, id.Header().Get("Content-Encoding"))
	}
	body := id.Body.String()
	sum := sha256.Sum256([]byte(body))
	wantTag := `"sha256-` + base64.StdEncoding.EncodeToString(sum[:]) + `"`
	if got := id.Header().Get("ETag"); got != wantTag {
		t.Fatalf("ETag = %s, want %s", got, wantTag)
	}
	if got := id.Header().Get("Cache-Control"); got != "public, max-age=0, must-revalidate" {
		t.Errorf("default Cache-Control = %q", got)
	}

	for _, tc := range []struct{ accept, want string }{
		{"gzip, deflate, br", "br"},
		{"gzip", "gzip"},
		{"br;q=0, gzip", "gzip"},
		{"identity", ""},
		{"*", "br"},
	} {
		rec := send(a.Handler(), http.MethodGet, "/pricing", "Accept-Encoding", tc.accept)
		if got := rec.Header().Get("Content-Encoding"); got != tc.want {
			t.Errorf("Accept-Encoding %q: Content-Encoding %q, want %q", tc.accept, got, tc.want)
		}
		if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
			t.Errorf("Accept-Encoding %q: Vary = %q", tc.accept, rec.Header().Get("Vary"))
		}
		if rec.Header().Get("ETag") != wantTag {
			t.Errorf("Accept-Encoding %q: ETag = %q", tc.accept, rec.Header().Get("ETag"))
		}
		if got := decode(t, rec); got != body {
			t.Errorf("Accept-Encoding %q: decoded body differs from identity", tc.accept)
		}
		if tc.want != "" && rec.Body.Len() >= len(body) {
			t.Errorf("Accept-Encoding %q: %d bytes is not smaller than %d", tc.accept, rec.Body.Len(), len(body))
		}
	}

	head := send(a.Handler(), http.MethodHead, "/pricing", "Accept-Encoding", "br")
	if head.Code != http.StatusOK || head.Body.Len() != 0 || head.Header().Get("Content-Encoding") != "br" || head.Header().Get("Content-Length") == "" {
		t.Errorf("HEAD: %d, %d body bytes, headers %v", head.Code, head.Body.Len(), head.Header())
	}

	for _, inm := range []string{wantTag, "W/" + wantTag, `"other", ` + wantTag, "*"} {
		rec := send(a.Handler(), http.MethodGet, "/pricing", "If-None-Match", inm, "Accept-Encoding", "gzip")
		if rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
			t.Fatalf("If-None-Match %s: %d with %d body bytes", inm, rec.Code, rec.Body.Len())
		}
		for _, h := range []string{"ETag", "Cache-Control", "Vary"} {
			if rec.Header().Get(h) == "" {
				t.Errorf("If-None-Match %s: 304 has no %s", inm, h)
			}
		}
	}
	if rec := send(a.Handler(), http.MethodGet, "/pricing", "If-None-Match", `"sha256-stale"`); rec.Code != http.StatusOK {
		t.Errorf("non-matching If-None-Match: %d", rec.Code)
	}

	if got := send(a.Handler(), http.MethodGet, "/max-age").Header().Get("Cache-Control"); got != "public, max-age=60" {
		t.Errorf("route Cache-Control = %q, want it kept", got)
	}
	if n := renders.Load(); n != 1 {
		t.Errorf("/pricing rendered %d times, want 1 (at Warm)", n)
	}
}

func TestPrerenderCSPReplacesRequestNonce(t *testing.T) {
	a := &testApp{r: newApp().r}
	const script = `document.documentElement.dataset.theme="dark"`
	a.html("", "/", plainDoc("<h1>home</h1>"))
	pre := static.Prerender(a)
	hybridApp(a, pre)
	warm(t, pre)

	sum := sha256.Sum256([]byte(script))
	hash := "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
	for range 3 {
		rec := send(a.Handler(), http.MethodGet, "/")
		csp := rec.Header().Values("Content-Security-Policy")
		if len(csp) != 1 {
			t.Fatalf("Content-Security-Policy values = %q, want exactly one", csp)
		}
		if strings.Contains(csp[0], "nonce-") {
			t.Fatalf("snapshot shipped secure.New's request nonce: %s", csp[0])
		}
		if !strings.Contains(csp[0], "script-src 'self' "+hash) {
			t.Fatalf("CSP %q lacks the script hash %s", csp[0], hash)
		}
		if strings.Contains(rec.Body.String(), "nonce=") {
			t.Fatal("snapshot body still has a nonce attribute")
		}
		if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
			t.Errorf("secure.New's other headers are lost: %v", rec.Header())
		}
	}

	live := send(a.Handler(), http.MethodGet, "/", "Authorization", "Bearer x")
	m := regexp.MustCompile(`'nonce-([^']+)'`).FindStringSubmatch(live.Header().Get("Content-Security-Policy"))
	if m == nil || !strings.Contains(live.Body.String(), `nonce="`+m[1]+`"`) {
		t.Fatalf("live response should carry its own matching nonce: %q", live.Header().Get("Content-Security-Policy"))
	}
}

func TestPrerenderBypassesPerUserRequests(t *testing.T) {
	a := &testApp{r: newApp().r}
	var live atomic.Int32
	a.html("", "/pricing", func(r *http.Request) string {
		if !static.Exporting(r.Context()) {
			live.Add(1)
		}
		return doc(r, "", "pricing")
	})
	a.r.Handle(http.MethodPost, "/pricing", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		live.Add(1)
	}))
	pre := static.Prerender(a,
		static.SkipCookies("fletch_session", "session", "app_sid"),
		static.SkipRequest(func(r *http.Request) bool { return r.Header.Get("X-Preview") != "" }),
	)
	hybridApp(a, pre)
	warm(t, pre)

	if send(a.Handler(), http.MethodGet, "/pricing"); live.Load() != 0 {
		t.Fatal("an anonymous GET reached the live handler")
	}
	cases := []struct {
		name   string
		method string
		target string
		hdr    []string
	}{
		{"Authorization", http.MethodGet, "/pricing", []string{"Authorization", "Bearer t"}},
		{"fletch_session cookie", http.MethodGet, "/pricing", []string{"Cookie", "fletch_session=abc"}},
		{"session cookie", http.MethodGet, "/pricing", []string{"Cookie", "theme=dark; session=abc"}},
		{"configured cookie", http.MethodGet, "/pricing", []string{"Cookie", "app_sid=1"}},
		{"SkipRequest", http.MethodGet, "/pricing", []string{"X-Preview", "1"}},
		{"query string", http.MethodGet, "/pricing?ref=x", nil},
		{"POST", http.MethodPost, "/pricing", nil},
	}
	for _, tc := range cases {
		before := live.Load()
		rec := send(a.Handler(), tc.method, tc.target, tc.hdr...)
		if live.Load() != before+1 {
			t.Errorf("%s: served from the cache (status %d)", tc.name, rec.Code)
		}
		if rec.Header().Get("ETag") != "" {
			t.Errorf("%s: live response carries the snapshot ETag", tc.name)
		}
	}
	if send(a.Handler(), http.MethodGet, "/pricing", "Cookie", "theme=dark"); live.Load() != int32(len(cases)) {
		t.Error("an unrelated cookie bypassed the cache")
	}
}

func TestPrerenderSetCookieFailsWarm(t *testing.T) {
	a := &testApp{r: newApp().r}
	a.html("", "/", plainDoc("home"))
	a.r.Handle(http.MethodGet, "/cart", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.SetCookie(w, &http.Cookie{Name: "cart", Value: "1"})
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, doc(r, "", "cart"))
	}))
	pre := static.Prerender(a)
	hybridApp(a, pre)
	err := pre.Warm(context.Background())
	var pe *static.PrerenderError
	if !errors.As(err, &pe) || !errors.Is(err, static.ErrExport) {
		t.Fatalf("Warm = %v, want a *PrerenderError", err)
	}
	if len(pe.Diagnostics) != 1 || pe.Diagnostics[0].Code != static.CodeSetCookie || pe.Diagnostics[0].Path != "/cart" {
		t.Fatalf("diagnostics = %+v, want one S003 on /cart", pe.Diagnostics)
	}
	if rec := send(a.Handler(), http.MethodGet, "/cart"); rec.Header().Get("Set-Cookie") == "" || rec.Header().Get("ETag") != "" {
		t.Error("/cart must be served live with its cookie")
	}

	// Routes leaves the cookie page out, so it no longer fails boot.
	ok := static.Prerender(a, static.Routes("/"))
	if err := ok.Warm(context.Background()); err != nil {
		t.Fatalf("Warm with Routes(\"/\"): %v", err)
	}
}

func TestPrerenderLiveMarkupFailsWarm(t *testing.T) {
	a := &testApp{r: newApp().r}
	a.html("", "/counter", plainDoc(`<div data-f-live="c1">0</div>`))
	pre := static.Prerender(a)
	hybridApp(a, pre)
	var pe *static.PrerenderError
	if err := pre.Warm(context.Background()); !errors.As(err, &pe) || pe.Diagnostics[0].Code != static.CodeLive {
		t.Fatalf("Warm = %v, want S001", err)
	}
}

func TestPrerenderNeverCachesPerUserResponses(t *testing.T) {
	for _, tc := range []struct {
		name, header, value string
	}{
		{"private", "Cache-Control", "private, max-age=0"},
		{"no-store", "Cache-Control", "no-store"},
		{"Vary Cookie", "Vary", "Accept-Language, Cookie"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for _, mode := range []static.WarmMode{static.AtBoot, static.Lazy} {
				a := &testApp{r: newApp().r}
				var live atomic.Int32
				a.r.Handle(http.MethodGet, "/me", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if !static.Exporting(r.Context()) {
						live.Add(1)
					}
					w.Header().Set("Content-Type", "text/html")
					w.Header().Set(tc.header, tc.value)
					fmt.Fprint(w, doc(r, "", "me"))
				}))
				var reported []string
				var mu sync.Mutex
				pre := static.Prerender(a, static.Warm(mode), static.WithErrorReporter(func(path string, err error) {
					mu.Lock()
					defer mu.Unlock()
					reported = append(reported, path+": "+err.Error())
				}))
				hybridApp(a, pre)
				warm(t, pre)
				for i := range 3 {
					if rec := send(a.Handler(), http.MethodGet, "/me"); rec.Header().Get("ETag") != "" {
						t.Fatalf("mode %d request %d: served from a snapshot", mode, i)
					}
				}
				if live.Load() != 3 {
					t.Errorf("mode %d: live handler ran %d times, want 3", mode, live.Load())
				}
				mu.Lock()
				if len(reported) != 1 || !strings.Contains(reported[0], "/me: static: S009") {
					t.Errorf("mode %d: reported %q, want one S009 on /me", mode, reported)
				}
				mu.Unlock()
			}
		})
	}
}

func TestPrerenderLazyRendersOncePerPath(t *testing.T) {
	a := &testApp{r: newApp().r}
	var renders atomic.Int32
	release := make(chan struct{})
	a.html("", "/docs", func(r *http.Request) string {
		if static.Exporting(r.Context()) {
			renders.Add(1)
			<-release
		}
		return doc(r, "", "docs")
	})
	pre := static.Prerender(a, static.Warm(static.Lazy))
	hybridApp(a, pre)
	warm(t, pre)
	if renders.Load() != 0 {
		t.Fatal("Lazy rendered at Warm")
	}

	var wg sync.WaitGroup
	tags := make([]string, 32)
	for i := range tags {
		wg.Go(func() { tags[i] = send(a.Handler(), http.MethodGet, "/docs").Header().Get("ETag") })
	}
	waitFor(t, func() bool { return renders.Load() >= 1 })
	close(release)
	wg.Wait()
	if n := renders.Load(); n != 1 {
		t.Fatalf("32 concurrent first requests rendered %d times, want 1", n)
	}
	for i, tag := range tags {
		if tag == "" || tag != tags[0] {
			t.Fatalf("request %d: ETag %q, want the shared snapshot's", i, tag)
		}
	}
}

func TestPrerenderRevalidateIsSingleFlightAndKeepsStale(t *testing.T) {
	a := &testApp{r: newApp().r}
	var renders, version atomic.Int32
	var fail, block atomic.Bool
	version.Store(1)
	gate := make(chan struct{})
	a.r.Handle(http.MethodGet, "/blog", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if static.Exporting(r.Context()) {
			renders.Add(1)
			if block.Load() {
				<-gate
			}
		}
		if fail.Load() {
			http.Error(w, "db down", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, "<p>v%d</p>%s", version.Load(), padding)
	}))
	errs := make(chan error, 16)
	const ttl = 300 * time.Millisecond
	pre := static.Prerender(a, static.Revalidate(ttl), static.WithErrorReporter(func(path string, err error) {
		errs <- fmt.Errorf("%s: %w", path, err)
	}))
	hybridApp(a, pre)
	warm(t, pre)

	body := func() string { return send(a.Handler(), http.MethodGet, "/blog").Body.String() }
	burst := func(want string) {
		t.Helper()
		var wg sync.WaitGroup
		var wrong atomic.Int32
		for range 64 {
			wg.Go(func() {
				if !strings.HasPrefix(body(), want) {
					wrong.Add(1)
				}
			})
		}
		wg.Wait()
		if wrong.Load() > 0 {
			t.Fatalf("%d of 64 readers did not get %s", wrong.Load(), want)
		}
	}

	block.Store(true)
	version.Store(2)
	time.Sleep(ttl + 20*time.Millisecond)
	burst("<p>v1</p>") // stale is served while the refresh is blocked
	waitFor(t, func() bool { return renders.Load() == 2 })
	burst("<p>v1</p>")
	if n := renders.Load(); n != 2 {
		t.Fatalf("revalidation rendered %d extra times, want 1", n-1)
	}
	close(gate)
	waitFor(t, func() bool { return strings.HasPrefix(body(), "<p>v2</p>") })
	block.Store(false)

	fail.Store(true)
	version.Store(3)
	time.Sleep(ttl + 20*time.Millisecond)
	burst("<p>v2</p>")
	select {
	case err := <-errs:
		var pe *static.PrerenderError
		if !errors.As(err, &pe) || pe.Diagnostics[0].Code != static.CodeStatus || !strings.HasPrefix(err.Error(), "/blog: ") {
			t.Fatalf("reported %v, want S004 on /blog", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("a failed re-render was not reported")
	}
	burst("<p>v2</p>")
	if n := renders.Load(); n != 3 {
		t.Fatalf("renders = %d after the failed refresh, want 3 (the stale snapshot waits another period)", n)
	}
}

func TestPrerenderInvalidateAndRefresh(t *testing.T) {
	a := &testApp{r: newApp().r}
	var renders atomic.Int32
	var title atomic.Value
	title.Store("first")
	posts := []string{"hello"}
	counted(a, "/blog", &renders, func() string { return "<h1>" + title.Load().(string) + "</h1>" })
	a.html("blog.show", "/blog/{slug}", func(r *http.Request) string {
		if static.Exporting(r.Context()) {
			renders.Add(1)
		}
		return doc(r, "", "post "+r.PathValue("slug"))
	})
	var appRenders atomic.Int32
	counted(a, "/app", &appRenders, func() string { return "dashboard" })
	pre := static.Prerender(a,
		static.Routes("/blog", "/blog/*"),
		static.Paths("blog.show", func(context.Context) ([]static.Params, error) {
			var out []static.Params
			for _, s := range posts {
				out = append(out, static.Params{"slug": s})
			}
			return out, nil
		}),
		static.Warm(static.AtBoot),
		static.Revalidate(0),
	)
	hybridApp(a, pre)
	warm(t, pre)
	if n := renders.Load(); n != 2 {
		t.Fatalf("Warm rendered %d pages, want /blog and /blog/hello", n)
	}
	for range 2 {
		send(a.Handler(), http.MethodGet, "/app")
	}
	if appRenders.Load() != 0 {
		t.Fatal("/app is outside Routes but was prerendered")
	}

	title.Store("second")
	if !strings.Contains(send(a.Handler(), http.MethodGet, "/blog").Body.String(), "first") {
		t.Fatal("/blog changed before Invalidate")
	}
	pre.Invalidate("/blog", "/blog/new-post", "/elsewhere")
	if !strings.Contains(send(a.Handler(), http.MethodGet, "/blog").Body.String(), "second") {
		t.Fatal("/blog not re-rendered after Invalidate")
	}
	newPost := send(a.Handler(), http.MethodGet, "/blog/new-post")
	if !strings.Contains(newPost.Body.String(), "post new-post") || newPost.Header().Get("ETag") == "" {
		t.Fatalf("a new post matching Routes should join the plan: %d %q", newPost.Code, newPost.Header().Get("ETag"))
	}
	before := renders.Load()
	send(a.Handler(), http.MethodGet, "/blog/new-post")
	send(a.Handler(), http.MethodGet, "/blog")
	if renders.Load() != before {
		t.Fatal("snapshots made after Invalidate are not reused")
	}

	title.Store("third")
	posts = []string{"hello", "again"}
	if err := pre.Refresh(context.Background()); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(send(a.Handler(), http.MethodGet, "/blog").Body.String(), "third") {
		t.Fatal("Refresh did not re-render /blog")
	}
	if rec := send(a.Handler(), http.MethodGet, "/blog/again"); rec.Header().Get("ETag") == "" {
		t.Fatal("Refresh did not re-plan Paths")
	}
}

func TestPrerenderInvalidateDuringReadsIsRaceFree(t *testing.T) {
	a := &testApp{r: newApp().r}
	var renders atomic.Int32
	for _, p := range []string{"/", "/a", "/b"} {
		counted(a, p, &renders, func() string { return p })
	}
	pre := static.Prerender(a)
	hybridApp(a, pre)
	warm(t, pre)
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			for ctx.Err() == nil {
				p := []string{"/", "/a", "/b"}[i%3]
				if rec := send(a.Handler(), http.MethodGet, p); rec.Code != http.StatusOK {
					t.Errorf("GET %s: %d", p, rec.Code)
					return
				}
			}
		})
	}
	wg.Go(func() {
		for ctx.Err() == nil {
			pre.Invalidate("/a")
			if err := pre.Refresh(ctx); err != nil && ctx.Err() == nil {
				t.Errorf("Refresh: %v", err)
			}
		}
	})
	wg.Wait()
}

func waitFor(t *testing.T, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !cond() {
		if time.Now().After(deadline) {
			t.Fatal("condition not met within 5s")
		}
		time.Sleep(2 * time.Millisecond)
	}
}

// fakeTopic has the shape of pubsub.TypedTopic[static.Invalidation]: each
// publish reaches every subscriber, as a broadcast does across nodes.
type fakeTopic struct {
	mu   sync.Mutex
	subs map[int]func(static.Invalidation)
	next int
}

func (f *fakeTopic) Subscribe(_ context.Context, fn func(static.Invalidation)) (func(), error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if f.subs == nil {
		f.subs = map[int]func(static.Invalidation){}
	}
	id := f.next
	f.next++
	f.subs[id] = fn
	return func() {
		f.mu.Lock()
		defer f.mu.Unlock()
		delete(f.subs, id)
	}, nil
}

func (f *fakeTopic) Publish(_ context.Context, m static.Invalidation) error {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, fn := range f.subs {
		fn(m)
	}
	return nil
}

func TestInvalidateOnFansOutToEveryNode(t *testing.T) {
	topic := &fakeTopic{}
	var title atomic.Value
	title.Store("old")
	type node struct {
		app    *testApp
		cancel func()
	}
	var nodes []node
	for range 3 {
		a := &testApp{r: newApp().r}
		var n atomic.Int32
		counted(a, "/pricing", &n, func() string { return title.Load().(string) })
		pre := static.Prerender(a)
		hybridApp(a, pre)
		warm(t, pre)
		cancel, err := static.InvalidateOn(context.Background(), topic, pre)
		if err != nil {
			t.Fatal(err)
		}
		nodes = append(nodes, node{a, cancel})
	}
	title.Store("new")
	nodes[2].cancel()
	if err := topic.Publish(context.Background(), static.Invalidation{Paths: []string{"/pricing"}}); err != nil {
		t.Fatal(err)
	}
	for i, n := range nodes {
		got := send(n.app.Handler(), http.MethodGet, "/pricing").Body.String()
		want := "new"
		if i == 2 {
			want = "old"
		}
		if !strings.Contains(got, "<body>"+want) {
			t.Errorf("node %d serves %q, want %s", i, got[:min(len(got), 120)], want)
		}
	}
}
