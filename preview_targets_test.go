package static_test

import (
	"net/http"
	"os"
	"testing"

	"github.com/fletchhq/static"
)

func previewOf(t *testing.T, files map[string]string, o static.PreviewOptions) *previewRunner {
	t.Helper()
	h, err := static.Preview(os.DirFS(writeTree(t, files)), o)
	if err != nil {
		t.Fatal(err)
	}
	return &previewRunner{t: t, h: h}
}

func po(target, base string, slash static.SlashPolicy) static.PreviewOptions {
	return static.PreviewOptions{Target: target, Base: base, Slash: slash}
}

type previewRunner struct {
	t *testing.T
	h http.Handler
}

func (p *previewRunner) run(cases []previewCase) {
	p.t.Helper()
	runPreviewCases(p.t, p.h, cases)
}

const vercelHeaderBlock = `{"src":"^/.*$","headers":{"X-Frame-Options":"DENY"},"continue":true}`

// TestVercelBuildOutputPreviewConformance pins the emulator to the Build
// Output API v3: routes run in order, redirects answer before headers are
// added, "continue" routes only add headers, a file moved by overrides
// answers only at its new path, and the route after the filesystem handler
// serves 404.html with status 404.
func TestVercelBuildOutputPreviewConformance(t *testing.T) {
	const dir = ".vercel/output/static/"
	cfg := `{"version":3,"routes":[
	  {"src":"^/old/?$","status":301,"headers":{"Location":"/about"}},
	  {"src":"^/blog/(.*)$","status":301,"headers":{"Location":"/news/$1"}},
	  {"src":"^/u/([^/]+)$","status":302,"headers":{"Location":"/users/$1"}},
	  ` + vercelHeaderBlock + `,
	  {"src":"^/assets/.*$","headers":{"Cache-Control":"public, max-age=31536000, immutable"},"continue":true},
	  {"handle":"filesystem"},
	  {"src":"/(.*)","dest":"/404.html","status":404}
	],"overrides":{"about.html":{"path":"about"},"docs/intro.html":{"path":"docs/intro"}}}`
	p := previewOf(t, map[string]string{
		".vercel/output/config.json": cfg,
		dir + "index.html":           "home",
		dir + "about.html":           "about",
		dir + "docs/intro.html":      "intro",
		dir + "docs/index.html":      "docs index",
		dir + "pricing.html":         "raw pricing",
		dir + "llms.txt":             "llms",
		dir + "404.html":             "root 404",
		dir + "assets/app.css":       "body{}",
	}, po("vercel", "", static.Never))
	deny := map[string]string{"X-Frame-Options": "DENY"}
	p.run([]previewCase{
		{path: "/", status: 200, body: "home", headers: deny},
		{path: "/about", status: 200, body: "about", headers: deny},
		{path: "/about.html", status: 404, body: "root 404", headers: deny},
		{path: "/docs/intro", status: 200, body: "intro"},
		{path: "/docs", status: 200, body: "docs index"},
		{path: "/docs/", status: 200, body: "docs index"},
		{path: "/pricing.html", status: 200, body: "raw pricing"},
		{path: "/llms.txt", status: 200, body: "llms", headers: map[string]string{"Content-Type": "text/plain; charset=utf-8"}},
		{path: "/old", status: 301, location: "/about", headers: map[string]string{"X-Frame-Options": ""}},
		{path: "/old/", status: 301, location: "/about"},
		{path: "/old?x=1", status: 301, location: "/about?x=1"},
		{path: "/blog/2024/post", status: 301, location: "/news/2024/post"},
		{path: "/u/42", status: 302, location: "/users/42"},
		{path: "/assets/app.css", status: 200, headers: map[string]string{"Cache-Control": "public, max-age=31536000, immutable", "X-Frame-Options": "DENY"}},
		{path: "/missing", status: 404, body: "root 404", headers: deny},
		{path: "/config.json", status: 404, body: "root 404"},
	})
}

func TestVercelBuildOutputPreviewTrailingSlash(t *testing.T) {
	const dir = ".vercel/output/static/"
	p := previewOf(t, map[string]string{
		".vercel/output/config.json": `{"version":3,"routes":[
		  {"src":"^/pricing$","status":308,"headers":{"Location":"/pricing/"}},
		  {"handle":"filesystem"},
		  {"src":"/(.*)","dest":"/404.html","status":404}]}`,
		dir + "index.html":         "home",
		dir + "pricing/index.html": "pricing",
		dir + "404.html":           "nf",
	}, po("vercel", "", static.Always))
	p.run([]previewCase{
		{path: "/pricing", status: 308, location: "/pricing/"},
		{path: "/pricing/", status: 200, body: "pricing"},
		{path: "/nope/", status: 404, body: "nf"},
	})
}

// TestVercelJSONPreviewConformance pins vercel.json mode: redirects first,
// cleanUrls serves x.html at /x and moves /x.html there with a 308,
// trailingSlash false moves /x/ to /x, and headers follow the source
// patterns.
func TestVercelJSONPreviewConformance(t *testing.T) {
	p := previewOf(t, map[string]string{
		"vercel.json": `{"cleanUrls":true,"trailingSlash":false,
		  "redirects":[
		    {"source":"/old","destination":"/about","statusCode":301},
		    {"source":"/blog/:path*","destination":"/news/:path*","statusCode":301},
		    {"source":"/u/:id","destination":"/users/:id","statusCode":302}],
		  "headers":[
		    {"source":"/(.*)","headers":[{"key":"X-Frame-Options","value":"DENY"}]},
		    {"source":"/assets/(.*)","headers":[{"key":"Cache-Control","value":"public, max-age=31536000, immutable"}]}]}`,
		"index.html":      "home",
		"about.html":      "about",
		"docs/intro.html": "intro",
		"docs/index.html": "docs index",
		"llms.txt":        "llms",
		"404.html":        "root 404",
		"assets/app.css":  "body{}",
	}, po("vercel", "", static.Never))
	deny := map[string]string{"X-Frame-Options": "DENY"}
	p.run([]previewCase{
		{path: "/", status: 200, body: "home", headers: deny},
		{path: "/index.html", status: 308, location: "/"},
		{path: "/about", status: 200, body: "about", headers: deny},
		{path: "/about.html", status: 308, location: "/about"},
		{path: "/about/", status: 308, location: "/about"},
		{path: "/docs", status: 200, body: "docs index"},
		{path: "/docs/", status: 308, location: "/docs"},
		{path: "/docs/index.html", status: 308, location: "/docs"},
		{path: "/docs/intro", status: 200, body: "intro"},
		{path: "/llms.txt", status: 200, body: "llms"},
		{path: "/old", status: 301, location: "/about"},
		{path: "/old?x=1", status: 301, location: "/about?x=1"},
		{path: "/blog/2024/post", status: 301, location: "/news/2024/post"},
		{path: "/u/42", status: 302, location: "/users/42"},
		{path: "/assets/app.css", status: 200, headers: map[string]string{"Cache-Control": "public, max-age=31536000, immutable", "X-Frame-Options": "DENY"}},
		{path: "/missing", status: 404, body: "root 404", headers: deny},
	})
}

func TestVercelJSONPreviewTrailingSlash(t *testing.T) {
	p := previewOf(t, map[string]string{
		"vercel.json":        `{"cleanUrls":true,"trailingSlash":true}`,
		"index.html":         "home",
		"pricing/index.html": "pricing",
		"404.html":           "nf",
	}, po("vercel", "", static.Always))
	p.run([]previewCase{
		{path: "/pricing", status: 308, location: "/pricing/"},
		{path: "/pricing/", status: 200, body: "pricing"},
		{path: "/pricing/index.html", status: 308, location: "/pricing/"},
		{path: "/nope/", status: 404, body: "nf"},
	})
}

// TestNetlifyPreviewConformance pins Netlify: Pretty URLs serve x.html at /x
// and move /x.html and /x/ there with a 301, a directory index moves /x to
// /x/, a rule is shadowed by an existing file unless it ends in !, a 200
// rule rewrites, _redirects and _headers are not served, and the nearest
// 404.html answers misses.
func TestNetlifyPreviewConformance(t *testing.T) {
	p := previewOf(t, map[string]string{
		"index.html":      "home",
		"about.html":      "about",
		"pricing.html":    "pricing",
		"docs/index.html": "docs index",
		"docs/intro.html": "intro",
		"llms.txt":        "llms",
		"404.html":        "root 404",
		"guides/404.html": "guides 404",
		"assets/app.css":  "body{}",
		"_redirects": "/old /pricing 301\n/old/ /pricing 301\n/blog/* /news/:splat 301\n/u/:id /users/:id 302\n" +
			"/about /team 301\n/pricing /team 301!\n/app/* /pricing 200\n",
		"_headers": "/*\n  X-Frame-Options: DENY\n\n/assets/*\n  Cache-Control: public, max-age=31536000, immutable\n\n/pricing.html\n  X-Test: x\n",
	}, po("netlify", "", static.Never))
	deny := map[string]string{"X-Frame-Options": "DENY"}
	p.run([]previewCase{
		{path: "/", status: 200, body: "home", headers: deny},
		{path: "/index.html", status: 301, location: "/"},
		{path: "/about", status: 200, body: "about", headers: deny},
		{path: "/about.html", status: 301, location: "/about"},
		{path: "/about/", status: 301, location: "/about"},
		{path: "/pricing", status: 301, location: "/team"},
		{path: "/pricing.html", status: 301, location: "/pricing"},
		{path: "/docs", status: 301, location: "/docs/"},
		{path: "/docs/", status: 200, body: "docs index"},
		{path: "/docs/index.html", status: 301, location: "/docs/"},
		{path: "/docs/intro", status: 200, body: "intro"},
		{path: "/docs/intro/", status: 301, location: "/docs/intro"},
		{path: "/llms.txt", status: 200, body: "llms"},
		{path: "/old", status: 301, location: "/pricing", headers: map[string]string{"X-Frame-Options": ""}},
		{path: "/old/", status: 301, location: "/pricing"},
		{path: "/old?x=1", status: 301, location: "/pricing?x=1"},
		{path: "/blog/2024/post", status: 301, location: "/news/2024/post"},
		{path: "/u/42", status: 302, location: "/users/42"},
		{path: "/app/anything", status: 200, body: "pricing"},
		{path: "/assets/app.css", status: 200, headers: map[string]string{"Cache-Control": "public, max-age=31536000, immutable"}},
		{path: "/missing", status: 404, body: "root 404", headers: deny},
		{path: "/guides/nope", status: 404, body: "guides 404"},
		{path: "/_redirects", status: 404, body: "root 404"},
		{path: "/_headers", status: 404, body: "root 404"},
	})
}

func TestNetlifyPreviewForceTrailingSlash(t *testing.T) {
	p := previewOf(t, map[string]string{
		"index.html":         "home",
		"pricing/index.html": "pricing",
		"404.html":           "nf",
	}, po("netlify", "", static.Always))
	p.run([]previewCase{
		{path: "/pricing", status: 301, location: "/pricing/"},
		{path: "/pricing/", status: 200, body: "pricing"},
		{path: "/pricing/index.html", status: 301, location: "/pricing/"},
	})
}

// TestGitHubPagesPreviewConformance pins GitHub Pages: no rule files or
// headers, x.html answers /x and /x.html, a directory moves /x to /x/, /x/
// does not reach x.html, files starting with _ are served (.nojekyll), only
// the root 404.html answers misses, and a project page is served under its
// base path.
func TestGitHubPagesPreviewConformance(t *testing.T) {
	files := map[string]string{
		".nojekyll":       "",
		"index.html":      "home",
		"pricing.html":    "pricing",
		"docs/index.html": "docs index",
		"docs/intro.html": "intro",
		"old.html":        `<meta http-equiv="refresh" content="0;url=/pricing">`,
		"old/index.html":  `<meta http-equiv="refresh" content="0;url=/pricing">`,
		"llms.txt":        "llms",
		"404.html":        "root 404",
		"docs/404.html":   "docs 404",
		"_fletch/a.js":    "js",
		"_redirects":      "/pricing /x 301\n",
		"_headers":        "/*\n  X-Frame-Options: DENY\n",
	}
	none := map[string]string{"X-Frame-Options": ""}
	t.Run("root", func(t *testing.T) {
		previewOf(t, files, po("github-pages", "", static.Never)).run([]previewCase{
			{path: "/", status: 200, body: "home", headers: none},
			{path: "/pricing", status: 200, body: "pricing"},
			{path: "/pricing.html", status: 200, body: "pricing"},
			{path: "/pricing/", status: 404, body: "root 404"},
			{path: "/docs", status: 301, location: "/docs/"},
			{path: "/docs/", status: 200, body: "docs index"},
			{path: "/docs/index.html", status: 200, body: "docs index"},
			{path: "/docs/intro", status: 200, body: "intro"},
			{path: "/old", status: 200, body: `http-equiv="refresh"`},
			{path: "/old/", status: 200, body: `http-equiv="refresh"`},
			{path: "/llms.txt", status: 200, body: "llms"},
			{path: "/_fletch/a.js", status: 200, body: "js"},
			{path: "/_redirects", status: 200, body: "/pricing /x 301"},
			{path: "/missing", status: 404, body: "root 404"},
			{path: "/docs/missing", status: 404, body: "root 404"},
		})
	})
	t.Run("project page", func(t *testing.T) {
		previewOf(t, files, po("gh-pages", "/repo", static.Never)).run([]previewCase{
			{path: "/repo", status: 200, body: "home"},
			{path: "/repo/", status: 200, body: "home"},
			{path: "/repo/pricing", status: 200, body: "pricing"},
			{path: "/repo/docs", status: 301, location: "/repo/docs/"},
			{path: "/repo/old", status: 200, body: `http-equiv="refresh"`},
			{path: "/repo/missing", status: 404, body: "root 404"},
			{path: "/pricing", status: 404, body: "root 404"},
		})
	})
}

func TestPlainPreviewConformance(t *testing.T) {
	p := previewOf(t, map[string]string{
		"index.html":      "home",
		"about.html":      "about",
		"docs/index.html": "docs index",
		"llms.txt":        "llms",
		"404.html":        "root 404",
		"guides/404.html": "guides 404",
		"_redirects":      "/about /x 301\n",
		"_headers":        "/*\n  X-Frame-Options: DENY\n",
	}, po("plain", "", static.Never))
	none := map[string]string{"X-Frame-Options": ""}
	p.run([]previewCase{
		{path: "/", status: 200, body: "home", headers: none},
		{path: "/about", status: 200, body: "about"},
		{path: "/about.html", status: 200, body: "about"},
		{path: "/about/", status: 200, body: "about"},
		{path: "/docs", status: 200, body: "docs index"},
		{path: "/docs/", status: 200, body: "docs index"},
		{path: "/llms.txt", status: 200, body: "llms"},
		{path: "/_redirects", status: 200, body: "/about /x 301"},
		{path: "/missing", status: 404, body: "root 404"},
		{path: "/guides/nope", status: 404, body: "guides 404"},
	})
}

func TestPreviewAcceptsEveryTarget(t *testing.T) {
	for _, name := range static.TargetNames {
		if _, err := static.Preview(os.DirFS(t.TempDir()), static.PreviewOptions{Target: name}); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
}
