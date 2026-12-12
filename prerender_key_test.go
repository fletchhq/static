package static_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"

	"fletch.page/router"
	"fletch.page/static"
)

func variant(r *http.Request) string { return r.Header.Get("X-Edition") }

func TestKeyedOptions(t *testing.T) {
	custom := static.WithCacheKeyFunc(variant)
	host := static.WithHostKey()
	for _, opts := range [][]static.PrerenderOption{{nil}, {custom, custom}, {host, host}, {host, custom}, {custom, host}, {}} {
		func() {
			defer func() {
				if recover() == nil {
					t.Errorf("accepted %d invalid options", len(opts))
				}
			}()
			if len(opts) == 0 {
				static.WithCacheKeyFunc(nil)
			}
			static.Prerender(newApp(), opts...)
		}()
	}
	p := static.Prerender(newApp())
	if p.InvalidateHost("a.test") == nil || p.InvalidateKey("en") == nil || static.Prerender(newApp(), host).InvalidateKey("en") == nil {
		t.Fatal("wrong-mode invalidation succeeded")
	}
}

func TestKeyedSyntheticHost(t *testing.T) {
	a := newApp()
	var renders atomic.Int32
	a.r.Handle("GET", "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if !static.Exporting(r.Context()) {
			fmt.Fprint(w, "live")
			return
		}
		renders.Add(1)
		if _, ok := static.CacheKey(r.Context()); ok || r.Header.Get("X-Forwarded-Host") != "" || r.Header.Get("Cookie") != "" || r.TLS == nil || r.TLS.ServerName != r.Host || r.URL.String() != "https://"+r.Host+"/" {
			t.Errorf("unsafe synthetic request %+v", r)
		}
		w.Header().Set("X-Site", r.Host)
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, strings.Replace(doc(r, "", r.Host+padding), "dark", r.Host, 1))
	}))
	p := static.Prerender(a, static.WithHostKey(), static.URL("https://origin.test"), static.SkipRequest(func(r *http.Request) bool { return r.Host == "unknown.test" }))
	hybridApp(a, p)
	warm(t, p)
	if renders.Load() != 0 {
		t.Fatal("eager render")
	}
	get := func(host string, hdr ...string) *httptest.ResponseRecorder {
		return send(a.Handler(), "GET", "https://"+host+"/", hdr...)
	}
	first := get("A.TEST.:8443", "X-Forwarded-Host", "b.test", "Cookie", "test=1")
	tag := first.Header().Get("ETag")
	other := get("b.test", "If-None-Match", tag)
	if tag == "" || other.Code != 200 || other.Header().Get("ETag") == tag || first.Header().Get("Content-Security-Policy") == other.Header().Get("Content-Security-Policy") {
		t.Fatalf("shared or missing metadata: %v / %v", first.Header(), other.Header())
	}
	for host, rec := range map[string]*httptest.ResponseRecorder{"a.test": first, "b.test": other} {
		if rec.Header().Get("X-Site") != host || !strings.Contains(rec.Body.String(), host) {
			t.Errorf("wrong snapshot for %s", host)
		}
	}
	if rec := get("a.test", "If-None-Match", tag); rec.Code != 304 {
		t.Errorf("alias: %d", rec.Code)
	}
	if rec := send(a.Handler(), "HEAD", "https://a.test/", "Accept-Encoding", "br"); rec.Body.Len() != 0 || rec.Header().Get("Content-Encoding") != "br" || rec.Header().Get("ETag") != tag {
		t.Errorf("HEAD %v", rec.Header())
	}
	if rec := get("b.test", "Accept-Encoding", "gzip"); rec.Header().Get("Content-Encoding") != "gzip" || decode(t, rec) != other.Body.String() {
		t.Error("wrong gzip snapshot")
	}
	for _, host := range []string{"unknown.test", "bad/host", ""} {
		req := httptest.NewRequest("GET", "/", nil)
		req.Host = host
		rec := httptest.NewRecorder()
		a.Handler().ServeHTTP(rec, req)
		if rec.Body.String() != "live" {
			t.Errorf("host %q not bypassed", host)
		}
	}
	for _, hdr := range [][]string{{"Cookie", "session=1"}, {"Authorization", "Bearer test"}, {"Authorization", "", "Authorization", "Bearer test"}} {
		if rec := get("a.test", hdr...); rec.Body.String() != "live" {
			t.Errorf("did not bypass %v", hdr)
		}
	}
	if renders.Load() != 2 {
		t.Errorf("renders: %d", renders.Load())
	}
}

func TestKeyedVariantsAndEviction(t *testing.T) {
	a := newApp()
	var n atomic.Int32
	for _, path := range []string{"/x", "/y/x"} {
		a.html("", path, func(r *http.Request) string {
			key, ok := static.CacheKey(r.Context())
			if !ok {
				return "live"
			}
			if r.Header.Get("X-Edition") != "" {
				t.Error("copied variant header")
			}
			return fmt.Sprintf("<html>%s:%s:%s:%d</html>", r.Host, key, r.URL.Path, n.Add(1))
		})
	}
	p := static.Prerender(a, static.WithCacheKeyFunc(variant))
	hybridApp(a, p)
	get := func(host, path, key string) string {
		rec := send(a.Handler(), "GET", "http://"+host+path, "X-Edition", key)
		if key == "" || len(key) > 256 {
			if rec.Body.String() != "live" {
				t.Error("invalid key cached")
			}
			return ""
		}
		if rec.Header().Get("Cache-Control") != "private, no-store" || !strings.Contains(rec.Body.String(), host+":"+key+":"+path+":") {
			t.Fatalf("wrong variant: %v %s", rec.Header(), rec.Body)
		}
		return rec.Header().Get("ETag")
	}
	get("a.test", "/x", "")
	get("a.test", "/x", strings.Repeat("é", 129))
	get("a.test", "/x", strings.Repeat("é", 128))
	check := func() []string {
		return []string{get("a.test", "/x", "en"), get("a.test", "/x", "en/y"), get("a.test", "/y/x", "en"), get("b.test", "/x", "en")}
	}
	tags := check()
	verify := func(mask string) {
		t.Helper()
		next := check()
		for i, tag := range next {
			if tag == "" || (tag != tags[i]) != (mask[i] == '1') {
				t.Fatalf("eviction %s index %d: %v -> %v", mask, i, tags, next)
			}
		}
		tags = next
	}
	if p.InvalidateKey("") == nil || p.InvalidateHost("a.test/b") == nil || p.InvalidateKey(strings.Repeat("a", 257)) == nil {
		t.Fatal("invalid scope accepted")
	}
	verify("0000")
	if err := p.InvalidateHost("A.TEST.:443", "/x"); err != nil {
		t.Fatal(err)
	}
	verify("1100")
	if err := p.InvalidateKey("en", "/x"); err != nil {
		t.Fatal(err)
	}
	verify("1001")
	if err := p.InvalidateKey("en"); err != nil {
		t.Fatal(err)
	}
	verify("1011")
	if err := p.InvalidateHost("a.test"); err != nil {
		t.Fatal(err)
	}
	verify("1110")
	p.Invalidate("/x")
	verify("1101")
	if err := p.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	verify("1111")
}

func TestKeyedRouteViews(t *testing.T) {
	a := newApp()
	a.html("", "/secret", plainDoc("global"))
	a.html("", "/live", plainDoc("global"))
	a.html("", "/mount/page", plainDoc("global"))
	serve := func(label string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			fmt.Fprint(w, doc(r, "", label))
		}
	}
	a.r.Host("one.test").Handle("GET", "/", serve("exact"))
	group := a.r.Host("{tenant}.test")
	group.Handle("GET", "/", serve("parameter"))
	group.Handle("GET", "/posts/{id}", serve("post"), router.WithName("post"))
	group.Handle("GET", "/live", serve("stream"), router.WithKind("live"))
	router.GetHTML(group, "private", "/{id}", func(*router.Ctx, *privIn) (router.Renderer, error) { return htmlPage("secret"), nil })
	group.Mount("/mount", serve("mounted"))
	a.r.Host("*").Handle("GET", "/", serve("wildcard"))
	fail := false
	p := static.Prerender(a, static.WithHostKey(), static.Page("/mount/page"), static.Paths("post", func(ctx context.Context) ([]static.Params, error) {
		if fail {
			return nil, errors.New("offline")
		}
		return slugs("old")(ctx)
	}))
	hybridApp(a, p)
	warm(t, p)
	check := func(url, want string) string {
		t.Helper()
		rec := send(a.Handler(), "GET", "http://"+url)
		tag := rec.Header().Get("ETag")
		if (tag != "") != (want != "") || !strings.Contains(rec.Body.String(), want) {
			t.Errorf("%s: tag %q, body %s", url, tag, rec.Body)
		}
		return tag
	}
	check("one.test/", "exact")
	check("two.test/", "parameter")
	check("else.org/", "wildcard")
	check("two.test/live", "")
	check("two.test/secret", "")
	check("one.test/secret", "global")
	check("two.test/mount/page", "mounted")
	check("two.test/mount/unlisted", "")
	check("two.test/posts/old", "post")
	check("one.test/posts/old", "")
	if err := p.InvalidateHost("two.test", "/posts/new"); err != nil {
		t.Fatal(err)
	}
	check("two.test/posts/new", "")
	p.Invalidate("/posts/new", "/secret")
	check("two.test/posts/new", "post")
	check("two.test/secret", "")
	fail = true
	if p.Refresh(t.Context()) == nil {
		t.Fatal("failed refresh accepted")
	}
	check("two.test/posts/new", "post")
	fail = false
	if err := p.Refresh(t.Context()); err != nil {
		t.Fatal(err)
	}
	check("two.test/posts/new", "")
}

func TestKeyedStrictHost(t *testing.T) {
	a := &testApp{r: router.New(router.WithHostFallthrough(false))}
	a.html("", "/", plainDoc("global"))
	a.r.Host("strict.test").Handle("GET", "/other", http.NotFoundHandler())
	p := static.Prerender(a, static.WithHostKey())
	hybridApp(a, p)
	if rec := send(a.Handler(), "GET", "http://strict.test/"); rec.Code != 404 || rec.Header().Get("ETag") != "" {
		t.Errorf("strict fallback %v", rec)
	}
}

func TestKeyedSafety(t *testing.T) {
	for _, tc := range [][2]string{{"Vary", "Accept-Encoding, Accept-Language"}, {"Vary", "*"}, {"Vary", "Cookie"}, {"Cache-Control", "private"}, {"Cache-Control", "no-store"}, {"Set-Cookie", "id=1"}} {
		a := newApp()
		a.r.Handle("GET", "/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Content-Type", "text/html")
			if static.Exporting(r.Context()) {
				w.Header().Add("Cache-Control", "public")
				w.Header().Add(tc[0], tc[1])
				fmt.Fprint(w, "<html>snapshot</html>")
				return
			}
			fmt.Fprint(w, "live")
		}))
		p := static.Prerender(a, static.WithHostKey())
		hybridApp(a, p)
		if rec := send(a.Handler(), "GET", "/"); rec.Body.String() != "live" {
			t.Errorf("cached %v", tc)
		}
	}
}

func TestKeyedInFlightEviction(t *testing.T) {
	for _, stale := range []bool{false, true} {
		synctest.Test(t, func(t *testing.T) {
			a := newApp()
			var n atomic.Int32
			block := make(chan struct{})
			a.html("", "/", func(r *http.Request) string {
				if !static.Exporting(r.Context()) {
					return "live"
				}
				i := n.Add(1)
				if i == 1 && !stale || i == 2 && stale {
					<-block
					return "obsolete"
				}
				return fmt.Sprintf("<html>%d</html>", i)
			})
			p := static.Prerender(a, static.WithCacheKeyFunc(variant), static.Revalidate(time.Minute))
			hybridApp(a, p)
			get := func() string { return send(a.Handler(), "GET", "http://a.test/", "X-Edition", "en").Body.String() }
			if stale {
				get()
				time.Sleep(time.Minute)
			}
			var first, second string
			go func() { first = get() }()
			go func() { second = get() }()
			synctest.Wait()
			if stale && (first != "<html>1</html>" || first != second) {
				t.Fatal("did not serve stale")
			}
			if err := p.InvalidateKey("en"); err != nil {
				t.Fatal(err)
			}
			fresh := get()
			close(block)
			synctest.Wait()
			if !stale && (first != "live" || second != "live") {
				t.Errorf("detached waiters received %s %s", first, second)
			}
			if got := get(); got != fresh || !strings.Contains(got, "<html>") || n.Load() != map[bool]int32{true: 3, false: 2}[stale] {
				t.Errorf("obsolete flight published: %s -> %s (%d)", fresh, got, n.Load())
			}
		})
	}
}

func TestKeyedConcurrentIsolation(t *testing.T) {
	a := newApp()
	a.html("", "/", func(r *http.Request) string {
		key, ok := static.CacheKey(r.Context())
		if !ok {
			return "live"
		}
		return r.Host + "|" + r.URL.Host + "|" + key
	})
	p := static.Prerender(a, static.WithCacheKeyFunc(variant))
	hybridApp(a, p)
	warm(t, p)
	var wg sync.WaitGroup
	for i := range 8 {
		wg.Go(func() {
			host := fmt.Sprintf("site%d.test", i%4)
			key := fmt.Sprintf("edition%d", i/4)
			for range 12 {
				rec := send(a.Handler(), "GET", "http://"+host+"/", "X-Edition", key)
				if body := rec.Body.String(); body != "live" && body != host+"|"+host+"|"+key {
					t.Errorf("%s %s got %q", host, key, body)
				}
			}
		})
	}
	for range 4 {
		p.Invalidate("/")
		if err := p.InvalidateHost("site2.test"); err != nil {
			t.Error(err)
		}
		if err := p.Refresh(t.Context()); err != nil {
			t.Error(err)
		}
	}
	wg.Wait()
}
