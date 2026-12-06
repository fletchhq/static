package seo_test

import (
	"bytes"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/seo"
	"github.com/fletchhq/static/statictest"
)

type app struct{ r *router.Router }

func (a app) Handler() http.Handler  { return a.r }
func (a app) Router() *router.Router { return a.r }

// pageHead is one page's head; the zero value of a field leaves the tag out.
type pageHead struct {
	title, description, canonical, ogTitle, ogDescription, ogImage, twitterCard, robots, jsonLD string
}

const site = "https://example.com"

func good(path, name string) pageHead {
	return pageHead{
		title: name + " | Example", description: "All about " + name + ".", canonical: site + path,
		ogTitle: name, ogDescription: "All about " + name + ".", ogImage: site + "/og" + strings.TrimSuffix(path, "/") + ".png",
		twitterCard: "summary_large_image", jsonLD: `{"@context":"https://schema.org","@type":"WebPage","name":"` + name + `"}`,
	}
}

func (h pageHead) html() string {
	var b strings.Builder
	b.WriteString(`<!doctype html><html lang="en"><head><meta charset="utf-8">`)
	if h.title != "" {
		fmt.Fprintf(&b, "<title>%s</title>", h.title)
	}
	tag := func(attr, key, val string) {
		if val != "" {
			fmt.Fprintf(&b, `<meta %s="%s" content="%s">`, attr, key, val)
		}
	}
	tag("name", "description", h.description)
	tag("property", "og:title", h.ogTitle)
	tag("property", "og:description", h.ogDescription)
	tag("property", "og:image", h.ogImage)
	tag("name", "twitter:card", h.twitterCard)
	tag("name", "robots", h.robots)
	if h.canonical != "" {
		fmt.Fprintf(&b, `<link rel="canonical" href="%s">`, h.canonical)
	}
	if h.jsonLD != "" {
		fmt.Fprintf(&b, `<script type="application/ld+json">%s</script>`, h.jsonLD)
	}
	b.WriteString(`</head><body><a href="/">Home</a> <a href="/docs">Docs</a> <a href="/about">About</a></body></html>`)
	return b.String()
}

func pngBytes(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	for y := range h {
		for x := range w {
			img.Set(x, y, color.RGBA{uint8(x), uint8(y), 0x80, 0xff})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

// export builds a three-page site, lets edit change the heads and the public
// files, and exports it with the SEO preset.
func export(t *testing.T, o static.ExportOptions, edit func(heads map[string]*pageHead, public map[string][]byte), opts ...seo.Option) *statictest.Result {
	t.Helper()
	heads := map[string]*pageHead{}
	for path, name := range map[string]string{"/": "Home", "/docs": "Docs", "/about": "About"} {
		h := good(path, name)
		heads[path] = &h
	}
	img := pngBytes(t, 1200, 630)
	public := map[string][]byte{"og.png": img, "og/docs.png": img, "og/about.png": img}
	if edit != nil {
		edit(heads, public)
	}
	dir := t.TempDir()
	for name, data := range public {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	r := router.New()
	for path, h := range heads {
		r.Handle(http.MethodGet, path, http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			fmt.Fprint(w, h.html())
		}))
	}
	return statictest.ExportWith(t, app{r}, o, static.URL(site), static.Public(dir), static.Assets(dir+"/dist"),
		static.Checks(seo.Preset(opts...)))
}

// seoDiags lists the SEO diagnostics as "code path".
func seoDiags(res *statictest.Result) []string {
	var out []string
	for _, d := range res.Diagnostics("") {
		if strings.HasPrefix(d.Code, "SEO") {
			out = append(out, d.Code+" "+d.Path)
		}
	}
	slices.Sort(out)
	return out
}

func TestCleanSitePasses(t *testing.T) {
	res := export(t, static.ExportOptions{}, nil).OK()
	if d := res.Diagnostics(""); len(d) != 0 {
		t.Errorf("diagnostics on a clean site: %+v", d)
	}
}

func TestBrokenFixtures(t *testing.T) {
	tests := []struct {
		name string
		edit func(heads map[string]*pageHead, public map[string][]byte)
		opts []seo.Option
		want []string
	}{
		{"missing title", func(h map[string]*pageHead, _ map[string][]byte) { h["/docs"].title = "" }, nil,
			[]string{"SEO001 /docs"}},
		{"missing tags", func(h map[string]*pageHead, _ map[string][]byte) {
			h["/about"].description, h["/about"].canonical, h["/about"].twitterCard = "", "", ""
		}, nil, []string{"SEO001 /about", "SEO001 /about", "SEO001 /about"}},
		{"missing og tags", func(h map[string]*pageHead, _ map[string][]byte) {
			h["/"].ogTitle, h["/"].ogDescription, h["/"].ogImage = "", "", ""
		}, nil, []string{"SEO001 /", "SEO001 /", "SEO001 /"}},
		{"duplicate title", func(h map[string]*pageHead, _ map[string][]byte) { h["/about"].title = h["/docs"].title }, nil,
			[]string{"SEO002 /about", "SEO002 /docs"}},
		{"duplicate description", func(h map[string]*pageHead, _ map[string][]byte) { h["/"].description = h["/about"].description }, nil,
			[]string{"SEO003 /", "SEO003 /about"}},
		{"canonical elsewhere", func(h map[string]*pageHead, _ map[string][]byte) { h["/docs"].canonical = site + "/about" }, nil,
			[]string{"SEO004 /docs", "SEO006 /docs"}},
		{"canonical other host", func(h map[string]*pageHead, _ map[string][]byte) {
			h["/docs"].canonical = "https://www.example.com/docs"
		}, nil,
			[]string{"SEO004 /docs", "SEO006 /docs"}},
		{"og image missing", func(_ map[string]*pageHead, p map[string][]byte) { delete(p, "og/docs.png") }, nil,
			[]string{"SEO005 /docs"}},
		{"og image wrong size", func(_ map[string]*pageHead, p map[string][]byte) { p["og/about.png"] = pngBytes(t, 600, 315) }, nil,
			[]string{"SEO005 /about"}},
		{"og image wrong width", func(_ map[string]*pageHead, p map[string][]byte) { p["og/about.png"] = pngBytes(t, 1000, 630) }, nil,
			[]string{"SEO005 /about"}},
		{"og image not an image", func(_ map[string]*pageHead, p map[string][]byte) { p["og/about.png"] = []byte("not a png") }, nil,
			[]string{"SEO005 /about"}},
		{"og image too large", nil, []seo.Option{seo.MaxImageBytes(100)},
			[]string{"SEO005 /", "SEO005 /about", "SEO005 /docs"}},
		{"not in sitemap", func(_ map[string]*pageHead, p map[string][]byte) {
			p["sitemap.xml"] = []byte(`<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
				`<url><loc>` + site + `/</loc></url><url><loc>` + site + `/docs</loc></url></urlset>`)
		}, nil, []string{"SEO006 /about"}},
		{"bad JSON-LD", func(h map[string]*pageHead, _ map[string][]byte) { h["/docs"].jsonLD = `{"@type": "TechArticle",}` }, nil,
			[]string{"SEO007 /docs"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			res := export(t, static.ExportOptions{}, tt.edit, tt.opts...)
			if got := seoDiags(res); !slices.Equal(got, tt.want) {
				t.Errorf("SEO diagnostics = %v, want %v", got, tt.want)
			}
			if res.Err == nil {
				t.Error("the export did not fail on an SEO error")
			}
		})
	}
}

func TestSitemapIndexIsFollowed(t *testing.T) {
	res := export(t, static.ExportOptions{}, func(_ map[string]*pageHead, p map[string][]byte) {
		p["sitemap.xml"] = []byte(`<?xml version="1.0"?><sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
			`<sitemap><loc>` + site + `/sitemap-1.xml</loc></sitemap></sitemapindex>`)
		p["sitemap-1.xml"] = []byte(`<?xml version="1.0"?><urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` +
			`<url><loc>` + site + `/</loc></url><url><loc>` + site + `/docs</loc></url><url><loc>` + site + `/about</loc></url></urlset>`)
	})
	if got := seoDiags(res); len(got) != 0 {
		t.Errorf("SEO diagnostics = %v", got)
	}
}

func TestNoindexPagesAreSkipped(t *testing.T) {
	res := export(t, static.ExportOptions{}, func(h map[string]*pageHead, _ map[string][]byte) {
		*h["/about"] = pageHead{title: h["/docs"].title, robots: "noindex, nofollow"}
	})
	if got := seoDiags(res); len(got) != 0 {
		t.Errorf("a noindex page was checked: %v", got)
	}
	preview := export(t, static.ExportOptions{NoIndex: true}, func(h map[string]*pageHead, _ map[string][]byte) {
		h["/docs"].description = ""
	})
	if got := seoDiags(preview); len(got) != 0 {
		t.Errorf("a --noindex export was checked: %v", got)
	}
}

func TestNoSitemapWithoutURL(t *testing.T) {
	r := router.New()
	h := good("/", "Home")
	r.Handle(http.MethodGet, "/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, strings.ReplaceAll(h.html(), `<a href="/docs">Docs</a> <a href="/about">About</a>`, ""))
	}))
	t.Setenv("APP_URL", "")
	res := statictest.Export(t, app{r}, static.Checks(seo.Preset(seo.ImageSize(1, 1))))
	if got := seoDiags(res); !slices.Contains(got, "SEO006 /sitemap.xml") {
		t.Errorf("SEO diagnostics = %v, want a missing sitemap", got)
	}
}
