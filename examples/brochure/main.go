// Command brochure is a five-page marketing site exported to static files
// with github.com/fletchhq/static: no Node, no npm, CGO_ENABLED=0.
//
//	go run . export          # writes dist/ for Cloudflare
//	go run . preview         # serves dist/ with Cloudflare's rules
//	go run . serve           # the same site, rendered live
package main

import (
	"context"
	"embed"
	"html/template"
	"io"
	"net/http"

	"github.com/fletchhq/fletch"
	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/fletch/router/secure"
	"github.com/fletchhq/static"
)

//go:embed templates
var templates embed.FS

type page struct {
	Name, Path, Title, Description string
}

var pages = []page{
	{"home", "/", "Brochure Co.", "Websites for small businesses that load fast and stay up."},
	{"services", "/services", "Services", "Design, build and care plans."},
	{"work", "/work", "Our work", "Recent projects for local businesses."},
	{"about", "/about", "About", "A two-person studio."},
	{"contact", "/contact", "Contact", "Tell us about your project."},
}

// notFoundPath renders the 404 page; it is not a page of its own.
const notFoundPath = "/not-found"

type pageData struct {
	Page   page
	Pages  []page
	Nonce  string
	Alpine template.HTML
}

type pageIn struct{ router.Public }

func (*pageIn) Bind(*router.Ctx) error { return nil }

type view struct {
	t    *template.Template
	data pageData
}

func (v view) Render(_ context.Context, w io.Writer) error {
	return v.t.ExecuteTemplate(w, "layout", v.data)
}

func csp() secure.Config {
	cfg := secure.Default()
	cfg.CSP["form-action"] = []string{"'self'", "https://formspree.io"}
	return cfg
}

func newApp() *fletch.App {
	app := fletch.New(fletch.WithAlpine())
	app.Use(secure.New(csp()))

	base := template.Must(template.ParseFS(templates, "templates/layout.html"))
	render := func(r *http.Request, p page) (view, error) {
		nonce := secure.Nonce(r.Context())
		tags, err := app.Alpine().Tags("", nonce)
		if err != nil {
			return view{}, err
		}
		t := template.Must(template.Must(base.Clone()).ParseFS(templates, "templates/"+p.Name+".html"))
		return view{t, pageData{Page: p, Pages: pages, Nonce: nonce, Alpine: template.HTML(tags)}}, nil
	}
	for _, p := range pages {
		router.GetHTML(app.Router(), p.Name, p.Path, func(c *router.Ctx, _ *pageIn) (router.Renderer, error) {
			return render(c.Request(), p)
		})
	}
	app.Router().Handle(http.MethodGet, notFoundPath, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		v, err := render(r, page{Name: "notfound", Title: "Page not found"})
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.WriteHeader(http.StatusNotFound)
		if err := v.Render(r.Context(), w); err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
		}
	}))

	return app
}

func siteOptions() []static.Option {
	return []static.Option{
		static.URL("https://brochure.example"),
		static.Public("public"),
		static.NotFound(notFoundPath),
		static.Exclude(notFoundPath),
		static.Redirect("/home", "/", http.StatusMovedPermanently),
	}
}

func main() {
	app := newApp()
	app.Command(static.New(app, siteOptions()...).Commands()...)
	app.Main(context.Background())
}
