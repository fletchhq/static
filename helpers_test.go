package static_test

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"testing"

	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/fletch/router/secure"
)

// testApp is the smallest static.App: a router, optionally behind middleware.
type testApp struct {
	r *router.Router
	h http.Handler
}

func (a *testApp) Handler() http.Handler {
	if a.h != nil {
		return a.h
	}
	return a.r
}

func (a *testApp) Router() *router.Router { return a.r }

// newApp returns an app whose handler runs secure.New with a nonce CSP.
func newApp() *testApp {
	r := router.New()
	cfg := secure.Default()
	cfg.CSP = map[string][]string{
		"default-src":     {"'self'"},
		"script-src":      {"'self'", secure.NonceSource},
		"style-src":       {"'self'", secure.NonceSource},
		"frame-ancestors": {"'none'"},
	}
	return &testApp{r: r, h: secure.New(cfg)(r)}
}

// html registers a GET page whose body is built from the request, so it can
// use the CSP nonce.
func (a *testApp) html(name, path string, body func(r *http.Request) string) {
	var opts []router.RouteOption
	if name != "" {
		opts = append(opts, router.WithName(name))
	}
	a.r.Handle(http.MethodGet, path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, body(r))
	}), opts...)
}

func (a *testApp) text(path, ctype, body string) {
	a.r.Handle(http.MethodGet, path, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", ctype)
		fmt.Fprint(w, body)
	}))
}

func doc(r *http.Request, head, body string) string {
	n := secure.Nonce(r.Context())
	return fmt.Sprintf(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>t</title>`+
		`<script nonce="%s">document.documentElement.dataset.theme="dark"</script>%s</head><body>%s</body></html>`, n, head, body)
}

func plainDoc(body string) func(*http.Request) string {
	return func(r *http.Request) string { return doc(r, "", body) }
}

type pubIn struct{ router.Public }

func (*pubIn) Bind(*router.Ctx) error { return nil }

type privIn struct{}

func (*privIn) Bind(*router.Ctx) error          { return nil }
func (*privIn) Authorize(context.Context) error { return errors.New("sign in") }

type htmlPage string

func (p htmlPage) Render(_ context.Context, w io.Writer) error {
	_, err := fmt.Fprint(w, string(p))
	return err
}

func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}
