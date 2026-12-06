package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/fletch/cli"
	"github.com/fletchhq/fletch/crest/slot"
	"github.com/fletchhq/fletch/live"
	"github.com/fletchhq/static"
)

const buildID = "split-test-build"

func TestMain(m *testing.M) {
	// fletch.BuildID is read once per process; pin it so shells and
	// contracts carry a known build.
	os.Setenv("FLETCH_BUILD_ID", buildID)
	os.Exit(m.Run())
}

func export(t *testing.T, app *fletch.App, o static.ExportOptions, extra ...static.Option) (*static.Report, error) {
	t.Helper()
	if o.Out == "" {
		o.Out = filepath.Join(t.TempDir(), "dist")
	}
	return static.New(app, append(siteOptions(), extra...)...).Export(context.Background(), o)
}

func read(t *testing.T, dir, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func codes(rep *static.Report) []string {
	var out []string
	for _, d := range rep.Diagnostics {
		out = append(out, string(d.Severity)+" "+d.Code)
	}
	return out
}

func TestExportPassesEveryProof(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dist")
	rep, err := export(t, newApp(frontend(), newCounter), static.ExportOptions{Out: out})
	if err != nil {
		t.Fatalf("export: %v\n%v", err, rep.Diagnostics)
	}
	if got, want := codes(rep), []string{"info S014", "info S020", "info S024", "info S024"}; !slices.Equal(got, want) {
		t.Fatalf("diagnostics = %v, want %v\n%+v", got, want, rep.Diagnostics)
	}

	counter := read(t, out, "counter.html")
	for _, want := range []string{
		`data-f-sid=""`,
		`data-f-endpoint="https://app.example.com/_fletch/live/counter"`,
		`data-f-proto="2"`,
		`data-f-build="` + buildID + `"`,
		`data-f-cred="include"`,
		`<output id="count"><!--f0-->0<!--/f0--></output>`,
	} {
		if !strings.Contains(counter, want) {
			t.Errorf("counter.html lacks %s:\n%s", want, counter)
		}
	}
	if strings.Contains(counter, "data-f-csrf") {
		t.Error("the shell carries a CSRF token")
	}
	if !strings.Contains(read(t, out, "index.html"), `href="https://app.example.com/app/dashboard"`) {
		t.Error("the /app/* link was not rewritten to the backend")
	}
	contact := read(t, out, "contact.html")
	if !strings.Contains(contact, `action="https://app.example.com/contact"`) || strings.Contains(contact, "_csrf") {
		t.Errorf("contact form:\n%s", contact)
	}
	headers := read(t, out, "_headers")
	for _, want := range []string{
		"connect-src 'self' https://app.example.com wss://app.example.com",
		"form-action 'self' https://app.example.com",
		"/counter\n  Cache-Control: public, max-age=0, must-revalidate",
	} {
		if !strings.Contains(headers, want) {
			t.Errorf("_headers lacks %q:\n%s", want, headers)
		}
	}
	m, err := static.LoadManifest(out)
	if err != nil {
		t.Fatal(err)
	}
	fp := regexp.MustCompile(`data-f-fp="([0-9a-f]+)"`).FindStringSubmatch(counter)
	if m.Topology != static.TopologySeparate || m.Build != buildID || m.Proto != live.Protocol || len(m.Live) != 1 ||
		m.Live[0] != (static.ManifestLive{Name: "counter", Path: "/counter", Page: "/counter", Endpoint: "https://app.example.com/_fletch/live/counter", FP: fp[1], Mode: "render"}) {
		t.Fatalf("manifest = %+v", m)
	}
}

func TestExportWithoutStaticFrontendFailsWithS018(t *testing.T) {
	rep, err := export(t, newApp(nil, newCounter), static.ExportOptions{})
	if !errors.Is(err, static.ErrExport) {
		t.Fatalf("export without WithStaticFrontend: %v", err)
	}
	var s018 []static.Diagnostic
	for _, d := range rep.Diagnostics {
		if d.Code == static.CodeLiveEndpoint {
			s018 = append(s018, d)
		}
	}
	if len(s018) != 1 {
		t.Fatalf("S018 = %+v\nall: %v", s018, codes(rep))
	}
	d := s018[0]
	if d.Severity != ax.SeverityError || d.Path != "/counter" ||
		d.Message != "backend has no /_fletch/live/counter for the Live shell on /counter" ||
		d.Hint != `Add fletch.WithStaticFrontend(fletch.StaticFrontend{Origins: []string{"https://example.com"}}) to the backend's fletch.New` {
		t.Fatalf("S018 = %+v", d)
	}
}

func treeSum(t *testing.T, dir string) map[string]string {
	t.Helper()
	sums := map[string]string{}
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		b, err := os.ReadFile(p)
		rel, _ := filepath.Rel(dir, p)
		sums[filepath.ToSlash(rel)] = fmt.Sprintf("%x", sha256.Sum256(b))
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return sums
}

func TestSplitExportIsByteIdentical(t *testing.T) {
	for _, proxy := range []bool{false, true} {
		var extra []static.Option
		if proxy {
			extra = append(extra, static.Backend(backendURL, static.Proxy(), static.Dynamic("/app/*"), static.Credentials()))
		}
		var sums []map[string]string
		for range 2 {
			out := filepath.Join(t.TempDir(), "dist")
			rep, err := export(t, newApp(frontend(), newCounter), static.ExportOptions{Out: out, Verify: true}, extra...)
			if err != nil {
				t.Fatalf("proxy=%v: %v\n%+v", proxy, err, rep.Diagnostics)
			}
			sums = append(sums, treeSum(t, out))
		}
		if len(sums[0]) == 0 || fmt.Sprint(sums[0]) != fmt.Sprint(sums[1]) {
			t.Fatalf("proxy=%v: two exports differ:\n%v\n%v", proxy, sums[0], sums[1])
		}
	}
}

func TestProxyTopologyCloudflare(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dist")
	rep, err := export(t, newApp(frontend(), newCounter), static.ExportOptions{Out: out},
		static.Backend(backendURL, static.Proxy(), static.Dynamic("/app/*"), static.Credentials()))
	if err != nil {
		t.Fatalf("%v\n%+v", err, rep.Diagnostics)
	}
	if !strings.Contains(read(t, out, "counter.html"), `data-f-endpoint="/_fletch/live/counter"`) {
		t.Error("a proxied shell must join a relative endpoint")
	}
	if !strings.Contains(read(t, out, "index.html"), `href="/app/dashboard"`) {
		t.Error("a proxied Dynamic link must stay relative")
	}
	worker := read(t, out, static.WorkerFile)
	for _, want := range []string{`const BACKEND = "https://app.example.com";`, `new RegExp("^/app/.*$")`, `new RegExp("^/_fletch/contract$")`, `new RegExp("^/_fletch/live/.*$")`, "env.ASSETS.fetch(request)"} {
		if !strings.Contains(worker, want) {
			t.Errorf("%s lacks %s:\n%s", static.WorkerFile, want, worker)
		}
	}
	if read(t, out, ".assetsignore") != static.WorkerFile+"\n" {
		t.Error(".assetsignore must keep the Worker out of the assets")
	}
	if got := rep.Split.Proxy; !slices.Equal(got, []string{"/app/*", "/_fletch/contract", "/_fletch/live/*"}) {
		t.Errorf("proxy = %v", got)
	}
	if !strings.Contains(read(t, out, "_headers"), "connect-src 'self' wss://example.com") {
		t.Error("a proxied shell needs connect-src 'self' plus the site's wss://")
	}
}

// staleCounter is the counter after a template change the static site was
// not exported with.
type staleCounter struct{ Count int }

var staleTpl = slot.Template{Fingerprint: "57a1e000000000ff", Statics: []string{"<p>Total: <!--f0-->", "<!--/f0--></p>"}, Kinds: []slot.SlotKind{slot.Text}, Names: []string{""}}

func (c *staleCounter) Mount(*live.Ctx) error { return nil }
func (c *staleCounter) RenderSlots(*slot.Track) slot.Rendered {
	return slot.Rendered{Template: staleTpl, Dynamic: map[int]any{0: fmt.Sprint(c.Count)}}
}

// splitEnv is a real backend and the preview emulator on loopback, the
// site on 127.0.0.1:A and the backend on 127.0.0.1:B: same site, two
// origins, as example.com and app.example.com are.
type splitEnv struct {
	site, backend string
	backendSrv    *httptest.Server
	out           string
	rep           *static.Report
}

func newSplitEnv(t *testing.T, proxy bool, sf *fletch.StaticFrontend, counter func() live.Component) *splitEnv {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	env := &splitEnv{site: "http://" + ln.Addr().String()}
	t.Setenv("FLETCH_STATIC_ORIGINS", env.site)
	env.backendSrv = httptest.NewServer(newApp(sf, counter).Handler())
	t.Cleanup(env.backendSrv.Close)
	env.backend = env.backendSrv.URL

	opts := []static.BackendOption{static.Dynamic("/app/*"), static.Credentials()}
	if proxy {
		opts = append(opts, static.Proxy())
	}
	env.out = filepath.Join(t.TempDir(), "dist")
	env.rep, err = export(t, newApp(frontend(), newCounter), static.ExportOptions{Out: env.out, URL: env.site, Backend: env.backend},
		static.Backend(backendURL, opts...))
	if err != nil {
		t.Fatalf("export: %v\n%+v", err, env.rep.Diagnostics)
	}
	h, err := static.Preview(os.DirFS(env.out), static.PreviewOptions{Target: "cloudflare"})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	t.Cleanup(func() { srv.Close() })
	return env
}

func dialLive(t *testing.T, url, origin string) *websocket.Conn {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	c, res, err := websocket.Dial(ctx, "ws"+strings.TrimPrefix(url, "http"), &websocket.DialOptions{HTTPHeader: http.Header{"Origin": {origin}}})
	if err != nil {
		status := 0
		if res != nil {
			status = res.StatusCode
		}
		t.Fatalf("dial %s: %v (%d)", url, err, status)
	}
	t.Cleanup(func() { c.CloseNow() })
	return c
}

func wsSend(t *testing.T, c *websocket.Conn, msg string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := c.Write(ctx, websocket.MessageText, []byte(msg)); err != nil {
		t.Fatal(err)
	}
}

func wsRecv(t *testing.T, c *websocket.Conn) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	_, b, err := c.Read(ctx)
	if err != nil {
		t.Fatal(err)
	}
	var f map[string]any
	if err := json.Unmarshal(b, &f); err != nil {
		t.Fatalf("%s: %v", b, err)
	}
	return f
}

// shellJoin is the join the runtime sends from an exported shell.
func shellJoin(fp, page string) string {
	return fmt.Sprintf(`{"t":"join","sid":"","fp":%q,"v":%d,"shell":true,"url":%q}`, fp, live.Protocol, page)
}

func (env *splitEnv) shell(t *testing.T) (endpoint, fp string) {
	t.Helper()
	res, err := http.Get(env.site + "/counter")
	if err != nil {
		t.Fatal(err)
	}
	b, _ := io.ReadAll(res.Body)
	res.Body.Close()
	ep := regexp.MustCompile(`data-f-endpoint="([^"]+)"`).FindStringSubmatch(string(b))
	f := regexp.MustCompile(`data-f-fp="([^"]+)"`).FindStringSubmatch(string(b))
	if res.StatusCode != 200 || ep == nil || f == nil {
		t.Fatalf("GET /counter %d:\n%s", res.StatusCode, b)
	}
	return ep[1], f[1]
}

// counts joins the shell's endpoint over WebSocket, clicks the counter,
// and checks the diff: the shell is live against the backend.
func counts(t *testing.T, wsURL, origin, fp, page string) {
	t.Helper()
	c := dialLive(t, wsURL, origin)
	wsSend(t, c, shellJoin(fp, page))
	if f := wsRecv(t, c); f["t"] != "mount" {
		t.Fatalf("join answered %v", f)
	}
	wsSend(t, c, `{"t":"evt","ref":1,"h":"h0"}`)
	f := wsRecv(t, c)
	if d, _ := f["d"].(map[string]any); f["t"] != "diff" || d["0"] != "1" {
		t.Fatalf("click answered %v", f)
	}
}

// sseJoin posts a join and returns its first frame after "open".
func sseJoin(t *testing.T, url, origin, body string) map[string]any {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	req, _ := http.NewRequestWithContext(ctx, http.MethodPost, url, strings.NewReader(body))
	req.Header.Set("Origin", origin)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer res.Body.Close()
	sc := bufio.NewScanner(res.Body)
	for sc.Scan() {
		if d, ok := strings.CutPrefix(sc.Text(), "data: "); ok {
			var f map[string]any
			if err := json.Unmarshal([]byte(d), &f); err != nil {
				t.Fatal(err)
			}
			if f["t"] == "open" {
				continue
			}
			return f
		}
	}
	t.Fatalf("SSE %s answered %d with no frame", url, res.StatusCode)
	return nil
}

func TestPreviewSeparateOrigin(t *testing.T) {
	env := newSplitEnv(t, false, frontend(), newCounter)
	ep, fp := env.shell(t)
	if ep != env.backend+"/_fletch/live/counter" {
		t.Fatalf("endpoint = %s", ep)
	}
	counts(t, ep, env.site, fp, env.site+"/counter")
	if f := sseJoin(t, ep, env.site, shellJoin(fp, env.site+"/counter")); f["t"] != "mount" {
		t.Fatalf("SSE join answered %v", f)
	}
	rep, err := static.VerifyBackend(context.Background(), static.VerifyOptions{Manifest: env.rep.Split, SiteCheck: true})
	if err != nil {
		t.Fatalf("verify: %v\n%+v", err, rep.Diagnostics)
	}
	if rep.Build != buildID {
		t.Errorf("build = %q", rep.Build)
	}
}

func TestPreviewProxyTopology(t *testing.T) {
	env := newSplitEnv(t, true, frontend(), newCounter)
	ep, fp := env.shell(t)
	if ep != "/_fletch/live/counter" {
		t.Fatalf("endpoint = %s", ep)
	}
	counts(t, env.site+ep, env.site, fp, env.site+"/counter")
	if f := sseJoin(t, env.site+ep, env.site, shellJoin(fp, env.site+"/counter")); f["t"] != "mount" {
		t.Fatalf("SSE join through the proxy answered %v", f)
	}
	if f := sseJoin(t, env.site+ep, env.site, fmt.Sprintf(`{"t":"join","probe":true,"v":%d}`, live.Protocol)); f["t"] != "probe" || f["build"] != buildID {
		t.Fatalf("SSE probe through the proxy answered %v", f)
	}
	direct, _ := http.Get(env.backend + "/_fletch/contract")
	viaSite, _ := http.Get(env.site + "/_fletch/contract")
	a, _ := io.ReadAll(direct.Body)
	b, _ := io.ReadAll(viaSite.Body)
	if viaSite.StatusCode != 200 || !bytes.Equal(a, b) {
		t.Fatalf("contract through the proxy: %d %s, backend %s", viaSite.StatusCode, b, a)
	}
	if res, _ := http.Get(env.site + "/app/dashboard"); res.StatusCode != http.StatusUnauthorized {
		t.Fatalf("GET /app/dashboard through the proxy = %d, want the backend's 401", res.StatusCode)
	}
	rep, err := static.VerifyBackend(context.Background(), static.VerifyOptions{Manifest: env.rep.Split, SiteCheck: true})
	if err != nil {
		t.Fatalf("verify: %v\n%+v", err, rep.Diagnostics)
	}
}

func verifyCodes(t *testing.T, o static.VerifyOptions) (*static.VerifyReport, []string) {
	t.Helper()
	o.Timeout = 3 * time.Second
	rep, err := static.VerifyBackend(context.Background(), o)
	if rep == nil {
		t.Fatal(err)
	}
	if rep.Failed() != errors.Is(err, static.ErrVerify) {
		t.Fatalf("Failed() = %v, err = %v", rep.Failed(), err)
	}
	var out []string
	for _, d := range rep.Diagnostics {
		out = append(out, string(d.Severity)+" "+d.Code)
	}
	return rep, out
}

func TestVerifyBackendNegatives(t *testing.T) {
	t.Run("stale template S033", func(t *testing.T) {
		env := newSplitEnv(t, false, frontend(), func() live.Component { return &staleCounter{} })
		rep, got := verifyCodes(t, static.VerifyOptions{Manifest: env.rep.Split})
		if !slices.Equal(got, []string{"error S033"}) {
			t.Fatalf("got %v: %+v", got, rep.Diagnostics)
		}
		if want := "backend serves a different counter template (fp 57a1e000000000ff) than the shell on /counter was built from"; !strings.HasPrefix(rep.Diagnostics[0].Message, want) {
			t.Fatalf("message = %q", rep.Diagnostics[0].Message)
		}
	})
	t.Run("origin not allowed S018 S019", func(t *testing.T) {
		env := newSplitEnv(t, false, frontend(), newCounter)
		t.Setenv("FLETCH_STATIC_ORIGINS", "")
		other := newApp(&fletch.StaticFrontend{Origins: []string{"https://other.example"}, Credentials: true}, newCounter)
		srv := httptest.NewServer(other.Handler())
		t.Cleanup(srv.Close)
		rep, got := verifyCodes(t, static.VerifyOptions{Manifest: env.rep.Split, Backend: srv.URL})
		if !slices.Contains(got, "error S018") || !slices.Contains(got, "error S019") {
			t.Fatalf("got %v: %+v", got, rep.Diagnostics)
		}
	})
	t.Run("stopped backend S036", func(t *testing.T) {
		env := newSplitEnv(t, false, frontend(), newCounter)
		env.backendSrv.Close()
		rep, got := verifyCodes(t, static.VerifyOptions{Manifest: env.rep.Split})
		if !slices.Equal(got, []string{"error S036"}) || !strings.Contains(rep.Diagnostics[0].Message, "is unreachable") {
			t.Fatalf("got %v: %+v", got, rep.Diagnostics)
		}
	})
	t.Run("build skew S032", func(t *testing.T) {
		env := newSplitEnv(t, false, frontend(), newCounter)
		m := *env.rep.Split
		m.Build = "older-build"
		if _, got := verifyCodes(t, static.VerifyOptions{Manifest: &m}); !slices.Equal(got, []string{"warning S032"}) {
			t.Fatalf("got %v", got)
		}
		if _, got := verifyCodes(t, static.VerifyOptions{Manifest: &m, RequireBuildMatch: true}); !slices.Equal(got, []string{"error S032"}) {
			t.Fatalf("--require-build-match: got %v", got)
		}
	})
	t.Run("protocol S031", func(t *testing.T) {
		env := newSplitEnv(t, false, frontend(), newCounter)
		m := *env.rep.Split
		m.Proto = 1
		if _, got := verifyCodes(t, static.VerifyOptions{Manifest: &m}); !slices.Contains(got, "error S031") {
			t.Fatalf("got %v", got)
		}
	})
	t.Run("proxy rules not deployed S035", func(t *testing.T) {
		env := newSplitEnv(t, true, frontend(), newCounter)
		bare := httptest.NewServer(http.FileServer(http.Dir(env.out)))
		t.Cleanup(bare.Close)
		rep, got := verifyCodes(t, static.VerifyOptions{Manifest: env.rep.Split, Site: bare.URL, SiteCheck: true})
		if !slices.Contains(got, "error S035") {
			t.Fatalf("got %v: %+v", got, rep.Diagnostics)
		}
	})
}

func TestVerifyBackendCommand(t *testing.T) {
	env := newSplitEnv(t, false, frontend(), newCounter)
	run := func(args ...string) (string, error) {
		var out bytes.Buffer
		r := cli.Runner{Stdout: &out, Stderr: &out}
		r.Add(static.New(newApp(frontend(), newCounter), siteOptions()...).Commands()...)
		err := r.Run(context.Background(), append([]string{"verify-backend", "--dir", env.out}, args...))
		return out.String(), err
	}
	if out, err := run(); err != nil || !strings.Contains(out, "backend ready, contract and Live probe pass") {
		t.Fatalf("verify-backend: %v\n%s", err, out)
	}
	env.backendSrv.Close()
	out, err := run("--json")
	if cli.ExitCode(err) != 1 || !strings.Contains(out, `"code": "S036"`) {
		t.Fatalf("verify-backend against a stopped backend: %v\n%s", err, out)
	}
}

// TestPreviewBackendAuto builds this example and runs `preview --backend
// auto`: the binary serves itself as the backend on loopback, exports
// against it, verifies it, and serves the site.
func TestPreviewBackendAuto(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the example binary")
	}
	bin := filepath.Join(t.TempDir(), "split")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	ln, _ := net.Listen("tcp", "127.0.0.1:0")
	port := fmt.Sprint(ln.Addr().(*net.TCPAddr).Port)
	ln.Close()
	wd := t.TempDir()
	if err := os.CopyFS(filepath.Join(wd, "public"), os.DirFS("public")); err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "preview", "--backend", "auto", "--port", port, "--json")
	cmd.Dir = wd
	cmd.Env = append(os.Environ(), "FLETCH_BUILD_ID="+buildID)
	cmd.Cancel = func() error { return cmd.Process.Signal(os.Interrupt) }
	cmd.WaitDelay = 10 * time.Second
	stdout, _ := cmd.StdoutPipe()
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	lines := bufio.NewScanner(stdout)
	var info struct{ URL, Backend string }
	for lines.Scan() {
		if json.Unmarshal(lines.Bytes(), &info) == nil && info.URL != "" {
			break
		}
	}
	if info.URL == "" || info.Backend == "" {
		cancel()
		_ = cmd.Wait()
		t.Fatalf("no preview address\nstderr:\n%s", stderr.String())
	}
	go func() { _, _ = io.Copy(io.Discard, stdout) }()
	site := strings.TrimSuffix(info.URL, "/")
	m, err := static.LoadManifest(filepath.Join(wd, ".fletch", "static", "preview"))
	if err != nil {
		t.Fatal(err)
	}
	rep, err := static.VerifyBackend(context.Background(), static.VerifyOptions{Manifest: m, SiteCheck: true})
	if err != nil {
		t.Fatalf("verify: %v\n%+v", err, rep.Diagnostics)
	}
	counts(t, m.Live[0].Endpoint, site, m.Live[0].FP, site+"/counter")

	cancel()
	_ = cmd.Wait()
	if _, err := http.Get(info.Backend + "/readyz"); err == nil {
		t.Fatal("the backend outlived the preview")
	}
}

func TestPreviewBackendAutoCrossSiteIsS021(t *testing.T) {
	if testing.Short() {
		t.Skip("builds the example binary")
	}
	bin := filepath.Join(t.TempDir(), "split")
	if out, err := exec.Command("go", "build", "-o", bin, ".").CombinedOutput(); err != nil {
		t.Fatalf("go build: %v\n%s", err, out)
	}
	wd := t.TempDir()
	if err := os.CopyFS(filepath.Join(wd, "public"), os.DirFS("public")); err != nil {
		t.Fatal(err)
	}
	cmd := exec.Command(bin, "preview", "--backend", "auto", "--cross-site", "--port", "0")
	cmd.Dir = wd
	out, err := cmd.CombinedOutput()
	if code := cmd.ProcessState.ExitCode(); code != 1 || !strings.Contains(string(out), "S021") {
		t.Fatalf("--cross-site: exit %d %v\n%s", code, err, out)
	}
}
