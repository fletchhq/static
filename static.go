// Package static exports a Fletch (or plain router) app as a static site.
//
// Every page of a Fletch app is an http.Handler, so the exporter renders the
// app in process, captures the responses, and writes them out with the host
// files a static host needs: redirects, headers, and a 404 page. Per-request
// CSP nonces become SHA-256 hashes, and static-safety checks (S001 to S016)
// catch pages that cannot work without a server.
//
// The package does not import the root fletch module; it takes any App, which
// *fletch.App satisfies.
package static

import (
	"context"
	"net/http"
	"time"

	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/static/search"
)

// App is what the exporter renders. *fletch.App satisfies it, and so does any
// type that wraps a *router.Router.
type App interface {
	Handler() http.Handler
	Router() *router.Router
}

// Params is one set of path parameters for a route, keyed by parameter name.
// It is an alias so a plain map[string]string, such as the one a content
// collection builds, needs no conversion.
type Params = map[string]string

// PathsFunc lists the parameter sets of a route with path parameters. A plain
// func(context.Context) ([]map[string]string, error) is assignable to it.
type PathsFunc func(ctx context.Context) ([]Params, error)

// SlashPolicy picks the canonical form of page URLs and the file layout.
type SlashPolicy int

const (
	// Never serves /pricing from pricing.html. It is the default and serves
	// the same URL with no redirect on every supported host.
	Never SlashPolicy = iota
	// Always serves /pricing/ from pricing/index.html.
	Always
)

// String returns "never" or "always".
func (p SlashPolicy) String() string {
	if p == Always {
		return "always"
	}
	return "never"
}

// RedirectRule is one redirect rule. From may end in /* to match everything below
// it; a * at the end of To is replaced by the matched rest.
type RedirectRule struct {
	From   string `json:"from"`
	To     string `json:"to"`
	Status int    `json:"status"`
}

// Check is an extra check run over the finished export, such as an SEO
// preset. Its diagnostics are reported like the built-in ones.
type Check func(ctx context.Context, s *Built) []Diagnostic

// Option configures a Site.
type Option func(*config)

type pathsSpec struct {
	route string
	fn    PathsFunc
}

type config struct {
	url       string
	slash     SlashPolicy
	paths     []pathsSpec
	pages     []string
	excludes  []string
	redirects []RedirectRule
	notFound  string
	base      string
	assetsDir string
	publicDir string
	cspStrict bool
	checks    []Check
	searchOn  bool
	search    []search.Option
	backend   *backendConfig
	rewrites  []RedirectRule
}

// URL sets the site's public URL, such as "https://fletch.page". It sets the
// Host and scheme of every rendered request, so absolute URLs, canonical tags
// and the sitemap come out right. --url and ExportOptions.URL override it;
// APP_URL is the fallback.
func URL(u string) Option { return func(c *config) { c.url = u } }

// TrailingSlash sets the canonical URL form and file layout. Default Never.
func TrailingSlash(p SlashPolicy) Option { return func(c *config) { c.slash = p } }

// Paths lists the parameter sets of a route with path parameters. route is a
// route name, or a pattern such as "/blog/{slug}".
func Paths(route string, fn PathsFunc) Option {
	return func(c *config) { c.paths = append(c.paths, pathsSpec{route: route, fn: fn}) }
}

// Page exports a URL that no route of its own serves, such as one answered by
// a mount.
func Page(path string) Option { return func(c *config) { c.pages = append(c.pages, path) } }

// Exclude leaves out every path that matches one of globs. A glob ending in
// /* matches everything below it; otherwise * stays inside one segment.
func Exclude(globs ...string) Option {
	return func(c *config) { c.excludes = append(c.excludes, globs...) }
}

// Redirect adds a redirect rule. status is 301, 302, 303, 307 or 308.
func Redirect(from, to string, status int) Option {
	return func(c *config) {
		c.redirects = append(c.redirects, RedirectRule{From: from, To: to, Status: status})
	}
}

// NotFound names the path whose response becomes 404.html. By default the
// exporter requests a path no app serves and keeps the app's own 404 page.
func NotFound(path string) Option { return func(c *config) { c.notFound = path } }

// Base serves the site under a path prefix, such as "/repo" for a GitHub
// project page. Root-relative URLs in HTML and CSS are prefixed.
func Base(path string) Option { return func(c *config) { c.base = path } }

// Assets sets the asset build directory holding manifest.json. Default
// "public/dist".
func Assets(dir string) Option { return func(c *config) { c.assetsDir = dir } }

// Public sets the directory copied verbatim into the export. Default "public".
func Public(dir string) Option { return func(c *config) { c.publicDir = dir } }

// CSPStrict makes a cross-origin script that the nonce allowed an error
// (S008) instead of adding its origin to script-src.
func CSPStrict() Option { return func(c *config) { c.cspStrict = true } }

// Checks adds checks run over every export.
func Checks(checks ...Check) Option {
	return func(c *config) { c.checks = append(c.checks, checks...) }
}

// Search builds a full-text search index of the exported pages: the index
// in /_search/index.json (sharded above 1 MiB) and the browser client in
// /_search/client.js. Pages marked noindex are left out; opts narrow it
// further, such as search.Include("/docs/*"). See package search.
func Search(opts ...search.Option) Option {
	return func(c *config) {
		c.searchOn = true
		c.search = append(c.search, opts...)
	}
}

// Site is a configured exporter for one app.
type Site struct {
	app App
	cfg config
}

// New returns a Site that exports app.
func New(app App, opts ...Option) *Site {
	s := &Site{app: app, cfg: config{assetsDir: "public/dist", publicDir: "public"}}
	for _, o := range opts {
		o(&s.cfg)
	}
	return s
}

// ExportOptions are the per-run settings, usually from the export command's
// flags. Zero values take the Site's options or the defaults.
type ExportOptions struct {
	// Out is the output directory. Default "dist".
	Out string
	// Target writes the host files. Default Cloudflare().
	Target Target
	// URL overrides the URL option and APP_URL.
	URL string
	// Base overrides the Base option.
	Base string
	// Host exports the routes of this Host group too, and sends it as the
	// request Host.
	Host string
	// Drafts makes Drafts(ctx) true in handlers.
	Drafts bool
	// NoIndex writes a Disallow robots.txt and an X-Robots-Tag header, for
	// preview deploys.
	NoIndex bool
	// Verify renders everything twice and reports differences (S006).
	Verify bool
	// Allow lists codes whose errors do not fail the export.
	Allow []string
	// DryRun builds and checks but writes nothing.
	DryRun bool
	// PageTimeout bounds one render. Default 30s.
	PageTimeout time.Duration
	// Workers is the number of concurrent renders. Default GOMAXPROCS.
	Workers int
	// VercelJSON makes the vercel target write plain files and a
	// vercel.json, for projects that Vercel builds from Git, instead of the
	// Build Output API layout.
	VercelJSON bool
	// CNAME is the custom domain the github-pages target writes to CNAME.
	// Default: the host of the site URL, unless it is a github.io, localhost
	// or loopback address.
	CNAME string
	// Backend overrides the static.Backend URL and turns split mode on
	// when the Site declares no Backend.
	Backend string
	// VerifyBackend checks the deployed backend over the network, as
	// VerifyBackend does, before anything is written; its diagnostics join
	// the Report.
	VerifyBackend bool
	// RequireBuildMatch makes a backend on another build an error (S032)
	// under VerifyBackend.
	RequireBuildMatch bool
	// Pagefind runs the pagefind binary, which must be on PATH, over the
	// written site before it replaces the previous export. It writes its own
	// index to /pagefind/, next to any static.Search index.
	Pagefind bool
}
