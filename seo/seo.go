// Package seo checks the search-engine and social metadata of an export.
//
//	static.New(app, static.Checks(seo.Preset()))
//
// Preset checks every exported 200 HTML page that is not marked noindex:
// the required head tags, unique titles and descriptions, a canonical URL
// equal to the page's own URL, an og:image that is in the export at the
// expected size, sitemap coverage, and JSON-LD that parses. Each problem is
// an error diagnostic, so it fails the export unless --allow names its code.
package seo

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"encoding/xml"
	"fmt"
	"image"
	_ "image/gif"  // og:image formats DecodeConfig reads
	_ "image/jpeg" // og:image formats DecodeConfig reads
	_ "image/png"  // og:image formats DecodeConfig reads
	"mime"
	"net/url"
	"slices"
	"strings"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/static"
	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

// Diagnostic codes.
const (
	CodeMissingTag           = "SEO001" // a required head tag is missing or empty
	CodeDuplicateTitle       = "SEO002" // two pages share a <title>
	CodeDuplicateDescription = "SEO003" // two pages share a meta description
	CodeCanonical            = "SEO004" // the canonical URL is not the page's URL
	CodeOGImage              = "SEO005" // og:image is missing from the export, the wrong size, or too large
	CodeSitemap              = "SEO006" // the page is not in the sitemap
	CodeJSONLD               = "SEO007" // a JSON-LD block does not parse
)

// Option configures Preset.
type Option func(*config)

type config struct {
	width, height, maxBytes int
}

// ImageSize sets the pixel size a same-origin og:image must have. Default
// 1200x630.
func ImageSize(width, height int) Option {
	return func(c *config) { c.width, c.height = width, height }
}

// MaxImageBytes sets the largest og:image file size allowed. Default 300,000
// bytes.
func MaxImageBytes(n int) Option { return func(c *config) { c.maxBytes = n } }

// Preset returns the SEO check, for static.Checks.
func Preset(opts ...Option) static.Check {
	cfg := config{width: 1200, height: 630, maxBytes: 300_000}
	for _, o := range opts {
		o(&cfg)
	}
	return func(_ context.Context, b *static.Built) []static.Diagnostic {
		return cfg.check(b)
	}
}

// head is what the checks read from one page.
type head struct {
	title, description, canonical   string
	ogTitle, ogDescription, ogImage string
	twitterCard                     string
	noindex                         bool
	jsonLD                          []string
}

type checker struct {
	cfg    config
	b      *static.Built
	site   *url.URL
	diags  []static.Diagnostic
	images map[string]string // og:image file path -> problem, "" when fine
}

func (cfg config) check(b *static.Built) []static.Diagnostic {
	site, err := url.Parse(b.URL)
	if err != nil {
		return nil
	}
	c := &checker{cfg: cfg, b: b, site: site, images: map[string]string{}}
	type entry struct {
		f   *static.File
		h   head
		abs string
	}
	var pages []entry
	for i := range b.Files {
		f := &b.Files[i]
		if f.Kind != "page" || mediaType(f.ContentType) != "text/html" || c.noindexHeader(f.URL) {
			continue
		}
		h := parseHead(f.Data)
		if h.noindex {
			continue
		}
		pages = append(pages, entry{f, h, b.URL + b.Base + f.URL})
	}
	if len(pages) == 0 {
		return nil
	}

	sitemap, hasSitemap := c.sitemapLocs()
	if !hasSitemap {
		c.add(CodeSitemap, nil, "/sitemap.xml", "the export has no sitemap.xml",
			"Set the site URL (--url, static.URL or APP_URL) so the exporter writes one")
	}
	titles, descs := map[string][]string{}, map[string][]string{}
	for _, p := range pages {
		f, h := p.f, p.h
		for _, req := range []struct{ val, tag string }{
			{h.title, "<title>"},
			{h.description, `<meta name="description">`},
			{h.canonical, `<link rel="canonical">`},
			{h.ogTitle, `<meta property="og:title">`},
			{h.ogDescription, `<meta property="og:description">`},
			{h.ogImage, `<meta property="og:image">`},
			{h.twitterCard, `<meta name="twitter:card">`},
		} {
			if strings.TrimSpace(req.val) == "" {
				c.add(CodeMissingTag, f, f.URL, f.URL+" has no "+req.tag+" or it is empty", "Add it to the page's head")
			}
		}
		if h.title != "" {
			titles[h.title] = append(titles[h.title], f.URL)
		}
		if h.description != "" {
			descs[h.description] = append(descs[h.description], f.URL)
		}
		if h.canonical != "" && normalize(h.canonical) != normalize(p.abs) {
			c.add(CodeCanonical, f, f.URL, fmt.Sprintf("canonical URL %s is not the page's URL %s", h.canonical, p.abs),
				"Build the canonical from the request URL, such as with router.AbsURL")
		}
		if h.ogImage != "" {
			c.checkImage(f, p.abs, h.ogImage)
		}
		if hasSitemap && !sitemap[normalize(p.abs)] {
			c.add(CodeSitemap, f, f.URL, p.abs+" is not in the sitemap", "List the page in the sitemap, or mark it noindex")
		}
		for i, block := range h.jsonLD {
			if !json.Valid([]byte(block)) {
				c.add(CodeJSONLD, f, f.URL, fmt.Sprintf("JSON-LD block %d is not valid JSON", i+1),
					"Encode it with encoding/json instead of building it as text")
			}
		}
	}
	for _, p := range pages {
		if others := without(titles[p.h.title], p.f.URL); len(others) > 0 {
			c.add(CodeDuplicateTitle, p.f, p.f.URL, fmt.Sprintf("title %q is also used by %s", p.h.title, strings.Join(others, ", ")),
				"Give every page its own title")
		}
		if others := without(descs[p.h.description], p.f.URL); len(others) > 0 {
			c.add(CodeDuplicateDescription, p.f, p.f.URL, fmt.Sprintf("description %q is also used by %s", p.h.description, strings.Join(others, ", ")),
				"Give every page its own description")
		}
	}
	return c.diags
}

func (c *checker) add(code string, f *static.File, path, msg, hint string) {
	d := static.Diagnostic{
		Diagnostic: ax.Diagnostic{Code: code, Severity: ax.SeverityError, Message: msg, Hint: hint, Doc: "static/seo/" + code},
		Path:       path,
	}
	if f != nil {
		d.Route = f.Route
	}
	c.diags = append(c.diags, d)
}

func (c *checker) checkImage(f *static.File, pageURL, raw string) {
	base, _ := url.Parse(pageURL)
	u, err := base.Parse(raw)
	if err != nil {
		c.add(CodeOGImage, f, f.URL, "og:image "+raw+" is not a valid URL", "")
		return
	}
	if !strings.EqualFold(u.Host, c.site.Host) {
		return
	}
	p := u.Path
	if c.b.Base != "" {
		p = strings.TrimPrefix(p, c.b.Base)
	}
	problem, seen := c.images[p]
	if !seen {
		problem = c.imageProblem(p)
		c.images[p] = problem
	}
	if problem != "" {
		c.add(CodeOGImage, f, f.URL, "og:image "+u.String()+": "+problem,
			fmt.Sprintf("Serve a %dx%d image under %d bytes from the site, such as with package og", c.cfg.width, c.cfg.height, c.cfg.maxBytes))
	}
}

func (c *checker) imageProblem(p string) string {
	var data []byte
	found := false
	for _, f := range c.b.Files {
		if f.URL == p || f.Path == strings.TrimPrefix(p, "/") {
			data, found = f.Data, true
			break
		}
	}
	switch {
	case !found:
		return "the file is not in the export"
	case len(data) > c.cfg.maxBytes:
		return fmt.Sprintf("%d bytes, over the %d byte limit", len(data), c.cfg.maxBytes)
	}
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	switch {
	case err != nil:
		return "cannot read the image: " + err.Error()
	case cfg.Width != c.cfg.width || cfg.Height != c.cfg.height:
		return fmt.Sprintf("%s is %dx%d, want %dx%d", format, cfg.Width, cfg.Height, c.cfg.width, c.cfg.height)
	}
	return ""
}

// noindexHeader reports whether a header rule sends X-Robots-Tag: noindex
// for the URL path, as --noindex exports do.
func (c *checker) noindexHeader(p string) bool {
	for _, r := range c.b.Headers {
		pre, wild := strings.CutSuffix(r.Path, "*")
		if r.Path != p && !(wild && strings.HasPrefix(p, pre)) {
			continue
		}
		for _, h := range r.Headers {
			if strings.EqualFold(h.Name, "X-Robots-Tag") && strings.Contains(strings.ToLower(h.Value), "noindex") {
				return true
			}
		}
	}
	return false
}

type sitemapXML struct {
	URLs []struct {
		Loc string `xml:"loc"`
	} `xml:"url"`
	Sitemaps []struct {
		Loc string `xml:"loc"`
	} `xml:"sitemap"`
}

// sitemapLocs reads sitemap.xml, following a sitemap index into the export's
// own sitemap files.
func (c *checker) sitemapLocs() (map[string]bool, bool) {
	root, ok := c.b.File("sitemap.xml")
	if !ok {
		return nil, false
	}
	locs := map[string]bool{}
	queue := [][]byte{root.Data}
	seen := map[string]bool{"sitemap.xml": true}
	for len(queue) > 0 {
		var sm sitemapXML
		if err := xml.Unmarshal(queue[0], &sm); err != nil {
			c.add(CodeSitemap, nil, "/sitemap.xml", "a sitemap file does not parse: "+err.Error(), "")
		}
		queue = queue[1:]
		for _, u := range sm.URLs {
			locs[normalize(strings.TrimSpace(u.Loc))] = true
		}
		for _, s := range sm.Sitemaps {
			u, err := url.Parse(strings.TrimSpace(s.Loc))
			if err != nil {
				continue
			}
			name := strings.TrimPrefix(strings.TrimPrefix(u.Path, c.b.Base), "/")
			if f, ok := c.b.File(name); ok && !seen[name] {
				seen[name] = true
				queue = append(queue, f.Data)
			}
		}
	}
	return locs, true
}

func parseHead(body []byte) head {
	var h head
	doc, err := html.Parse(bytes.NewReader(body))
	if err != nil {
		return h
	}
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.ElementNode {
			switch n.DataAtom {
			case atom.Title:
				if h.title == "" {
					h.title = strings.Join(strings.Fields(text(n)), " ")
				}
			case atom.Meta:
				key := strings.ToLower(cmp.Or(attr(n, "name"), attr(n, "property")))
				val := attr(n, "content")
				switch key {
				case "description":
					h.description = cmp.Or(h.description, val)
				case "og:title":
					h.ogTitle = cmp.Or(h.ogTitle, val)
				case "og:description":
					h.ogDescription = cmp.Or(h.ogDescription, val)
				case "og:image":
					h.ogImage = cmp.Or(h.ogImage, val)
				case "twitter:card":
					h.twitterCard = cmp.Or(h.twitterCard, val)
				case "robots":
					h.noindex = h.noindex || strings.Contains(strings.ToLower(val), "noindex")
				}
			case atom.Link:
				if slices.Contains(strings.Fields(strings.ToLower(attr(n, "rel"))), "canonical") {
					h.canonical = cmp.Or(h.canonical, attr(n, "href"))
				}
			case atom.Script:
				if mediaType(attr(n, "type")) == "application/ld+json" {
					h.jsonLD = append(h.jsonLD, text(n))
				}
			}
		}
		for ch := n.FirstChild; ch != nil; ch = ch.NextSibling {
			walk(ch)
		}
	}
	walk(doc)
	return h
}

// normalize makes URLs that name the same page compare equal: lower-case
// scheme and host, "/" for an empty path, no fragment.
func normalize(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return raw
	}
	u.Scheme, u.Host, u.Fragment = strings.ToLower(u.Scheme), strings.ToLower(u.Host), ""
	if u.Path == "" {
		u.Path = "/"
	}
	return u.String()
}

func without(list []string, s string) []string {
	var out []string
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}

func mediaType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return strings.ToLower(strings.TrimSpace(ct))
	}
	return mt
}

func attr(n *html.Node, name string) string {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == name {
			return a.Val
		}
	}
	return ""
}

func text(n *html.Node) string {
	var b strings.Builder
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if c.Type == html.TextNode {
			b.WriteString(c.Data)
		} else {
			b.WriteString(text(c))
		}
	}
	return b.String()
}
