// Command split is a static brochure on example.com whose Live counter,
// contact form and /app/* run on a Fletch backend on app.example.com,
// deployed with Ship. One binary is both:
//
//	go run . serve                    # the backend (app.example.com)
//	go run . export                   # the static site, proven against the backend in process
//	go run . preview --backend auto   # both on this machine, verified end to end
//	go run . verify-backend           # check the deployed backend serves dist/
//	go run . topology                 # what the site expects of the backend
package main

import (
	"context"
	"embed"
	"html/template"
	"io"
	"net/http"
	"os"
	"strings"

	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/auth"
	"github.com/fletchhq/fletch/live"
	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/fletch/router/secure"
	"github.com/fletchhq/static"
)

const (
	siteURL    = "https://example.com"
	backendURL = "https://app.example.com"
)

//go:embed templates
var templates embed.FS

var layout = template.Must(template.ParseFS(templates, "templates/layout.html"))

type page struct{ name, path, title string }

var pages = []page{
	{"home", "/", "Home"},
	{"about", "/about", "About"},
	{"contact", "/contact", "Contact"},
}

type pageData struct {
	Title string
	Body  template.HTML
	CSRF  string
}

func render(w io.Writer, title string, body template.HTML) error {
	return layout.ExecuteTemplate(w, "layout", pageData{Title: title, Body: body})
}

func pageBody(name string, data pageData) (template.HTML, error) {
	t, err := template.ParseFS(templates, "templates/"+name+".html")
	if err != nil {
		return "", err
	}
	var b strings.Builder
	if err := t.Execute(&b, data); err != nil {
		return "", err
	}
	return template.HTML(b.String()), nil
}

type view struct {
	title string
	body  template.HTML
}

func (v view) Render(_ context.Context, w io.Writer) error { return render(w, v.title, v.body) }

type pageIn struct{ router.Public }

func (*pageIn) Bind(*router.Ctx) error { return nil }

// frontend is what the backend allows: the static site's origin, its
// cookies, and its contact form's cross-origin POST.
func frontend() *fletch.StaticFrontend {
	return &fletch.StaticFrontend{Origins: []string{siteURL}, Credentials: true, Forms: []string{"/contact"}}
}

func newCounter() live.Component { return &Counter{} }

// newApp is the backend. sf nil leaves out WithStaticFrontend, which the
// export then refuses with S018.
func newApp(sf *fletch.StaticFrontend, counter func() live.Component) *fletch.App {
	csrf, err := fletch.CSRF([]byte(cmpOr(os.Getenv("CSRF_SECRET"), "dev-only-csrf-secret-0123456789abcdef")))
	if err != nil {
		panic(err)
	}
	opts := []fletch.Option{fletch.WithRoutes(func(r *router.Router) { routes(r, csrf, counter) })}
	if sf != nil {
		opts = append(opts, fletch.WithStaticFrontend(*sf))
	}
	app := fletch.New(opts...)
	app.Use(secure.New(csp()))
	return app
}

func csp() secure.Config {
	cfg := secure.Default()
	cfg.CSP["form-action"] = []string{"'self'"}
	return cfg
}

// exportSafe skips CSRF on export renders: they are anonymous and shared,
// so they must not set the token cookie. Probes keep it, so the export
// proves the backend accepts the site's form posts.
func exportSafe(mw func(http.Handler) http.Handler) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		protected := mw(next)
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if info, ok := router.ExportFrom(r.Context()); ok && !info.Probe && r.Method == http.MethodGet {
				next.ServeHTTP(w, r)
				return
			}
			protected.ServeHTTP(w, r)
		})
	}
}

func routes(r *router.Router, csrf func(http.Handler) http.Handler, counter func() live.Component) {
	r.Use(exportSafe(csrf))
	for _, p := range pages {
		router.GetHTML(r, p.name, p.path, func(c *router.Ctx, _ *pageIn) (router.Renderer, error) {
			body, err := pageBody(p.name, pageData{CSRF: auth.CSRFToken(c.Request().Context())})
			return view{p.title, body}, err
		})
	}
	fletch.MountLive(r, "counter", "/counter", counter,
		live.WithLayout(func(w io.Writer, _ *http.Request, root []byte) error {
			return render(w, "Counter", template.HTML(`<h1>Counter</h1>`+string(root)))
		}),
		live.WithNonce(func(r *http.Request) string { return secure.Nonce(r.Context()) }),
	)
	r.Handle(http.MethodPost, "/contact", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, siteURL+"/contact#sent", http.StatusSeeOther)
	}))
	app := r.Group("/app", requireSession)
	app.Handle(http.MethodGet, "/dashboard", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_ = render(w, "Dashboard", "<h1>Dashboard</h1>")
	}))
	r.Handle(http.MethodGet, "/not-found", http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := pageBody("notfound", pageData{})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		_ = render(w, "Page not found", body)
	}))
}

func requireSession(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if _, err := r.Cookie("session"); err != nil {
			http.Error(w, "sign in first", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func cmpOr(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// siteOptions describe the static site: the brochure is exported, the
// counter becomes a shell that joins the backend, /app/* stays on it.
func siteOptions() []static.Option {
	return []static.Option{
		static.URL(siteURL),
		static.Public("public"),
		static.NotFound("/not-found"),
		static.Exclude("/not-found"),
		static.Backend(backendURL, static.Dynamic("/app/*"), static.Credentials()),
	}
}

func main() {
	app := newApp(frontend(), newCounter)
	app.Command(static.New(app, siteOptions()...).Commands()...)
	app.Main(context.Background())
}
