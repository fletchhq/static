package static

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"strconv"
	"strings"
	"time"
)

// sitemapLimit is the most URLs one sitemap file may list.
var sitemapLimit = 50000

type sitemapURL struct {
	loc, lastmod, priority string
}

// addGenerated adds /sitemap.xml and /robots.txt when neither the app nor
// public/ provides them.
func (e *exporter) addGenerated(b *Built) {
	sitemap := e.pages["/sitemap.xml"] != nil || e.hasExtra("sitemap.xml")
	if !sitemap && e.hasURL {
		b.Files = append(b.Files, e.sitemapFiles()...)
		sitemap = true
	}

	robots := "User-agent: *\nAllow: /\n"
	if e.opts.NoIndex {
		robots = "User-agent: *\nDisallow: /\n"
	}
	switch {
	case e.pages["/robots.txt"] != nil:
		if e.opts.NoIndex {
			e.notes = append(e.notes, "the app serves /robots.txt, so --noindex left it unchanged")
		}
		return
	case e.hasExtra("robots.txt") && !e.opts.NoIndex:
		return
	case e.hasExtra("robots.txt"):
		b.Files = deleteFile(b.Files, "robots.txt")
		e.notes = append(e.notes, "--noindex replaced public/robots.txt with Disallow: /")
	}
	if sitemap && e.hasURL && !e.opts.NoIndex {
		robots += "\nSitemap: " + e.site.String() + e.base + "/sitemap.xml\n"
	}
	b.Files = append(b.Files, File{Path: "robots.txt", URL: "/robots.txt", ContentType: "text/plain; charset=utf-8", Kind: "generated", Data: []byte(robots)})
}

func deleteFile(files []File, p string) []File {
	out := files[:0]
	for _, f := range files {
		if f.Path != p {
			out = append(out, f)
		}
	}
	return out
}

func (e *exporter) sitemapURLs() []sitemapURL {
	var out []sitemapURL
	seen := map[string]bool{}
	for _, k := range sortedKeys(e.pages) {
		pg := e.pages[k]
		if !pg.html || pg.res.status != 200 || pg.facts.noindex || pg.res.meta.noIndex ||
			strings.Contains(strings.ToLower(pg.res.header.Get("X-Robots-Tag")), "noindex") {
			continue
		}
		loc := e.site.String() + e.base + e.canonicalURL(pg.url)
		if c := pg.facts.canonical; c != "" {
			p, _, ok := e.sameOrigin(e.pageURL(pg.url, true), c)
			if !ok {
				continue
			}
			u := *e.site
			u.Path = p
			loc = u.String()
		}
		if seen[loc] {
			continue
		}
		seen[loc] = true
		su := sitemapURL{loc: loc}
		switch {
		case !pg.res.meta.lastMod.IsZero():
			su.lastmod = pg.res.meta.lastMod.UTC().Format(time.DateOnly)
		case pg.facts.modified != "":
			su.lastmod = pg.facts.modified
			if t, err := time.Parse(time.RFC3339, pg.facts.modified); err == nil {
				su.lastmod = t.UTC().Format(time.DateOnly)
			}
		}
		if pg.res.meta.hasPriority {
			su.priority = strconv.FormatFloat(pg.res.meta.priority, 'f', 1, 64)
		}
		out = append(out, su)
	}
	return out
}

var xmlEscaper = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func xmlEscape(s string) string { return xmlEscaper.Replace(s) }

func urlset(urls []sitemapURL) []byte {
	var b bytes.Buffer
	b.WriteString(xml.Header)
	b.WriteString(`<urlset xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	for _, u := range urls {
		b.WriteString("  <url><loc>" + xmlEscape(u.loc) + "</loc>")
		if u.lastmod != "" {
			b.WriteString("<lastmod>" + xmlEscape(u.lastmod) + "</lastmod>")
		}
		if u.priority != "" {
			b.WriteString("<priority>" + u.priority + "</priority>")
		}
		b.WriteString("</url>\n")
	}
	b.WriteString("</urlset>\n")
	return b.Bytes()
}

// sitemapFiles builds /sitemap.xml, or a sitemap index plus numbered parts
// above sitemapLimit URLs.
func (e *exporter) sitemapFiles() []File {
	urls := e.sitemapURLs()
	mk := func(name string, data []byte) File {
		return File{Path: name, URL: "/" + name, ContentType: "application/xml", Kind: "generated", Data: data}
	}
	if len(urls) <= sitemapLimit {
		return []File{mk("sitemap.xml", urlset(urls))}
	}
	var files []File
	var idx bytes.Buffer
	idx.WriteString(xml.Header)
	idx.WriteString(`<sitemapindex xmlns="http://www.sitemaps.org/schemas/sitemap/0.9">` + "\n")
	for i := 0; i*sitemapLimit < len(urls); i++ {
		part := urls[i*sitemapLimit : min((i+1)*sitemapLimit, len(urls))]
		name := fmt.Sprintf("sitemap-%d.xml", i+1)
		files = append(files, mk(name, urlset(part)))
		idx.WriteString("  <sitemap><loc>" + xmlEscape(e.site.String()+e.base+"/"+name) + "</loc></sitemap>\n")
	}
	idx.WriteString("</sitemapindex>\n")
	return append(files, mk("sitemap.xml", idx.Bytes()))
}
