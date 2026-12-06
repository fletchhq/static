package static_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/fletchhq/fletch/cli"
	"github.com/fletchhq/fletch/router/secure"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/statictest"
)

func exportErr(t *testing.T, a static.App, opts ...static.Option) error {
	t.Helper()
	_, err := static.New(a, opts...).Export(context.Background(), static.ExportOptions{Out: filepath.Join(t.TempDir(), "dist"), DryRun: true})
	return err
}

func slugs(vals ...string) static.PathsFunc {
	return func(context.Context) ([]static.Params, error) {
		var out []static.Params
		for _, v := range vals {
			out = append(out, static.Params{"id": v})
		}
		return out, nil
	}
}

func TestPathsErrorsNameTheRoute(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	a.html("user.show", "/u/{id:[0-9]+}", plainDoc("user"))
	a.html("", "/tag/{id:[a-z]+}", plainDoc("tag"))
	tests := []struct {
		name string
		opt  static.Option
		want string
	}{
		{"unknown route", static.Paths("nope", slugs("1")), `Paths("nope"): no GET route`},
		{"constraint on a named route", static.Paths("user.show", slugs("abc")), `route user.show /u/{id:[0-9]+}`},
		{"constraint on a pattern route", static.Paths("/tag/{id:[a-z]+}", slugs("42")), `route /tag/{id:[a-z]+}: parameter "id" value "42"`},
		{"missing parameter", static.Paths("user.show", func(context.Context) ([]static.Params, error) {
			return []static.Params{{"slug": "x"}}, nil
		}), `route user.show /u/{id:[0-9]+}`},
		{"PathsFunc error", static.Paths("user.show", func(context.Context) ([]static.Params, error) {
			return nil, errors.New("db down")
		}), `Paths("user.show"): db down`},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			err := exportErr(t, a, static.URL("https://example.com"), tc.opt)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestPathsExpandNamedAndPatternRoutes(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	a.html("user.show", "/u/{id:[0-9]+}", plainDoc("user"))
	a.html("", "/files/{id...}", plainDoc("file"))
	res := statictest.Export(t, a, site(
		static.Paths("user.show", slugs("1", "2")),
		static.Paths("/files/{id...}", slugs("a/b c")),
	)...).OK()
	for _, f := range []string{"u/1.html", "u/2.html", "files/a/b c.html"} {
		if !res.HasFile(f) {
			t.Errorf("missing %s", f)
		}
	}
}

func TestExcludeGlobs(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	a.html("", "/admin", plainDoc("admin"))
	a.html("", "/admin/users", plainDoc("users"))
	a.html("", "/admin/users/1", plainDoc("one"))
	a.html("", "/drafts-1", plainDoc("draft"))
	res := statictest.Export(t, a, site(static.Exclude("/admin/*", "/drafts-*"))...).OK()
	if !res.HasFile("admin.html") || res.HasFile("admin/users.html") || res.HasFile("admin/users/1.html") || res.HasFile("drafts-1.html") {
		t.Fatalf("files: %+v", res.Report.Files)
	}
}

func TestTrailingSlashAlwaysLayout(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc(`<a href="/pricing/">p</a>`))
	a.html("", "/pricing", plainDoc(`<a href="../">home</a><a href="faq">faq</a>`))
	a.html("", "/pricing/faq", plainDoc("faq"))
	res := statictest.Export(t, a, site(static.TrailingSlash(static.Always))...).OK()
	for _, f := range []string{"index.html", "pricing/index.html", "pricing/faq/index.html"} {
		if !res.HasFile(f) {
			t.Errorf("missing %s", f)
		}
	}
	if loc, _, ok := res.Redirect("/pricing"); !ok || loc != "/pricing/" {
		t.Errorf("/pricing -> %q", loc)
	}
	if !strings.Contains(res.File("sitemap.xml"), "<loc>https://example.com/pricing/</loc>") {
		t.Errorf("sitemap:\n%s", res.File("sitemap.xml"))
	}
}

func TestBasePathRewrite(t *testing.T) {
	a := newApp()
	a.html("", "/", func(r *http.Request) string {
		n := secure.Nonce(r.Context())
		return doc(r, `<link rel="stylesheet" href="/site.css"><style nonce="`+n+`">.h{background:url(/bg.png)}</style>`,
			`<a href="/about">About</a> <a href="https://other.example/x">ext</a> <img srcset="/a.png 1x, /b.png 2x" alt="">`+
				`<a href="/repo/about">already</a>`)
	})
	a.html("", "/about", plainDoc("about"))
	pub := writeTree(t, map[string]string{"site.css": "body{background:url('/bg.png')}", "bg.png": "png", "a.png": "a", "b.png": "b"})
	res := statictest.Export(t, a, site(static.Base("/repo"), static.Public(pub),
		static.Redirect("/old", "/about", http.StatusMovedPermanently))...).OK()
	home := res.File("index.html")
	for _, want := range []string{`href="/repo/about"`, `href="/repo/site.css"`, `url(/repo/bg.png)`, `srcset="/repo/a.png 1x, /repo/b.png 2x"`, `href="https://other.example/x"`} {
		if !strings.Contains(home, want) {
			t.Errorf("index.html lacks %s:\n%s", want, home)
		}
	}
	if strings.Contains(home, "/repo/repo/") {
		t.Errorf("double prefix:\n%s", home)
	}
	if css := res.File("site.css"); css != "body{background:url('/repo/bg.png')}" {
		t.Errorf("site.css = %s", css)
	}
	if !strings.Contains(res.File("_redirects"), "/repo/old /repo/about 301") {
		t.Errorf("_redirects:\n%s", res.File("_redirects"))
	}
	if !strings.Contains(res.File("sitemap.xml"), "<loc>https://example.com/repo/about</loc>") {
		t.Errorf("sitemap:\n%s", res.File("sitemap.xml"))
	}
	// The hashed policy must match the rewritten <style>, not the rendered one.
	csp := res.Header("/repo/", "Content-Security-Policy")
	if r := res.Get("/repo/"); r.StatusCode != 200 || csp == "" {
		t.Fatalf("GET /repo/ = %d, CSP %q", r.StatusCode, csp)
	}
}

func TestFailedExportKeepsPreviousOutput(t *testing.T) {
	out := filepath.Join(t.TempDir(), "dist")
	good := newApp()
	good.html("", "/", plainDoc("v1"))
	if _, err := static.New(good, site()...).Export(context.Background(), static.ExportOptions{Out: out}); err != nil {
		t.Fatal(err)
	}
	bad := newApp()
	bad.html("", "/", plainDoc(`v2 <a href="/missing">x</a>`))
	_, err := static.New(bad, site()...).Export(context.Background(), static.ExportOptions{Out: out})
	if !errors.Is(err, static.ErrExport) {
		t.Fatalf("err = %v", err)
	}
	b, _ := os.ReadFile(filepath.Join(out, "index.html"))
	if !strings.Contains(string(b), "v1") {
		t.Fatalf("previous export was replaced: %s", b)
	}
	good2 := newApp()
	good2.html("", "/", plainDoc("v3"))
	if _, err := static.New(good2, site()...).Export(context.Background(), static.ExportOptions{Out: out}); err != nil {
		t.Fatal(err)
	}
	b, _ = os.ReadFile(filepath.Join(out, "index.html"))
	entries, _ := os.ReadDir(filepath.Dir(out))
	if !strings.Contains(string(b), "v3") || len(entries) != 1 {
		t.Fatalf("index.html = %s, siblings = %v", b, entries)
	}
}

func TestSitemapAndRobots(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	a.html("", "/hidden", func(r *http.Request) string {
		return doc(r, `<meta name="robots" content="noindex, follow">`, "hidden")
	})
	a.html("", "/described", func(r *http.Request) string {
		static.Describe(r.Context(), static.LastMod(time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)), static.Priority(0.8))
		return doc(r, "", "described")
	})
	a.html("", "/secret", func(r *http.Request) string {
		static.Describe(r.Context(), static.NoIndex())
		return doc(r, "", "secret")
	})
	a.html("", "/dup", func(r *http.Request) string {
		return doc(r, `<link rel="canonical" href="https://example.com/described"><meta property="article:modified_time" content="2025-01-02T03:04:05Z">`, "dup")
	})
	res := statictest.Export(t, a, site()...).OK()
	sm := res.File("sitemap.xml")
	want := "<?xml version=\"1.0\" encoding=\"UTF-8\"?>\n" +
		"<urlset xmlns=\"http://www.sitemaps.org/schemas/sitemap/0.9\">\n" +
		"  <url><loc>https://example.com/</loc></url>\n" +
		"  <url><loc>https://example.com/described</loc><lastmod>2026-03-04</lastmod><priority>0.8</priority></url>\n" +
		"</urlset>\n"
	if sm != want {
		t.Errorf("sitemap.xml:\n%s\nwant:\n%s", sm, want)
	}

	pub := writeTree(t, map[string]string{"robots.txt": "User-agent: *\nDisallow: /tmp\n"})
	kept := statictest.Export(t, a, site(static.Public(pub))...).OK()
	if kept.File("robots.txt") != "User-agent: *\nDisallow: /tmp\n" {
		t.Errorf("public robots.txt not kept: %q", kept.File("robots.txt"))
	}
	noindex := statictest.ExportWith(t, a, static.ExportOptions{NoIndex: true}, site(static.Public(pub))...).OK()
	if noindex.File("robots.txt") != "User-agent: *\nDisallow: /\n" || noindex.Header("/", "X-Robots-Tag") != "noindex" {
		t.Errorf("noindex robots %q, header %q", noindex.File("robots.txt"), noindex.Header("/", "X-Robots-Tag"))
	}
}

func TestAppServedSitemapWins(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	a.text("/sitemap.xml", "application/xml", "<urlset/>")
	res := statictest.Export(t, a, site()...).OK()
	if res.File("sitemap.xml") != "<urlset/>" {
		t.Fatalf("sitemap.xml = %q", res.File("sitemap.xml"))
	}
}

func TestAssetsFromManifestAndCrawl(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc(`<link rel="stylesheet" href="/assets/app-1a2b.css"><script src="/_fletch/alpine/cdn-9f.js" defer></script>`))
	a.r.Mount("/_fletch/alpine/", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/_fletch/alpine/cdn-9f.js" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "text/javascript")
		w.Header().Set("Cache-Control", "public, max-age=31536000, immutable")
		fmt.Fprint(w, "/*alpine*/")
	}))
	dist := writeTree(t, map[string]string{
		"manifest.json": `{"entries":{"app.css":{"logical":"app.css","url":"/assets/app-1a2b.css","content_type":"text/css"},` +
			`"font.woff2":{"logical":"font.woff2","url":"/assets/font-77.woff2"}}}`,
		"app-1a2b.css":    "@font-face{src:url(/assets/font-77.woff2)}",
		"app-1a2b.css.br": "br",
		"app-1a2b.css.gz": "gz",
		"font-77.woff2":   "font",
	})
	res := statictest.Export(t, a, site(static.Assets(dist))...).OK()
	for _, f := range []string{"assets/app-1a2b.css", "assets/font-77.woff2", "_fletch/alpine/cdn-9f.js"} {
		if !res.HasFile(f) {
			t.Errorf("missing %s", f)
		}
	}
	if res.HasFile("assets/app-1a2b.css.br") || res.HasFile("assets/app-1a2b.css.gz") || res.HasFile("assets/manifest.json") {
		t.Error("compressed siblings or the manifest were copied")
	}
	if got := res.Header("/assets/app-1a2b.css", "Cache-Control"); got != "public, max-age=31536000, immutable" {
		t.Errorf("asset Cache-Control = %q", got)
	}
}

func TestGlobalCSPWithDifferent404(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	a.html("", "/about", plainDoc("about"))
	a.r.Handle(http.MethodGet, "/not-found", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		w.WriteHeader(http.StatusNotFound)
		fmt.Fprint(w, doc(r, `<script nonce="`+secure.Nonce(r.Context())+`">report404()</script>`, "gone"))
	}))
	res := statictest.Export(t, a, site(static.NotFound("/not-found"), static.Exclude("/not-found"))...).OK()
	if res.Report.CSP != static.CSPGlobal {
		t.Fatalf("CSP = %s", res.Report.CSP)
	}
	// 404.html is served at any URL under the /* policy, so that policy
	// must also allow the 404 page's own inline script.
	if r := res.Get("/anything"); r.StatusCode != 404 || !strings.Contains(r.Header.Get("Content-Security-Policy"), "'sha256-") {
		t.Fatalf("404 = %d, CSP %q", r.StatusCode, r.Header.Get("Content-Security-Policy"))
	}
	h404 := sha256B64("report404()")
	if !strings.Contains(res.Header("/anything", "Content-Security-Policy"), h404) {
		t.Errorf("global CSP lacks the 404 script hash %s", h404)
	}
	h := res.File("_headers")
	if !strings.HasPrefix(h, "/*\n") || strings.Count(h, "Content-Security-Policy") != 1 {
		t.Errorf("_headers:\n%s", h)
	}
	if strings.Contains(res.File("404.html"), "http-equiv") {
		t.Error("404.html got a meta policy under a global header")
	}
}

func TestMetaFallbackWhenHeaderBudgetRunsOut(t *testing.T) {
	a := newApp()
	for i := range 101 {
		a.html("", fmt.Sprintf("/p%d", i), func(r *http.Request) string {
			return doc(r, `<script nonce="`+secure.Nonce(r.Context())+`">page(`+fmt.Sprint(i)+`)</script>`, "p")
		})
	}
	res := statictest.Export(t, a, site()...).OK()
	if res.Report.CSP != static.CSPMeta {
		t.Fatalf("CSP = %s", res.Report.CSP)
	}
	page := res.File("p7.html")
	if !strings.Contains(page, `<head><meta http-equiv="Content-Security-Policy" content="default-src &#39;self&#39;; script-src`) {
		t.Errorf("p7.html:\n%s", page)
	}
	csp := res.Header("/p7", "Content-Security-Policy")
	if csp != "frame-ancestors 'none'" {
		t.Errorf("header CSP = %q; it must not carry script-src beside the meta policy", csp)
	}
	if n := len(res.Report.Headers); n > 2 {
		t.Errorf("%d header rules, want the remainder hoisted", n)
	}
}

func TestPlainTargetManifest(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	res := statictest.ExportWith(t, a, static.ExportOptions{Target: static.Plain()},
		site(static.Redirect("/old", "/", http.StatusMovedPermanently))...).OK()
	var m struct {
		Redirects []static.RedirectRule `json:"redirects"`
		Files     []struct{ Path string }
	}
	if err := json.Unmarshal([]byte(res.File("static-manifest.json")), &m); err != nil {
		t.Fatal(err)
	}
	if len(m.Redirects) != 1 || m.Redirects[0].From != "/old" || res.HasFile("_redirects") || res.HasFile("_headers") {
		t.Fatalf("manifest %+v", m)
	}
	if !strings.Contains(res.File("index.html"), `http-equiv="Content-Security-Policy"`) {
		t.Error("plain target must deliver CSP by meta")
	}
}

func TestDryRunWritesNothing(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	res := statictest.ExportWith(t, a, static.ExportOptions{DryRun: true}, site()...).OK()
	if _, err := os.Stat(res.Dir); !os.IsNotExist(err) {
		t.Fatalf("dry run created %s", res.Dir)
	}
	if len(res.Report.Pages) != 1 {
		t.Fatalf("pages = %+v", res.Report.Pages)
	}
}

func TestHostGroupRoutes(t *testing.T) {
	a := newApp()
	a.html("", "/", plainDoc("home"))
	a.r.Host("docs.example.com").Handle(http.MethodGet, "/guide", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html")
		fmt.Fprint(w, "<p>guide</p>")
	}))
	if res := statictest.Export(t, a, site()...).OK(); res.HasFile("guide.html") {
		t.Fatal("a Host group route was exported without --host")
	}
	res := statictest.ExportWith(t, a, static.ExportOptions{Host: "docs.example.com"}, site()...).OK()
	if !res.HasFile("guide.html") {
		t.Fatalf("files %+v", res.Report.Files)
	}
}

func TestExportCommand(t *testing.T) {
	t.Chdir(t.TempDir())
	a := newApp()
	a.html("", "/", plainDoc("home"))
	var r cli.Runner
	var out bytes.Buffer
	r.Stdout, r.Stderr = &out, &out
	r.Add(static.New(a, site()...).Commands()...)

	if err := r.Run(context.Background(), []string{"export", "--json", "--write-config"}); err != nil {
		t.Fatalf("export: %v\n%s", err, out.String())
	}
	var rep static.Report
	if err := json.Unmarshal(out.Bytes(), &rep); err != nil {
		t.Fatalf("--json is not pure JSON: %v\n%s", err, out.String())
	}
	if rep.Target != "cloudflare" || len(rep.Pages) != 1 {
		t.Errorf("report %+v", rep)
	}
	for _, f := range []string{"dist/index.html", static.LastExportFile, "wrangler.jsonc"} {
		if _, err := os.Stat(f); err != nil {
			t.Errorf("missing %s", f)
		}
	}
	cfg, _ := os.ReadFile("wrangler.jsonc")
	if !strings.Contains(string(cfg), `"not_found_handling": "404-page"`) || !strings.Contains(string(cfg), `"html_handling": "drop-trailing-slash"`) {
		t.Errorf("wrangler.jsonc:\n%s", cfg)
	}
	if err := os.WriteFile("wrangler.jsonc", []byte("mine"), 0o644); err != nil {
		t.Fatal(err)
	}

	out.Reset()
	t.Setenv("NO_COLOR", "1")
	if err := r.Run(context.Background(), []string{"export", "--write-config", "--out", "build"}); err != nil {
		t.Fatalf("export: %v\n%s", err, out.String())
	}
	if b, _ := os.ReadFile("wrangler.jsonc"); string(b) != "mine" {
		t.Error("--write-config overwrote wrangler.jsonc")
	}
	if strings.Contains(out.String(), "\x1b[") || !strings.Contains(out.String(), "exported 1 page ·") {
		t.Errorf("human output:\n%s", out.String())
	}

	bad := newApp()
	bad.html("", "/", plainDoc(`<a href="/nope">x</a>`))
	var r2 cli.Runner
	r2.Stdout, r2.Stderr = &out, &out
	r2.Add(static.New(bad, site()...).Commands()...)
	if err := r2.Run(context.Background(), []string{"export", "--json"}); cli.ExitCode(err) != 1 {
		t.Fatalf("failing export exit code = %d (%v)", cli.ExitCode(err), err)
	}
}

func TestPreviewCommandServes(t *testing.T) {
	dir := writeTree(t, map[string]string{"index.html": "home"})
	a := newApp()
	var r cli.Runner
	pr, pw := io.Pipe()
	r.Stdout, r.Stderr = pw, io.Discard
	r.Add(static.New(a).Commands()...)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- r.Run(ctx, []string{"preview", "--json", "--port", "0", dir}) }()
	var info map[string]string
	if err := json.NewDecoder(pr).Decode(&info); err != nil {
		t.Fatal(err)
	}
	res, err := http.Get(info["url"])
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(res.Body)
	res.Body.Close()
	cancel()
	if err := <-done; err != nil || string(body) != "home" {
		t.Fatalf("body %q, err %v", body, err)
	}
}

func sha256B64(s string) string {
	sum := sha256.Sum256([]byte(s))
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}
