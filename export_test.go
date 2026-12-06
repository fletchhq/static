package static_test

import (
	"context"
	"io"
	"net/http"
	"strings"
	"testing"

	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/fletch/router/secure"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/statictest"
)

// siteApp is a small marketing site: pages, a parameterized docs route, a
// text file, a handler redirect, a public dir and a cross-origin form.
func siteApp(t *testing.T) (*testApp, []static.Option) {
	t.Helper()
	a := newApp()
	nav := `<nav><a href="/">Home</a> <a href="/about">About</a> <a href="/pricing#plans">Plans</a> ` +
		`<a href="/docs/intro">Docs</a> <a href="/old">Old</a> <a href="/blog/hello">Blog</a></nav>`
	a.html("home", "/", func(r *http.Request) string {
		n := secure.Nonce(r.Context())
		return doc(r, `<link rel="icon" href="/favicon.ico"><style nonce="`+n+`">body{margin:0}</style>`+
			`<script nonce="`+n+`" type="application/ld+json">{"@type":"WebSite"}</script>`+
			`<script nonce="`+n+`" defer src="/app.js"></script>`, nav+
			`<form action="https://formspree.io/f/abc" method="post"><input type="email" name="email"></form>`)
	})
	a.html("about", "/about", plainDoc(nav+`<h1 id="team">About</h1>`))
	a.html("pricing", "/pricing", plainDoc(nav+`<section id="plans">Plans</section>`))
	a.html("docs.show", "/docs/{slug}", func(r *http.Request) string {
		static.Describe(r.Context(), static.Source("content/docs/"+r.PathValue("slug")+".md"))
		return doc(r, "", nav+`<h1>`+r.PathValue("slug")+`</h1><a href="setup">Setup</a>`)
	})
	a.text("/llms.txt", "text/plain; charset=utf-8", "# Site\n")
	a.r.Handle(http.MethodGet, "/old", http.RedirectHandler("/about", http.StatusMovedPermanently))
	router.GetHTML(a.r, "account", "/account", func(*router.Ctx, *privIn) (router.Renderer, error) {
		return htmlPage("<p>private</p>"), nil
	})
	pub := writeTree(t, map[string]string{
		"app.js":      "console.log(1)\n",
		"favicon.ico": "ico",
		".DS_Store":   "x",
	})
	return a, []static.Option{
		static.URL("https://example.com"),
		static.Public(pub),
		static.Assets(pub + "/dist"),
		static.Paths("docs.show", func(context.Context) ([]map[string]string, error) {
			return []map[string]string{{"slug": "intro"}, {"slug": "setup"}}, nil
		}),
		static.Redirect("/blog/*", "/news/*", http.StatusMovedPermanently),
	}
}

func TestExportSite(t *testing.T) {
	a, opts := siteApp(t)
	res := statictest.Export(t, a, opts...).OK()

	for _, f := range []string{"index.html", "about.html", "pricing.html", "docs/intro.html", "docs/setup.html",
		"llms.txt", "app.js", "favicon.ico", "404.html", "sitemap.xml", "robots.txt", "_redirects", "_headers"} {
		if !res.HasFile(f) {
			t.Errorf("missing %s", f)
		}
	}
	for _, f := range []string{"account.html", ".DS_Store", "old.html"} {
		if res.HasFile(f) {
			t.Errorf("unexpected %s", f)
		}
	}
	// Only the home page has an inline <style>, so its policy differs.
	if got := res.Report.CSP; got != static.CSPPerPath {
		t.Errorf("CSP strategy = %q, want per-path", got)
	}
	if home, about := res.Header("/", "Content-Security-Policy"), res.Header("/about", "Content-Security-Policy"); home == about || !strings.Contains(home, "style-src 'self' 'sha256-") {
		t.Errorf("home CSP %q vs about %q", home, about)
	}
	home := res.File("index.html")
	if strings.Contains(home, "nonce=") {
		t.Errorf("nonce left in index.html:\n%s", home)
	}
	redirects := res.File("_redirects")
	for _, want := range []string{"/blog/* /news/:splat 301", "/old /about 301", "/old/ /about 301"} {
		if !strings.Contains(redirects, want) {
			t.Errorf("_redirects lacks %q:\n%s", want, redirects)
		}
	}
	csp := res.Header("/about", "Content-Security-Policy")
	if !strings.Contains(csp, "'sha256-") || strings.Contains(csp, "nonce") {
		t.Errorf("CSP = %q", csp)
	}
	if got := res.Header("/about", "Strict-Transport-Security"); got == "" {
		t.Error("HSTS missing: https site URL should set req.TLS")
	}
	if loc, status, ok := res.Redirect("/old"); !ok || loc != "/about" || status != 301 {
		t.Errorf("/old -> %q %d %v", loc, status, ok)
	}
	sm := res.File("sitemap.xml")
	if !strings.Contains(sm, "<loc>https://example.com/docs/intro</loc>") || strings.Contains(sm, "/old") {
		t.Errorf("sitemap:\n%s", sm)
	}
	if !strings.Contains(res.File("robots.txt"), "Sitemap: https://example.com/sitemap.xml") {
		t.Errorf("robots:\n%s", res.File("robots.txt"))
	}
	if r := res.Get("/nope"); r.StatusCode != 404 {
		t.Errorf("/nope = %d", r.StatusCode)
	}
	if body, _ := io.ReadAll(res.Get("/llms.txt").Body); string(body) != "# Site\n" {
		t.Errorf("llms.txt = %q", body)
	}
}
