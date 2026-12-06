package static_test

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/fletch/cli"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/statictest"
)

// targetSite is a small site with a handler redirect (/old), a configured
// redirect (/legacy) and, with splat, a pattern redirect.
func targetSite(t *testing.T, splat bool, extra ...static.Option) (*testApp, []static.Option) {
	t.Helper()
	a := newApp()
	nav := `<nav><a href="/about">About</a> <a href="/docs/intro">Docs</a> <a href="/old">Old</a></nav>`
	a.html("home", "/", plainDoc(nav+"<h1>Home</h1>"))
	a.html("about", "/about", plainDoc(nav+"<h1>About</h1>"))
	a.html("docs.intro", "/docs/intro", plainDoc(nav+"<h1>Intro</h1>"))
	a.r.Handle(http.MethodGet, "/old", http.RedirectHandler("/about", http.StatusMovedPermanently))
	pub := writeTree(t, map[string]string{"llms.txt": "# Site\n"})
	opts := site(static.Public(pub), static.Assets(pub+"/dist"), static.Redirect("/legacy", "/about", http.StatusFound))
	if splat {
		opts = append(opts, static.Redirect("/blog/*", "/news/*", http.StatusMovedPermanently))
	}
	return a, append(opts, extra...)
}

func listing(t *testing.T, dir string) string {
	t.Helper()
	var files []string
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		files = append(files, filepath.ToSlash(rel))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	slices.Sort(files)
	return strings.Join(files, "\n") + "\n"
}

func checkGoldenText(t *testing.T, file, got string) {
	t.Helper()
	if *update {
		if err := os.MkdirAll(filepath.Dir(file), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(file, []byte(got), 0o644); err != nil {
			t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(file)
	if err != nil {
		t.Fatalf("%v (run go test -update to create it)", err)
	}
	if string(want) != got {
		t.Errorf("%s differs:\n--- got\n%s\n--- want\n%s", file, got, want)
	}
}

func TestTargetGolden(t *testing.T) {
	always := static.TrailingSlash(static.Always)
	cases := []struct {
		name   string
		target static.Target
		o      static.ExportOptions
		splat  bool
		opts   []static.Option
		slash  static.SlashPolicy
		files  []string
		serve  []previewCase
	}{
		{name: "vercel", target: static.Vercel(), splat: true, files: []string{".vercel/output/config.json"},
			serve: []previewCase{
				{path: "/", status: 200, body: "Home", headers: map[string]string{"X-Content-Type-Options": "nosniff"}},
				{path: "/about", status: 200, body: "About"},
				{path: "/about.html", status: 404, body: "404"},
				{path: "/docs/intro", status: 200, body: "Intro"},
				{path: "/old", status: 301, location: "/about"},
				{path: "/old/", status: 301, location: "/about"},
				{path: "/legacy", status: 302, location: "/about"},
				{path: "/blog/2024/post", status: 301, location: "/news/2024/post"},
				{path: "/llms.txt", status: 200, body: "# Site"},
				{path: "/nope", status: 404, body: "404", headers: map[string]string{"X-Content-Type-Options": "nosniff"}},
			}},
		{name: "vercel-always", target: static.Vercel(), opts: []static.Option{always}, slash: static.Always, files: []string{".vercel/output/config.json"},
			serve: []previewCase{
				{path: "/about", status: 308, location: "/about/"},
				{path: "/about/", status: 200, body: "About"},
				{path: "/", status: 200, body: "Home"},
			}},
		{name: "vercel-json", target: static.Vercel(), o: static.ExportOptions{VercelJSON: true}, splat: true, files: []string{"vercel.json"},
			serve: []previewCase{
				{path: "/", status: 200, body: "Home", headers: map[string]string{"X-Content-Type-Options": "nosniff"}},
				{path: "/about", status: 200, body: "About"},
				{path: "/about.html", status: 308, location: "/about"},
				{path: "/about/", status: 308, location: "/about"},
				{path: "/docs/intro", status: 200, body: "Intro"},
				{path: "/old", status: 301, location: "/about"},
				{path: "/legacy", status: 302, location: "/about"},
				{path: "/blog/2024/post", status: 301, location: "/news/2024/post"},
				{path: "/nope", status: 404, body: "404"},
			}},
		{name: "vercel-json-always", target: static.Vercel(), o: static.ExportOptions{VercelJSON: true}, opts: []static.Option{always}, slash: static.Always, files: []string{"vercel.json"},
			serve: []previewCase{
				{path: "/about", status: 308, location: "/about/"},
				{path: "/about/", status: 200, body: "About"},
				{path: "/about/index.html", status: 308, location: "/about/"},
			}},
		{name: "netlify", target: static.Netlify(), splat: true, files: []string{"_redirects", "_headers"},
			serve: []previewCase{
				{path: "/about", status: 200, body: "About", headers: map[string]string{"X-Content-Type-Options": "nosniff"}},
				{path: "/about.html", status: 301, location: "/about"},
				{path: "/old", status: 301, location: "/about"},
				{path: "/legacy/", status: 302, location: "/about"},
				{path: "/blog/2024/post", status: 301, location: "/news/2024/post"},
				{path: "/nope", status: 404, body: "404"},
				{path: "/_redirects", status: 404, body: "404"},
			}},
		{name: "github-pages", target: static.GitHubPages(), files: []string{"CNAME", "old.html", "old/index.html", "legacy.html", "about.html", "index.html"},
			serve: []previewCase{
				{path: "/about", status: 200, body: "About"},
				{path: "/about.html", status: 200, body: "About"},
				{path: "/about/", status: 404, body: "404"},
				{path: "/old", status: 200, body: `http-equiv="refresh" content="0;url=/about"`},
				{path: "/old/", status: 200, body: `rel="canonical" href="https://example.com/about"`},
				{path: "/legacy", status: 200, body: `content="noindex"`},
				{path: "/nope", status: 404, body: "404"},
			}},
		{name: "github-pages-base", target: static.GitHubPages(), o: static.ExportOptions{Base: "/repo", URL: "https://watzon.github.io/repo"},
			files: []string{"old.html", "index.html", "sitemap.xml", "robots.txt"},
			serve: []previewCase{
				{path: "/repo/", status: 200, body: "Home"},
				{path: "/repo/about", status: 200, body: "About"},
				{path: "/repo/old", status: 200, body: `content="0;url=/repo/about"`},
				{path: "/repo/nope", status: 404, body: "404"},
				{path: "/about", status: 404, body: "404"},
			}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a, opts := targetSite(t, tc.splat, tc.opts...)
			tc.o.Target = tc.target
			res := statictest.ExportWith(t, a, tc.o, opts...).OK()
			dir := filepath.Join("testdata", "golden", "targets", tc.name)
			checkGoldenText(t, filepath.Join(dir, "files.txt"), listing(t, res.Dir))
			for _, f := range tc.files {
				checkGoldenText(t, filepath.Join(dir, filepath.FromSlash(f)), res.File(f))
			}
			h, err := static.Preview(os.DirFS(res.Dir), static.PreviewOptions{Target: tc.target.Name(), Base: res.Report.Base, Slash: tc.slash})
			if err != nil {
				t.Fatal(err)
			}
			runPreviewCases(t, h, tc.serve)
		})
	}
}

func TestVercelJSONNeedsVercelTarget(t *testing.T) {
	a, opts := targetSite(t, false)
	_, err := static.New(a, opts...).Export(context.Background(), static.ExportOptions{Out: t.TempDir() + "/x", VercelJSON: true})
	if err == nil || !strings.Contains(err.Error(), "vercel target") {
		t.Fatalf("err = %v", err)
	}
	_, err = static.New(a, opts...).Export(context.Background(), static.ExportOptions{Out: t.TempDir() + "/x", CNAME: "docs.example.com"})
	if err == nil || !strings.Contains(err.Error(), "github-pages target") {
		t.Fatalf("err = %v", err)
	}
}

func TestVercelBuildOutputShape(t *testing.T) {
	a, opts := targetSite(t, true)
	res := statictest.ExportWith(t, a, static.ExportOptions{Target: static.Vercel()}, opts...).OK()
	for _, f := range []string{".vercel/output/static/index.html", ".vercel/output/static/about.html", ".vercel/output/static/404.html", ".vercel/output/config.json"} {
		if !res.HasFile(f) {
			t.Errorf("missing %s", f)
		}
	}
	if res.HasFile("vercel.json") || res.HasFile("index.html") {
		t.Error("build output wrote files outside .vercel/output")
	}
	cfg := res.File(".vercel/output/config.json")
	for _, want := range []string{`"version": 3`, `"handle": "filesystem"`, `"src": "/(.*)"`, `"dest": "/404.html"`, `"status": 404`,
		`"about.html": {`, `"path": "about"`, `"continue": true`, `"Location": "/news/$1"`} {
		if !strings.Contains(cfg, want) {
			t.Errorf("config.json lacks %s:\n%s", want, cfg)
		}
	}
	if strings.Contains(cfg, `"index.html"`) || strings.Contains(cfg, `"404.html": {`) {
		t.Errorf("config.json overrides index.html or 404.html:\n%s", cfg)
	}
}

func TestVercelJSONShape(t *testing.T) {
	a, opts := targetSite(t, true)
	res := statictest.ExportWith(t, a, static.ExportOptions{Target: static.Vercel(), VercelJSON: true}, opts...).OK()
	if res.HasFile(".vercel/output/config.json") || !res.HasFile("about.html") || !res.HasFile("404.html") {
		t.Fatalf("files:\n%s", listing(t, res.Dir))
	}
	cfg := res.File("vercel.json")
	for _, want := range []string{`"cleanUrls": true`, `"trailingSlash": false`, `"source": "/blog/:path*"`, `"destination": "/news/:path*"`,
		`"statusCode": 301`, `"source": "/(.*)"`, `"key": "X-Content-Type-Options"`} {
		if !strings.Contains(cfg, want) {
			t.Errorf("vercel.json lacks %s:\n%s", want, cfg)
		}
	}
}

func TestGitHubPagesFiles(t *testing.T) {
	a, opts := targetSite(t, false)
	res := statictest.ExportWith(t, a, static.ExportOptions{Target: static.GitHubPages()}, opts...).OK()
	for _, f := range []string{".nojekyll", "404.html", "CNAME", "old.html", "old/index.html", "legacy.html"} {
		if !res.HasFile(f) {
			t.Errorf("missing %s", f)
		}
	}
	if res.HasFile("_redirects") || res.HasFile("_headers") {
		t.Error("github-pages wrote rule files")
	}
	if got := res.File("CNAME"); got != "example.com\n" {
		t.Errorf("CNAME = %q", got)
	}
	stub := res.File("old.html")
	for _, want := range []string{`<meta http-equiv="refresh" content="0;url=/about">`, `<link rel="canonical" href="https://example.com/about">`, `<meta name="robots" content="noindex">`} {
		if !strings.Contains(stub, want) {
			t.Errorf("stub lacks %s:\n%s", want, stub)
		}
	}
	if res.Report.CSP != static.CSPMeta {
		t.Errorf("CSP strategy = %q, want meta", res.Report.CSP)
	}
	if !strings.Contains(res.File("about.html"), `http-equiv="Content-Security-Policy"`) {
		t.Error("about.html has no meta CSP")
	}
	var lost []string
	for _, d := range res.Diagnostics(static.CodeHeaderLost) {
		if d.Severity != ax.SeverityInfo {
			t.Errorf("S014 severity = %s", d.Severity)
		}
		lost = append(lost, d.Message)
	}
	all := strings.Join(lost, "\n")
	for _, want := range []string{"Strict-Transport-Security", "frame-ancestors"} {
		if !strings.Contains(all, want) {
			t.Errorf("S014 does not mention %s:\n%s", want, all)
		}
	}
	if sm := res.File("sitemap.xml"); strings.Contains(sm, "/old") {
		t.Errorf("sitemap lists a redirect stub:\n%s", sm)
	}
}

func TestGitHubPagesCNAME(t *testing.T) {
	cases := []struct {
		name, url, cname, want string
	}{
		{"custom domain from url", "https://docs.example.com", "", "docs.example.com\n"},
		{"explicit wins", "https://example.com", "www.example.org", "www.example.org\n"},
		{"github.io has none", "https://watzon.github.io/repo", "", ""},
		{"localhost has none", "http://localhost:4321", "", ""},
		{"loopback has none", "http://127.0.0.1:8080", "", ""},
		{"explicit on github.io", "https://watzon.github.io", "example.com", "example.com\n"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			a := newApp()
			a.html("", "/", plainDoc("home"))
			res := statictest.ExportWith(t, a, static.ExportOptions{Target: static.GitHubPages(), CNAME: tc.cname}, static.URL(tc.url)).OK()
			if tc.want == "" {
				if res.HasFile("CNAME") {
					t.Errorf("unexpected CNAME %q", res.File("CNAME"))
				}
				return
			}
			if got := res.File("CNAME"); got != tc.want {
				t.Errorf("CNAME = %q, want %q", got, tc.want)
			}
		})
	}
	a := newApp()
	a.html("", "/", plainDoc("home"))
	_, err := static.New(a, static.URL("https://example.com")).Export(context.Background(),
		static.ExportOptions{Out: t.TempDir() + "/x", Target: static.GitHubPages(), CNAME: "https://bad/path"})
	if err == nil {
		t.Error("a CNAME with a scheme was accepted")
	}
	noURL := statictest.ExportWith(t, a, static.ExportOptions{Target: static.GitHubPages()}).OK()
	if noURL.HasFile("CNAME") {
		t.Error("CNAME written with no site URL")
	}
}

func TestGitHubPagesPublicCNAMEWins(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	pub := writeTree(t, map[string]string{"CNAME": "mine.example.net\n"})
	res := statictest.ExportWith(t, a, static.ExportOptions{Target: static.GitHubPages()}, site(static.Public(pub))...).OK()
	if got := res.File("CNAME"); got != "mine.example.net\n" {
		t.Errorf("CNAME = %q", got)
	}
}

func TestTargetDiagnosticsGolden(t *testing.T) {
	cases := []struct {
		name  string
		code  string
		sev   ax.Severity
		fails bool
		build func(t *testing.T) (*testApp, static.ExportOptions, []static.Option)
	}{
		{name: "S012_github_pages_splat", code: static.CodeHostLimit, sev: ax.SeverityError, fails: true,
			build: func(t *testing.T) (*testApp, static.ExportOptions, []static.Option) {
				t.Helper()
				a, opts := targetSite(t, true)
				return a, static.ExportOptions{Target: static.GitHubPages()}, opts
			}},
		{name: "S012_github_pages_asset_redirect", code: static.CodeHostLimit, sev: ax.SeverityError, fails: true,
			build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
				a := newApp()
				a.html("", "/", plainDoc("home"))
				return a, static.ExportOptions{Target: static.GitHubPages()}, site(static.Redirect("/feed.xml", "/atom.xml", http.StatusMovedPermanently))
			}},
		{name: "S012_vercel_routes", code: static.CodeHostLimit, sev: ax.SeverityError, fails: true,
			build: func(_ *testing.T) (*testApp, static.ExportOptions, []static.Option) {
				a := newApp()
				a.html("", "/", plainDoc("home"))
				opts := site()
				for i := range 2048 {
					opts = append(opts, static.Redirect(fmt.Sprintf("/r%d", i), "/", http.StatusFound))
				}
				return a, static.ExportOptions{Target: static.Vercel()}, opts
			}},
		{name: "S012_netlify_public_conflict", code: static.CodeHostLimit, sev: ax.SeverityWarning,
			build: func(t *testing.T) (*testApp, static.ExportOptions, []static.Option) {
				t.Helper()
				a := newApp()
				a.html("", "/", plainDoc("home"))
				a.html("", "/about", plainDoc("about"))
				pub := writeTree(t, map[string]string{"_redirects": "/old /elsewhere 301\n"})
				return a, static.ExportOptions{Target: static.Netlify()}, site(static.Public(pub), static.Redirect("/old", "/about", http.StatusMovedPermanently))
			}},
		{name: "S014_github_pages_headers", code: static.CodeHeaderLost, sev: ax.SeverityInfo,
			build: func(t *testing.T) (*testApp, static.ExportOptions, []static.Option) {
				t.Helper()
				a, opts := targetSite(t, false)
				return a, static.ExportOptions{Target: static.GitHubPages()}, opts
			}},
	}
	for _, tc := range cases {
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
				t.Errorf("export error = %v, want failure %v", res.Err, tc.fails)
			}
			checkGolden(t, filepath.Join("testdata", "golden", tc.name+".json"), got)
		})
	}
}

func TestHostLimits(t *testing.T) {
	cf := static.Cloudflare().Limits()
	want := static.Limits{Headers: true, Redirects: true, MaxStaticRedirects: 2000, MaxDynamicRedirects: 100, MaxRedirectLine: 1000, MaxHeaderRules: 100, MaxHeaderLine: 2000}
	if cf != want {
		t.Errorf("cloudflare limits = %+v, want %+v", cf, want)
	}
	if got := static.Vercel().Limits().MaxTotalRules; got != 2048 {
		t.Errorf("vercel routes = %d", got)
	}
	if l := static.GitHubPages().Limits(); l.Headers || l.Redirects || !l.RedirectPages {
		t.Errorf("github-pages limits = %+v", l)
	}

	build := func(n int, target static.Target) *statictest.Result {
		a := newApp()
		a.html("", "/", plainDoc("home"))
		opts := site()
		for i := range n {
			opts = append(opts, static.Redirect(fmt.Sprintf("/r%d", i), "/", http.StatusFound))
		}
		return statictest.ExportWith(t, a, static.ExportOptions{Target: target}, opts...)
	}
	// Each page rule is a route, plus the filesystem handler and the 404 route.
	if res := build(2040, static.Vercel()); res.Err != nil {
		t.Errorf("2040 redirects on vercel: %v", res.Err)
	}
	if res := build(2048, static.Vercel()); !res.HasDiagnostic(static.CodeHostLimit, "") {
		t.Error("2048 redirects on vercel passed")
	}
	// Cloudflare gets both slash forms of each source: two static lines.
	if res := build(1000, static.Cloudflare()); res.HasDiagnostic(static.CodeHostLimit, "") {
		t.Error("2000 static cloudflare redirects failed")
	}
	if res := build(1001, static.Cloudflare()); !res.HasDiagnostic(static.CodeHostLimit, "") {
		t.Error("2002 static cloudflare redirects passed")
	}
	if res := build(3000, static.Netlify()); res.Err != nil {
		t.Errorf("netlify has no documented rule limit: %v", res.Err)
	}
}

func TestHostConfigFlags(t *testing.T) {
	t.Chdir(t.TempDir())
	a, opts := targetSite(t, false)
	var r cli.Runner
	var out bytes.Buffer
	r.Stdout, r.Stderr = &out, &out
	r.Add(static.New(a, opts...).Commands()...)
	run := func(args ...string) {
		t.Helper()
		out.Reset()
		if err := r.Run(context.Background(), args); err != nil {
			t.Fatalf("%v: %v\n%s", args, err, out.String())
		}
	}

	run("export", "--target", "netlify", "--write-config", "--out", "public-site")
	if b, _ := os.ReadFile("netlify.toml"); string(b) != "[build]\n  publish = \"./public-site\"\n" {
		t.Errorf("netlify.toml = %q", b)
	}
	if err := os.WriteFile("netlify.toml", []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("export", "--target", "netlify", "--write-config")
	if b, _ := os.ReadFile("netlify.toml"); string(b) != "mine" {
		t.Error("--write-config overwrote netlify.toml")
	}
	if err := os.Remove("netlify.toml"); err != nil {
		t.Fatal(err)
	}
	run("export", "--target", "netlify")
	if !strings.Contains(out.String(), "[build]") {
		t.Errorf("no snippet printed:\n%s", out.String())
	}

	run("export", "--target", "gh-pages", "--write-workflow", "--cname", "docs.example.org")
	wf, err := os.ReadFile(".github/workflows/pages.yml")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"actions/upload-pages-artifact", "actions/deploy-pages", "actions/configure-pages", "go run . export --target github-pages --out dist", "path: dist"} {
		if !strings.Contains(string(wf), want) {
			t.Errorf("pages.yml lacks %q:\n%s", want, wf)
		}
	}
	if strings.Contains(string(wf), "setup-node") {
		t.Error("pages.yml sets up Node")
	}
	if b, _ := os.ReadFile("dist/CNAME"); string(b) != "docs.example.org\n" {
		t.Errorf("CNAME = %q", b)
	}
	if err := os.WriteFile(".github/workflows/pages.yml", []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}
	run("export", "--target", "github-pages", "--write-workflow")
	if b, _ := os.ReadFile(".github/workflows/pages.yml"); string(b) != "mine" {
		t.Error("--write-workflow overwrote pages.yml")
	}

	run("export", "--target", "vercel", "--vercel-json", "--out", "vdist")
	if _, err := os.Stat("vdist/vercel.json"); err != nil {
		t.Error("--vercel-json wrote no vercel.json")
	}
	run("export", "--target", "vercel", "--out", "vdist2")
	if _, err := os.Stat("vdist2/.vercel/output/config.json"); err != nil {
		t.Error("vercel wrote no Build Output config")
	}
	out.Reset()
	if err := r.Run(context.Background(), []string{"export", "--vercel-json"}); err == nil {
		t.Error("--vercel-json with cloudflare was accepted")
	}
	if err := r.Run(context.Background(), []string{"export", "--target", "nowhere"}); err == nil {
		t.Error("an unknown target was accepted")
	}
}
