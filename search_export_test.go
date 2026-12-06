package static_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/fletchhq/fletch/router/secure"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/search"
	"github.com/fletchhq/static/statictest"
)

// searchSite is a docs site whose pages load the search client under the
// app's nonce CSP, with a noindex page and a page outside the docs.
func searchSite(t *testing.T) (*testApp, []static.Option) {
	t.Helper()
	a := newApp()
	page := func(title, body string) func(*http.Request) string {
		return func(r *http.Request) string {
			n := secure.Nonce(r.Context())
			return doc(r, `<script nonce="`+n+`" src="/_search/client.js" defer></script>`,
				`<nav><a href="/">Home</a> <a href="/docs/router">Router</a> <a href="/docs/crest">Crest</a> <a href="/drafts">Drafts</a></nav>`+
					`<div data-fletch-search><input type="search"><ol data-fletch-search-results hidden></ol></div>`+
					`<main data-pagefind-body><h1>`+title+`</h1>`+body+`</main>`)
		}
	}
	a.html("home", "/", page("Fletch", "<p>An all-Go framework.</p>"))
	a.html("router", "/docs/router", page("Router", "<p>Typed routes and middleware.</p>"))
	a.html("crest", "/docs/crest", page("Crest", "<p>Templates that compile to Go routes.</p>"))
	a.html("drafts", "/drafts", func(r *http.Request) string {
		return doc(r, `<meta name="robots" content="noindex">`, `<main data-pagefind-body><h1>Draft routes</h1></main>`)
	})
	return a, []static.Option{static.URL("https://example.com")}
}

func searchIndex(t *testing.T, res *statictest.Result) (urls []string) {
	t.Helper()
	var ix struct {
		V int `json:"v"`
		D []struct {
			U string `json:"u"`
		} `json:"d"`
	}
	if err := json.Unmarshal([]byte(res.File("_search/index.json")), &ix); err != nil {
		t.Fatal(err)
	}
	for _, d := range ix.D {
		urls = append(urls, d.U)
	}
	return urls
}

func TestExportSearchIndex(t *testing.T) {
	a, opts := searchSite(t)
	res := statictest.Export(t, a, append(opts, static.Search())...).OK()
	if d := res.Diagnostics(""); len(d) != 0 {
		t.Fatalf("diagnostics: %+v", d)
	}
	if got := searchIndex(t, res); !slices.Equal(got, []string{"/", "/docs/crest", "/docs/router"}) {
		t.Errorf("indexed %v, want every page except the noindex one", got)
	}
	if got := res.File("_search/client.js"); got != string(search.Client()) {
		t.Error("_search/client.js is not the embedded client")
	}
	if ct := res.Header("/_search/index.json", "Content-Type"); !strings.HasPrefix(ct, "application/json") {
		t.Errorf("index.json served as %q", ct)
	}
	csp := res.Header("/docs/router", "Content-Security-Policy")
	if !strings.Contains(csp, "'self'") || strings.Contains(csp, "nonce") {
		t.Errorf("CSP %q must allow the same-origin client without a nonce", csp)
	}
	var generated []string
	for _, f := range res.Report.Files {
		if strings.HasPrefix(f.Path, "_search/") {
			generated = append(generated, f.Path+":"+f.Kind)
		}
	}
	if !slices.Equal(generated, []string{"_search/client.js:generated", "_search/index.json:generated"}) {
		t.Errorf("report files = %v", generated)
	}
}

func TestExportWithoutSearchHasNoIndex(t *testing.T) {
	a, opts := searchSite(t)
	res := statictest.Export(t, a, opts...)
	if res.HasFile("_search/index.json") {
		t.Error("an export without static.Search wrote a search index")
	}
	if !res.HasDiagnostic(static.CodeBrokenLink, "") {
		t.Error("a page loading /_search/client.js without static.Search should report a broken link")
	}
}

func TestExportSearchIncludeAndBase(t *testing.T) {
	a, opts := searchSite(t)
	res := statictest.ExportWith(t, a, static.ExportOptions{Base: "/repo"},
		append(opts, static.Search(search.Include("/docs/*"), search.Exclude("/docs/crest")))...).OK()
	if d := res.Diagnostics(""); len(d) != 0 {
		t.Fatalf("diagnostics: %+v", d)
	}
	if got := searchIndex(t, res); !slices.Equal(got, []string{"/repo/docs/router"}) {
		t.Errorf("indexed %v, want the included docs page under the base path", got)
	}
}

func TestExportSearchShards(t *testing.T) {
	a, opts := searchSite(t)
	res := statictest.Export(t, a, append(opts, static.Search(search.ShardSize(64)))...).OK()
	if d := res.Diagnostics(""); len(d) != 0 {
		t.Fatalf("diagnostics: %+v", d)
	}
	for _, p := range []string{"_search/x-0.json", "_search/t-66.json"} {
		if !res.HasFile(p) {
			t.Errorf("sharded export lacks %s", p)
		}
	}
}

func TestExportSearchCollidesWithPublicFile(t *testing.T) {
	a, opts := searchSite(t)
	pub := writeTree(t, map[string]string{"_search/index.json": "{}"})
	res := statictest.Export(t, a, append(opts, static.Public(pub), static.Search())...)
	if !res.HasDiagnostic(static.CodePathCollision, "") {
		t.Error("public/_search/index.json and the generated index should collide (S011)")
	}
}

func TestExportPagefind(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("the fake pagefind is a shell script")
	}
	bin := t.TempDir()
	script := "#!/bin/sh\n[ \"$1\" = --site ] || exit 2\nmkdir -p \"$2/pagefind\" && echo ok > \"$2/pagefind/pagefind.js\"\n"
	if err := os.WriteFile(filepath.Join(bin, "pagefind"), []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+string(os.PathListSeparator)+os.Getenv("PATH"))
	a, opts := searchSite(t)
	res := statictest.ExportWith(t, a, static.ExportOptions{Pagefind: true}, append(opts, static.Search())...).OK()
	if _, err := os.Stat(filepath.Join(res.Dir, "pagefind", "pagefind.js")); err != nil {
		t.Errorf("pagefind did not run over the export: %v", err)
	}

	vercel := statictest.ExportWith(t, a, static.ExportOptions{Pagefind: true, Target: static.Vercel()}, append(opts, static.Search())...).OK()
	if _, err := os.Stat(filepath.Join(vercel.Dir, ".vercel", "output", "static", "pagefind", "pagefind.js")); err != nil {
		t.Errorf("pagefind did not run over the Vercel static dir: %v", err)
	}
}

func TestExportPagefindMissing(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	a, opts := searchSite(t)
	_, err := static.New(a, append(opts, static.Search())...).Export(t.Context(), static.ExportOptions{Out: t.TempDir(), Pagefind: true})
	if err == nil || errors.Is(err, static.ErrExport) || !strings.Contains(err.Error(), "pagefind") {
		t.Errorf("Export with Pagefind and no binary = %v, want a pagefind error", err)
	}
}
