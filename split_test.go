package static_test

import (
	"context"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/statictest"
)

func splitOpts(extra ...static.BackendOption) []static.Option {
	return site(static.Backend("https://app.example.com", append([]static.BackendOption{static.Dynamic("/app/*"), static.Credentials()}, extra...)...))
}

func fakeCase(mut func(f *fakeBackend), o static.ExportOptions, opts ...static.Option) func(*testing.T) (*testApp, static.ExportOptions, []static.Option) {
	return func(*testing.T) (*testApp, static.ExportOptions, []static.Option) {
		f := newFake()
		if mut != nil {
			mut(f)
		}
		if opts == nil {
			opts = splitOpts()
		}
		return splitSite(f), o, opts
	}
}

var splitCases = []diagCase{
	{name: "S016_dynamic_matches_no_route", code: static.CodeNotPublic, sev: ax.SeverityError, fails: true,
		build: fakeCase(nil, static.ExportOptions{}, splitOpts(static.Dynamic("/billing/*"))...)},
	{name: "S017_backend_without_url", code: static.CodeSplitConfig, sev: ax.SeverityError, fails: true,
		build: func(t *testing.T) (*testApp, static.ExportOptions, []static.Option) {
			t.Helper()
			t.Setenv("FLETCH_BACKEND_URL", "")
			return splitSite(newFake()), static.ExportOptions{}, site(static.Backend("", static.Dynamic("/app/*")))
		}},
	{name: "S017_live_shell_names_nothing", code: static.CodeSplitConfig, sev: ax.SeverityError, fails: true,
		build: fakeCase(nil, static.ExportOptions{}, splitOpts(static.LiveShell("dashboard", static.Empty))...)},
	{name: "S018_no_static_frontend", code: static.CodeLiveEndpoint, sev: ax.SeverityError, fails: true,
		build: fakeCase(func(f *fakeBackend) { f.frontend = false }, static.ExportOptions{})},
	{name: "S018_origin_refused", code: static.CodeLiveEndpoint, sev: ax.SeverityError, fails: true,
		build: fakeCase(func(f *fakeBackend) { f.origins = []string{"https://other.example"} }, static.ExportOptions{})},
	{name: "S019_cors_without_credentials", code: static.CodeCORS, sev: ax.SeverityError, fails: true,
		build: fakeCase(func(f *fakeBackend) { f.credentials = false }, static.ExportOptions{})},
	{name: "S020_rewritten", code: static.CodeRewritten, sev: ax.SeverityInfo,
		build: fakeCase(nil, static.ExportOptions{})},
	{name: "S021_cross_site_credentials", code: static.CodeCrossSite, sev: ax.SeverityError, fails: true,
		build: fakeCase(nil, static.ExportOptions{}, site(static.Backend("https://myapp.fly.dev", static.Dynamic("/app/*"), static.Credentials()))...)},
	{name: "S022_github_pages_proxy", code: static.CodeTargetSplit, sev: ax.SeverityError, fails: true,
		build: fakeCase(nil, static.ExportOptions{Target: static.GitHubPages()}, splitOpts(static.Proxy())...)},
	{name: "S022_netlify_live_direct", code: static.CodeTargetSplit, sev: ax.SeverityWarning,
		build: fakeCase(nil, static.ExportOptions{Target: static.Netlify()}, splitOpts(static.Proxy())...)},
	{name: "S023_shell_needs_user", code: static.CodeShellAuth, sev: ax.SeverityError, fails: true,
		build: fakeCase(func(f *fakeBackend) { f.shellStatus = http.StatusUnauthorized }, static.ExportOptions{})},
	{name: "S024_csp_added", code: static.CodeSplitCSP, sev: ax.SeverityInfo,
		build: fakeCase(nil, static.ExportOptions{})},
	{name: "S024_csp_strict", code: static.CodeSplitCSP, sev: ax.SeverityError, fails: true,
		build: fakeCase(nil, static.ExportOptions{}, append(splitOpts(), static.CSPStrict())...)},
	{name: "S025_mixed_content", code: static.CodeBackendURL, sev: ax.SeverityError, fails: true,
		build: fakeCase(nil, static.ExportOptions{}, site(static.Backend("http://app.example.com", static.Dynamic("/app/*")))...)},
	{name: "S026_dynamic_page_conflict", code: static.CodeSplitConflict, sev: ax.SeverityError, fails: true,
		build: fakeCase(nil, static.ExportOptions{}, append(splitOpts(), static.Page("/app/dashboard"))...)},
	{name: "S027_shell_leaks_session", code: static.CodeShellLeak, sev: ax.SeverityError, fails: true,
		build: fakeCase(func(f *fakeBackend) { f.leakSid = true }, static.ExportOptions{})},
	{name: "S031_contract_protocol", code: static.CodeProtocol, sev: ax.SeverityError, fails: true,
		build: fakeCase(func(f *fakeBackend) { f.proto = 3 }, static.ExportOptions{})},
	{name: "S002_backend_refuses_form", code: static.CodeCSRF, sev: ax.SeverityError, fails: true,
		build: fakeCase(func(f *fakeBackend) { f.forms = nil }, static.ExportOptions{})},
}

func TestSplitDiagnosticsGolden(t *testing.T) {
	covered := map[string]bool{}
	for _, tc := range splitCases {
		t.Run(tc.name, func(t *testing.T) {
			a, o, opts := tc.build(t)
			res := statictest.ExportWith(t, a, o, opts...)
			var got []goldenDiag
			for _, d := range res.Diagnostics(tc.code) {
				got = append(got, goldenDiag{d.Code, d.Severity, d.Path, d.Route, d.File, d.Message, d.Hint})
			}
			if len(got) == 0 {
				t.Fatalf("no %s diagnostic; got %+v", tc.code, res.Report.Diagnostics)
			}
			if !slices.ContainsFunc(got, func(d goldenDiag) bool { return d.Severity == tc.sev }) {
				t.Errorf("no %s diagnostic with severity %s", tc.code, tc.sev)
			}
			if (res.Err != nil) != tc.fails {
				t.Errorf("export error = %v, want failure %v\n%+v", res.Err, tc.fails, res.Report.Diagnostics)
			}
			covered[tc.code] = true
			checkGolden(t, filepath.Join("testdata", "golden", "split", tc.name+".json"), got)
		})
	}
	for i := 17; i <= 27; i++ {
		if code := fmt.Sprintf("S%03d", i); !covered[code] {
			t.Errorf("no golden case for %s", code)
		}
	}
}

func TestSplitExportPassesEveryProof(t *testing.T) {
	res := statictest.ExportWith(t, splitSite(newFake()), static.ExportOptions{}, splitOpts()...).OK()
	for _, d := range res.Report.Diagnostics {
		if d.Severity != ax.SeverityInfo {
			t.Errorf("%s %s: %s", d.Code, d.Path, d.Message)
		}
	}
	home := res.File("index.html")
	if !strings.Contains(home, `href="https://app.example.com/app/dashboard"`) || !strings.Contains(home, `href="/counter"`) {
		t.Errorf("links:\n%s", home)
	}
	contact := res.File("contact.html")
	if !strings.Contains(contact, `<form method="post" action="https://app.example.com/contact"><button>`) {
		t.Errorf("the form must post to the backend without its CSRF field:\n%s", contact)
	}
	counter := res.File("counter.html")
	if !strings.Contains(counter, `data-f-endpoint="https://app.example.com/_fletch/live/counter"`) || !strings.Contains(counter, `data-f-cred="include"`) {
		t.Errorf("shell:\n%s", counter)
	}
	m := res.File(static.ManifestFile)
	checkGolden(t, filepath.Join("testdata", "golden", "split", "static.json"), rawJSON(m))
}

type rawJSON string

func (r rawJSON) MarshalJSON() ([]byte, error) { return []byte(r), nil }

func TestSplitLiveShellEmptySkipsMount(t *testing.T) {
	res := statictest.ExportWith(t, splitSite(newFake()), static.ExportOptions{}, splitOpts(static.LiveShell("counter", static.Empty))...).OK()
	if c := res.File("counter.html"); !strings.Contains(c, `data-f-cred="include"></div>`) {
		t.Fatalf("an Empty shell must have an empty root:\n%s", c)
	}
	if !strings.Contains(res.File(static.ManifestFile), `"mode": "empty"`) {
		t.Fatal("manifest mode")
	}
}

func TestSplitWithoutBackendKeepsS001(t *testing.T) {
	res := statictest.ExportWith(t, splitSite(newFake()), static.ExportOptions{}, site(static.Exclude("/app/*"))...)
	if len(res.Diagnostics(static.CodeLive)) == 0 || res.Err == nil {
		t.Fatalf("a Live page without a backend must be S001: %+v", res.Report.Diagnostics)
	}
}

// TestSplitTargets checks each target's proxy and rewrite output for a
// proxied export.
func TestSplitTargets(t *testing.T) {
	opts := append(splitOpts(static.Proxy()), static.Rewrite("/docs-app/*", "/docs-app/index.html"))
	build := func() *testApp {
		a := splitSite(newFake())
		a.html("", "/docs-app/index.html", plainDoc("spa"))
		a.html("", "/guide", plainDoc(`<a href="/docs-app/settings">settings</a>`))
		return a
	}
	cases := []struct {
		target static.Target
		files  map[string][]string
	}{
		{static.Cloudflare(), map[string][]string{
			static.WorkerFile: {`const BACKEND = "https://app.example.com";`, `new RegExp("^/app/.*$")`, `new RegExp("^/_fletch/live/.*$")`},
			".assetsignore":   {static.WorkerFile},
			"_redirects":      {"/docs-app/* /docs-app/index.html 200"},
		}},
		{static.Netlify(), map[string][]string{
			"_redirects": {"/app/* https://app.example.com/app/:splat 200\n/_fletch/contract https://app.example.com/_fletch/contract 200\n", "/docs-app/* /docs-app/index.html 200"},
		}},
		{static.Vercel(), map[string][]string{
			".vercel/output/config.json": {`"src": "^/app/(.*)$",` + "\n      \"dest\": \"https://app.example.com/app/$1\"", `"src": "^/docs-app/(.*)$",` + "\n      \"dest\": \"/docs-app/index.html\""},
		}},
		{static.Plain(), map[string][]string{
			"proxy.nginx.conf": {"location ^~ /app/ {\n    proxy_pass https://app.example.com;", "location ^~ /_fletch/live/ {", "proxy_set_header Upgrade $http_upgrade;", "location ^~ /docs-app/ {\n    try_files $uri /docs-app/index.html;"},
			"proxy.caddy":      {"handle /_fletch/live/* {\n\treverse_proxy https://app.example.com {", "flush_interval -1"},
		}},
	}
	for _, tc := range cases {
		t.Run(tc.target.Name(), func(t *testing.T) {
			res := statictest.ExportWith(t, build(), static.ExportOptions{Target: tc.target}, opts...)
			if res.Err != nil {
				t.Fatalf("%v\n%+v", res.Err, res.Report.Diagnostics)
			}
			for name, wants := range tc.files {
				b, err := os.ReadFile(filepath.Join(res.Dir, filepath.FromSlash(name)))
				if err != nil {
					t.Fatal(err)
				}
				for _, w := range wants {
					if !strings.Contains(string(b), w) {
						t.Errorf("%s lacks %q:\n%s", name, w, b)
					}
				}
			}
			if tc.target.Name() == "netlify" || tc.target.Name() == "vercel" {
				if p := res.Report.Split.Proxy; slices.Contains(p, "/_fletch/live/*") || res.Report.Split.Topology != static.TopologyMixed {
					t.Errorf("%s must keep Live direct: %+v", tc.target.Name(), res.Report.Split)
				}
			}
		})
	}
	res := statictest.ExportWith(t, build(), static.ExportOptions{Target: static.GitHubPages()}, site(static.Rewrite("/docs-app/*", "/docs-app/index.html"))...)
	if d := res.Diagnostics(static.CodeTargetSplit); len(d) != 1 || res.Err == nil {
		t.Fatalf("GitHub Pages rewrite: %+v", res.Report.Diagnostics)
	}
}

func TestSplitDoubleExportIsByteIdentical(t *testing.T) {
	var reps []*statictest.Result
	for range 2 {
		reps = append(reps, statictest.ExportWith(t, splitSite(newFake()), static.ExportOptions{Verify: true}, splitOpts(static.Proxy())...).OK())
	}
	a, b := reps[0].Report.Files, reps[1].Report.Files
	if len(a) == 0 || !slices.Equal(a, b) {
		t.Fatalf("two exports differ:\n%+v\n%+v", a, b)
	}
}

func TestSplitTopology(t *testing.T) {
	top, err := static.New(splitSite(newFake()), splitOpts(static.Proxy(), static.LiveShell("counter", static.Empty))...).Topology(static.ExportOptions{Target: static.Vercel()})
	if err != nil {
		t.Fatal(err)
	}
	if top.Mode != static.TopologyMixed || top.Backend != "https://app.example.com" || !slices.Equal(top.Origins, []string{"https://example.com"}) ||
		!slices.Equal(top.Proxy, []string{"/app/*", "/_fletch/contract"}) || len(top.LiveShells) != 1 ||
		top.LiveShells[0] != (static.TopologyShell{Route: "counter", Path: "/counter", Endpoint: "https://app.example.com/_fletch/live/counter", Mode: "empty"}) ||
		len(top.Diagnostics) != 1 || top.Diagnostics[0].Code != static.CodeTargetSplit {
		t.Fatalf("topology = %+v", top)
	}
}

// verifyEnv exports the fake's site, then serves the fake on loopback for
// VerifyBackend.
func verifyEnv(t *testing.T, mut func(f *fakeBackend), opts ...static.BackendOption) (*static.Manifest, string) {
	t.Helper()
	res := statictest.ExportWith(t, splitSite(newFake()), static.ExportOptions{}, splitOpts(opts...)...).OK()
	f := newFake()
	if mut != nil {
		mut(f)
	}
	srv := httptest.NewServer(splitSite(f).Handler())
	t.Cleanup(srv.Close)
	return res.Report.Split, srv.URL
}

// bareSite is a site with no proxy rules, for S035.
var bareSite string

func TestVerifyGolden(t *testing.T) {
	cases := []struct {
		name, code string
		sev        ax.Severity
		mut        func(f *fakeBackend)
		opts       func(m *static.Manifest, backend string) static.VerifyOptions
	}{
		{name: "S031_protocol", code: static.CodeProtocol, sev: ax.SeverityError, mut: func(f *fakeBackend) { f.proto = 3 }},
		{name: "S032_build_skew", code: static.CodeBuildSkew, sev: ax.SeverityWarning, mut: func(f *fakeBackend) { f.build = "b2" }},
		{name: "S032_build_skew_required", code: static.CodeBuildSkew, sev: ax.SeverityError, mut: func(f *fakeBackend) { f.build = "b2" },
			opts: func(m *static.Manifest, b string) static.VerifyOptions {
				return static.VerifyOptions{Manifest: m, Backend: b, RequireBuildMatch: true}
			}},
		{name: "S033_template_skew", code: static.CodeTemplate, sev: ax.SeverityError, mut: func(f *fakeBackend) { f.contractFP = "0123456789abcdef" }},
		{name: "S034_websocket_blocked", code: static.CodeLiveProbe, sev: ax.SeverityWarning, mut: func(f *fakeBackend) { f.wsRefuse = true }},
		{name: "S034_no_transport_works", code: static.CodeLiveProbe, sev: ax.SeverityError, mut: func(f *fakeBackend) { f.wsRefuse, f.transports = true, []string{"ws"} }},
		{name: "S035_proxy_rules_missing", code: static.CodeProxyRules, sev: ax.SeverityError,
			opts: func(m *static.Manifest, b string) static.VerifyOptions {
				m.Topology = static.TopologyProxy
				return static.VerifyOptions{Manifest: m, Backend: b, Site: bareSite, SiteCheck: true}
			}},
		{name: "S036_backend_down", code: static.CodeUnreachable, sev: ax.SeverityError,
			opts: func(m *static.Manifest, b string) static.VerifyOptions {
				return static.VerifyOptions{Manifest: m, Backend: "http://127.0.0.1:1"}
			}},
		{name: "S018_origin_not_allowed", code: static.CodeLiveEndpoint, sev: ax.SeverityError, mut: func(f *fakeBackend) { f.origins = []string{"https://other.example"} }},
		{name: "S019_preflight_without_credentials", code: static.CodeCORS, sev: ax.SeverityError, mut: func(f *fakeBackend) { f.credentials = false }},
	}
	bare := httptest.NewServer(http.NotFoundHandler())
	defer bare.Close()
	bareSite = bare.URL
	covered := map[string]bool{}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m, backend := verifyEnv(t, tc.mut)
			o := static.VerifyOptions{Manifest: m, Backend: backend}
			if tc.opts != nil {
				o = tc.opts(m, backend)
			}
			o.Timeout = 3 * time.Second
			rep, err := static.VerifyBackend(context.Background(), o)
			if rep == nil {
				t.Fatal(err)
			}
			var got []goldenDiag
			for _, d := range rep.Diagnostics {
				if d.Code != tc.code {
					continue
				}
				norm := func(s string) string {
					s = strings.ReplaceAll(s, backend, "http://backend.test")
					s = strings.ReplaceAll(s, bareSite, "http://site.test")
					s = strings.ReplaceAll(s, m.Site, "http://site.test")
					return s
				}
				got = append(got, goldenDiag{d.Code, d.Severity, d.Path, d.Route, d.File, norm(d.Message), norm(d.Hint)})
			}
			if len(got) == 0 || !slices.ContainsFunc(got, func(d goldenDiag) bool { return d.Severity == tc.sev }) {
				t.Fatalf("no %s %s; got %+v", tc.sev, tc.code, rep.Diagnostics)
			}
			if rep.Failed() != (tc.sev == ax.SeverityError) {
				t.Errorf("Failed() = %v, err = %v", rep.Failed(), err)
			}
			covered[tc.code] = true
			checkGolden(t, filepath.Join("testdata", "golden", "split", "verify_"+tc.name+".json"), got)
		})
	}
	for i := 31; i <= 36; i++ {
		if code := fmt.Sprintf("S%03d", i); !covered[code] {
			t.Errorf("no verify golden case for %s", code)
		}
	}
}

func TestVerifyBackendPasses(t *testing.T) {
	for _, proxy := range []bool{false, true} {
		var opts []static.BackendOption
		if proxy {
			opts = append(opts, static.Proxy())
		}
		m, backend := verifyEnv(t, nil, opts...)
		rep, err := static.VerifyBackend(context.Background(), static.VerifyOptions{Manifest: m, Backend: backend, Timeout: 3 * time.Second})
		if err != nil || len(rep.Diagnostics) != 0 || rep.Build != fakeBuild {
			t.Fatalf("proxy=%v: %v %+v", proxy, err, rep)
		}
	}
}

// TestPreviewProxiesWebSocketAndSSE runs the Live probes and the contract
// through the preview emulator's proxy, as a browser on the site would.
func TestPreviewProxiesWebSocketAndSSE(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	siteURL := "http://" + ln.Addr().String()
	res := statictest.ExportWith(t, splitSite(newFake()), static.ExportOptions{}, splitOpts(static.Proxy())...).OK()
	f := newFake()
	f.origins = []string{siteURL}
	backend := httptest.NewServer(splitSite(f).Handler())
	defer backend.Close()
	h, err := static.Preview(os.DirFS(res.Dir), static.PreviewOptions{Target: "cloudflare", Backend: backend.URL})
	if err != nil {
		t.Fatal(err)
	}
	srv := &http.Server{Handler: h}
	go func() { _ = srv.Serve(ln) }()
	defer srv.Close()

	m := *res.Report.Split
	rep, err := static.VerifyBackend(context.Background(), static.VerifyOptions{Manifest: &m, Backend: backend.URL, Site: siteURL, SiteCheck: true, Timeout: 3 * time.Second})
	if err != nil || len(rep.Diagnostics) != 0 {
		t.Fatalf("through the preview proxy: %v %+v", err, rep.Diagnostics)
	}
	if r, _ := http.Get(siteURL + "/app/dashboard"); r.StatusCode != http.StatusUnauthorized {
		t.Fatalf("/app/dashboard through the preview = %d, want the backend's 401", r.StatusCode)
	}
	if r, _ := http.Get(siteURL + "/counter"); r.StatusCode != 200 {
		t.Fatalf("the shell = %d", r.StatusCode)
	}
}
