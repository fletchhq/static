package static

import (
	"bytes"
	"context"
	"fmt"
	"os/exec"
	"strings"

	"github.com/fletchhq/static/search"
)

const (
	searchIndexFile  = "_search/index.json"
	searchClientFile = "_search/client.js"
)

// indexable reports whether a page belongs in the sitemap and the search
// index: a 200 HTML page that no meta tag, Describe call or X-Robots-Tag
// marks noindex.
func indexable(pg *page) bool {
	return pg.html && pg.res.status == 200 && !pg.facts.noindex && !pg.res.meta.noIndex &&
		!strings.Contains(strings.ToLower(pg.res.header.Get("X-Robots-Tag")), "noindex")
}

func (e *exporter) addSearch(b *Built) {
	if !e.cfg.searchOn {
		return
	}
	var pages []search.Page
	for _, k := range sortedKeys(e.pages) {
		pg := e.pages[k]
		if !indexable(pg) {
			continue
		}
		u := e.canonicalURL(pg.url)
		pages = append(pages, search.Page{Path: u, URL: e.base + u, HTML: pg.body})
	}
	ix := search.Build(pages, e.cfg.search...)
	if ix.Len() == 0 {
		e.notes = append(e.notes, "static.Search: no page was indexed, so the search index is empty")
	}
	files, err := ix.Files()
	if err != nil {
		e.notes = append(e.notes, "static.Search: "+err.Error())
		return
	}
	for _, f := range files {
		b.Files = append(b.Files, File{Path: f.Path, URL: "/" + f.Path, ContentType: f.ContentType, Kind: "generated", Data: f.Data})
	}
}

// siteRoot is the directory, relative to the output root, that a target
// serves as the site.
func siteRoot(t Target) string {
	if vt, ok := t.(vercelTarget); ok && !vt.json {
		return vercelStaticDir
	}
	return "."
}

func (e *exporter) runPagefind(ctx context.Context, dir string) error {
	if e.pagefind == "" {
		return nil
	}
	cmd := exec.CommandContext(ctx, e.pagefind, "--site", dir)
	var out bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &out
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("static: pagefind --site %s: %w\n%s", dir, err, strings.TrimSpace(out.String()))
	}
	return nil
}
