// Package search builds a static full-text search index from exported HTML
// pages and ships a small client script that queries it in the browser.
//
// It reads the same data-pagefind-body, data-pagefind-ignore,
// data-pagefind-meta, data-pagefind-default-meta and data-pagefind-index-attrs
// attributes as Pagefind, so markup written for Pagefind indexes unchanged.
// Ranking is BM25 over words and word prefixes, with title words weighted 5x
// and heading words 2x, and excerpts highlight matches with <mark>.
//
// The index is one JSON file, /_search/index.json. Above ShardSize it splits
// into per-letter term files and page-text chunks that the client loads on
// demand. The client, /_search/client.js, uses no eval, inline handlers or
// inline styles, so it runs under a strict CSP that allows 'self'.
package search

import (
	_ "embed"
	"path"
	"strings"
)

// Dir is the URL directory the index and the client are served from.
const Dir = "/_search/"

//go:embed client.js
var client []byte

// Client returns the browser client, served as /_search/client.js. Load it
// with <script src="/_search/client.js" defer></script>; it finds the index
// next to its own URL, so a base path needs no setting.
func Client() []byte { return client }

const defaultShardSize = 1 << 20

// Option configures Build.
type Option func(*config)

type config struct {
	include, exclude []string
	shardSize        int
}

// Include indexes only pages whose path matches one of globs, such as "/" or
// "/docs/*". A glob ending in /* matches everything below it; otherwise *
// stays inside one segment. Default: every page.
func Include(globs ...string) Option {
	return func(c *config) { c.include = append(c.include, globs...) }
}

// Exclude leaves out pages whose path matches one of globs, with the same
// syntax as Include. It wins over Include.
func Exclude(globs ...string) Option {
	return func(c *config) { c.exclude = append(c.exclude, globs...) }
}

// ShardSize sets the index size in bytes above which the index is split into
// shards. Default 1 MiB.
func ShardSize(n int) Option { return func(c *config) { c.shardSize = n } }

// Page is one HTML page to index.
type Page struct {
	// Path is the page's URL path, matched against Include and Exclude.
	Path string
	// URL is the link stored in the index. Default Path. Set it when the
	// site is served under a base path.
	URL  string
	HTML []byte
}

// File is one file of the built index, with Path relative to the site root,
// such as "_search/index.json".
type File struct {
	Path        string
	ContentType string
	Data        []byte
}

func (c *config) wants(p string) bool {
	for _, g := range c.exclude {
		if globMatch(g, p) {
			return false
		}
	}
	if len(c.include) == 0 {
		return true
	}
	for _, g := range c.include {
		if globMatch(g, p) {
			return true
		}
	}
	return false
}

// globMatch has the semantics of static.Exclude's globs; search cannot import
// the root package, which imports it.
func globMatch(glob, p string) bool {
	if base, ok := strings.CutSuffix(glob, "/*"); ok {
		if base == "" {
			return true
		}
		for i := 1; i < len(p); i++ {
			if p[i] != '/' || i == len(p)-1 {
				continue
			}
			if m, _ := path.Match(base, p[:i]); m {
				return true
			}
		}
	}
	m, _ := path.Match(glob, p)
	return m
}
