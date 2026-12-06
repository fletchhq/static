package static_test

import (
	"context"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/fletchhq/static"
)

func plainExport(t *testing.T) string {
	t.Helper()
	a, opts := siteApp(t)
	out := filepath.Join(t.TempDir(), "dist")
	if _, err := static.New(a, opts...).Export(context.Background(), static.ExportOptions{Out: out, Target: static.Plain()}); err != nil {
		t.Fatal(err)
	}
	return out
}

func TestFromFSServesPlainExport(t *testing.T) {
	out := plainExport(t)
	h := static.FromFS(os.DirFS(out))

	about := send(h, http.MethodGet, "/about")
	want, err := os.ReadFile(filepath.Join(out, "about.html"))
	if err != nil {
		t.Fatal(err)
	}
	if about.Code != http.StatusOK || about.Body.String() != string(want) {
		t.Fatalf("/about: %d, body from about.html = %v", about.Code, about.Body.String() == string(want))
	}
	if ct := about.Header().Get("Content-Type"); !strings.HasPrefix(ct, "text/html") {
		t.Errorf("Content-Type = %q", ct)
	}
	sum := sha256.Sum256(want)
	tag := `"sha256-` + base64.StdEncoding.EncodeToString(sum[:]) + `"`
	if about.Header().Get("ETag") != tag {
		t.Fatalf("ETag = %q, want %q", about.Header().Get("ETag"), tag)
	}
	if about.Header().Get("X-Content-Type-Options") != "nosniff" || about.Header().Get("Strict-Transport-Security") == "" {
		t.Errorf("manifest header rules not applied: %v", about.Header())
	}
	if !strings.Contains(about.Body.String(), `<meta http-equiv="Content-Security-Policy"`) || strings.Contains(about.Body.String(), "nonce") {
		t.Error("the plain export's hashed meta CSP is not what was served")
	}
	if got := about.Header().Get("Cache-Control"); got != "public, max-age=0, must-revalidate" {
		t.Errorf("Cache-Control = %q", got)
	}

	if rec := send(h, http.MethodGet, "/about", "If-None-Match", tag); rec.Code != http.StatusNotModified || rec.Body.Len() != 0 {
		t.Errorf("If-None-Match: %d with %d body bytes", rec.Code, rec.Body.Len())
	}
	if rec := send(h, http.MethodHead, "/about"); rec.Code != http.StatusOK || rec.Body.Len() != 0 || rec.Header().Get("Content-Length") != strconv.Itoa(len(want)) {
		t.Errorf("HEAD: %d, %d body bytes, Content-Length %q", rec.Code, rec.Body.Len(), rec.Header().Get("Content-Length"))
	}
	for _, enc := range []string{"br", "gzip"} {
		rec := send(h, http.MethodGet, "/about", "Accept-Encoding", enc)
		if rec.Header().Get("Content-Encoding") != enc || decode(t, rec) != string(want) {
			t.Errorf("Accept-Encoding %s: Content-Encoding %q", enc, rec.Header().Get("Content-Encoding"))
		}
		if !strings.Contains(rec.Header().Get("Vary"), "Accept-Encoding") {
			t.Errorf("Accept-Encoding %s: Vary = %q", enc, rec.Header().Get("Vary"))
		}
	}

	for _, tc := range []struct {
		path, file string
	}{
		{"/", "index.html"},
		{"/docs/intro", "docs/intro.html"},
		{"/llms.txt", "llms.txt"},
		{"/app.js", "app.js"},
	} {
		rec := send(h, http.MethodGet, tc.path)
		data, _ := os.ReadFile(filepath.Join(out, tc.file))
		if rec.Code != http.StatusOK || rec.Body.String() != string(data) {
			t.Errorf("GET %s: %d, want %s", tc.path, rec.Code, tc.file)
		}
	}

	if rec := send(h, http.MethodGet, "/docs/intro/?x=1"); rec.Code != http.StatusPermanentRedirect || rec.Header().Get("Location") != "/docs/intro?x=1" {
		t.Errorf("/docs/intro/: %d -> %q, want 308 to the clean URL", rec.Code, rec.Header().Get("Location"))
	}
	if rec := send(h, http.MethodGet, "/old"); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/about" {
		t.Errorf("/old: %d -> %q", rec.Code, rec.Header().Get("Location"))
	}
	if rec := send(h, http.MethodGet, "/blog/hello"); rec.Code != http.StatusMovedPermanently || rec.Header().Get("Location") != "/news/hello" {
		t.Errorf("/blog/hello: %d -> %q", rec.Code, rec.Header().Get("Location"))
	}

	notFound, _ := os.ReadFile(filepath.Join(out, "404.html"))
	for _, p := range []string{"/nope", "/docs/missing", "/static-manifest.json"} {
		rec := send(h, http.MethodGet, p)
		if rec.Code != http.StatusNotFound || rec.Body.String() != string(notFound) {
			t.Errorf("GET %s: %d, want 404.html with 404", p, rec.Code)
		}
	}
	if rec := send(h, http.MethodPost, "/about"); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("POST: %d", rec.Code)
	}
}

func TestFromFSWithoutManifestUsesPrecompressedSiblings(t *testing.T) {
	page := "<!doctype html><title>Guide</title>" + strings.Repeat("<p>guide</p>", 50)
	h := static.FromFS(fstest.MapFS{
		"index.html":       {Data: []byte("<p>home</p>")},
		"guide.html":       {Data: []byte(page)},
		"guide.html.br":    {Data: []byte("precompressed-br")},
		"docs/index.html":  {Data: []byte("<p>docs</p>")},
		"404.html":         {Data: []byte("<p>gone</p>")},
		"assets/site.css":  {Data: []byte("body{}")},
		"assets/logo.webp": {Data: []byte("RIFF....WEBP")},
	})
	for path, want := range map[string]string{"/": "<p>home</p>", "/guide": page, "/docs/": "<p>docs</p>", "/docs": "<p>docs</p>", "/assets/site.css": "body{}"} {
		if rec := send(h, http.MethodGet, path); rec.Code != http.StatusOK || rec.Body.String() != want {
			t.Errorf("GET %s: %d %q", path, rec.Code, rec.Body.String())
		}
	}
	rec := send(h, http.MethodGet, "/guide", "Accept-Encoding", "gzip, br")
	if rec.Header().Get("Content-Encoding") != "br" || rec.Body.String() != "precompressed-br" {
		t.Errorf("the .br sibling was not served: %q %q", rec.Header().Get("Content-Encoding"), rec.Body.String())
	}
	if rec := send(h, http.MethodGet, "/guide", "Accept-Encoding", "gzip"); rec.Header().Get("Content-Encoding") != "" {
		t.Errorf("gzip was invented although only a .br sibling exists: %q", rec.Header().Get("Content-Encoding"))
	}
	if rec := send(h, http.MethodGet, "/missing"); rec.Code != http.StatusNotFound || rec.Body.String() != "<p>gone</p>" {
		t.Errorf("GET /missing: %d %q", rec.Code, rec.Body.String())
	}
}
