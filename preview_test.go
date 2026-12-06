package static_test

import (
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"

	"github.com/fletchhq/static"
)

type previewCase struct {
	path     string
	status   int
	location string
	body     string            // substring of the body
	headers  map[string]string // "" means the header must be absent
}

func runPreviewCases(t *testing.T, h http.Handler, cases []previewCase) {
	t.Helper()
	for _, tc := range cases {
		t.Run(tc.path, func(t *testing.T) {
			rec := httptest.NewRecorder()
			h.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, tc.path, nil))
			res := rec.Result()
			body, _ := io.ReadAll(res.Body)
			if res.StatusCode != tc.status {
				t.Fatalf("status = %d, want %d (body %q)", res.StatusCode, tc.status, body)
			}
			if got := res.Header.Get("Location"); got != tc.location {
				t.Errorf("Location = %q, want %q", got, tc.location)
			}
			if !strings.Contains(string(body), tc.body) {
				t.Errorf("body %q lacks %q", body, tc.body)
			}
			for name, want := range tc.headers {
				if got := res.Header.Get(name); got != want {
					t.Errorf("%s = %q, want %q", name, got, want)
				}
			}
		})
	}
}

// TestCloudflarePreviewConformance pins the emulator to Cloudflare's
// documented behavior: _redirects run before assets, html_handling
// drop-trailing-slash canonicalizes with 307s, _headers apply to served
// assets and 404s (not redirects), "! Name" detaches a header, and
// not_found_handling 404-page serves the nearest 404.html.
func TestCloudflarePreviewConformance(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"index.html":          "home",
		"pricing.html":        "pricing",
		"docs/index.html":     "docs index",
		"docs/intro.html":     "intro",
		"llms.txt":            "llms",
		"404.html":            "root 404",
		"guides/404.html":     "guides 404",
		"assets/app-123.css":  "body{}",
		"_redirects":          "/old /pricing 301\n/old/ /pricing 301\n/blog/* /news/:splat 301\n/u/:id /users/:id 302\n",
		"_headers":            "/*\n  X-Frame-Options: DENY\n\n/assets/*\n  Cache-Control: public, max-age=31536000, immutable\n\n/pricing\n  X-Test: pricing\n  ! X-Frame-Options\n",
		"guides/getting.html": "guide",
	})
	h, err := static.Preview(os.DirFS(dir), static.PreviewOptions{Target: "cloudflare"})
	if err != nil {
		t.Fatal(err)
	}
	deny := map[string]string{"X-Frame-Options": "DENY"}
	runPreviewCases(t, h, []previewCase{
		{path: "/", status: 200, body: "home", headers: deny},
		{path: "/index.html", status: 307, location: "/"},
		{path: "/pricing", status: 200, body: "pricing", headers: map[string]string{"X-Test": "pricing", "X-Frame-Options": ""}},
		{path: "/pricing/", status: 307, location: "/pricing"},
		{path: "/pricing.html", status: 307, location: "/pricing"},
		{path: "/docs", status: 200, body: "docs index"},
		{path: "/docs/", status: 307, location: "/docs"},
		{path: "/docs/index.html", status: 307, location: "/docs"},
		{path: "/docs/intro", status: 200, body: "intro"},
		{path: "/llms.txt", status: 200, body: "llms", headers: map[string]string{"Content-Type": "text/plain; charset=utf-8"}},
		{path: "/old", status: 301, location: "/pricing", headers: map[string]string{"X-Frame-Options": ""}},
		{path: "/old/", status: 301, location: "/pricing"},
		{path: "/old?x=1", status: 301, location: "/pricing?x=1"},
		{path: "/blog/2024/post", status: 301, location: "/news/2024/post"},
		{path: "/u/42", status: 302, location: "/users/42"},
		{path: "/assets/app-123.css", status: 200, headers: map[string]string{"Cache-Control": "public, max-age=31536000, immutable"}},
		{path: "/missing", status: 404, body: "root 404", headers: deny},
		{path: "/guides/nope", status: 404, body: "guides 404"},
		{path: "/guides/getting", status: 200, body: "guide"},
		{path: "/_redirects", status: 404, body: "root 404"},
		{path: "/_headers", status: 404, body: "root 404"},
	})
}

func TestCloudflarePreviewForceTrailingSlash(t *testing.T) {
	dir := writeTree(t, map[string]string{
		"index.html":         "home",
		"pricing/index.html": "pricing",
		"404.html":           "nf",
	})
	h, err := static.Preview(os.DirFS(dir), static.PreviewOptions{Slash: static.Always})
	if err != nil {
		t.Fatal(err)
	}
	runPreviewCases(t, h, []previewCase{
		{path: "/pricing", status: 307, location: "/pricing/"},
		{path: "/pricing/", status: 200, body: "pricing"},
		{path: "/pricing/index.html", status: 307, location: "/pricing/"},
		{path: "/nope/", status: 404, body: "nf"},
	})
}

func TestPreviewBasePath(t *testing.T) {
	dir := writeTree(t, map[string]string{"index.html": "home", "pricing.html": "pricing", "404.html": "nf"})
	h, err := static.Preview(os.DirFS(dir), static.PreviewOptions{Base: "/repo/"})
	if err != nil {
		t.Fatal(err)
	}
	runPreviewCases(t, h, []previewCase{
		{path: "/repo/", status: 200, body: "home"},
		{path: "/repo/pricing", status: 200, body: "pricing"},
		{path: "/repo/pricing/", status: 307, location: "/repo/pricing"},
		{path: "/pricing", status: 404, body: "nf"},
	})
}

func TestPlainPreviewIgnoresRuleFiles(t *testing.T) {
	dir := writeTree(t, map[string]string{"index.html": "home", "about.html": "about", "_redirects": "/about /x 301\n"})
	h, err := static.Preview(os.DirFS(dir), static.PreviewOptions{Target: "plain"})
	if err != nil {
		t.Fatal(err)
	}
	runPreviewCases(t, h, []previewCase{
		{path: "/about", status: 200, body: "about"},
		{path: "/_redirects", status: 200, body: "/about /x 301"},
	})
}

func TestPreviewUnknownTarget(t *testing.T) {
	if _, err := static.Preview(os.DirFS(t.TempDir()), static.PreviewOptions{Target: "geocities"}); err == nil {
		t.Fatal("want an error")
	}
}
