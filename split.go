package static

import (
	"net"
	"net/url"
	"os"
	"path"
	"slices"
	"strings"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/fletch/router"
	"golang.org/x/net/publicsuffix"
)

// Paths a Fletch backend owns in every split topology.
const (
	LivePrefix   = "/_fletch/live"
	ContractPath = "/_fletch/contract"
	// ManifestFile is where a split export describes itself, relative to
	// the site root. verify-backend and the preview read it.
	ManifestFile = "_fletch/static.json"
)

// Topologies of a split deploy, as recorded in the Manifest.
const (
	// TopologySeparate serves the site and the backend from two origins;
	// shells join the backend's absolute Live endpoint.
	TopologySeparate = "separate"
	// TopologyProxy has the static host proxy Dynamic paths, Live
	// endpoints and the contract to the backend, so everything is
	// same-origin.
	TopologyProxy = "proxy"
	// TopologyMixed proxies HTTP paths but joins Live on the backend
	// origin (LiveDirect).
	TopologyMixed = "mixed"
)

// ShellMode picks how a Live page is exported under a Backend.
type ShellMode int

const (
	// Render runs the view's Mount at export and ships its output, which the
	// first frame after join replaces.
	Render ShellMode = iota
	// Empty exports an empty Live root: no Mount runs at export.
	Empty
)

// String returns "render" or "empty".
func (m ShellMode) String() string {
	if m == Empty {
		return "empty"
	}
	return "render"
}

// BackendOption configures Backend.
type BackendOption func(*backendConfig)

type backendConfig struct {
	url         string
	proxy       bool
	prefixes    []string
	liveDirect  bool
	dynamic     []string
	credentials bool
	shells      map[string]ShellMode
	shellOrder  []string
}

// Backend declares the Fletch backend that serves what a static site
// cannot: Live pages (exported as shells that join it at run time),
// Dynamic paths, and forms. url is its origin, such as
// "https://app.example.com"; --backend overrides it and
// $FLETCH_BACKEND_URL is the fallback. The export proves in process that
// the backend accepts the site, and fails with S017 to S027 when it would
// not.
func Backend(url string, opts ...BackendOption) Option {
	return func(c *config) {
		b := &backendConfig{url: url, shells: map[string]ShellMode{}}
		for _, o := range opts {
			o(b)
		}
		c.backend = b
	}
}

// Proxy has the static host proxy backend paths, so the browser sees one
// origin. With no prefixes it proxies the Dynamic globs; Live endpoints
// and the contract are always added (Live unless LiveDirect).
func Proxy(prefixes ...string) BackendOption {
	return func(b *backendConfig) {
		b.proxy = true
		b.prefixes = append(b.prefixes, prefixes...)
	}
}

// LiveDirect keeps Live on the backend origin under Proxy, for hosts that
// proxy HTTP but not WebSockets.
func LiveDirect() BackendOption { return func(b *backendConfig) { b.liveDirect = true } }

// Dynamic declares backend-owned paths: they are not exported, links to
// them are legal (and point at the backend unless proxied), and each must
// match a backend route (S016). A glob ending in /* matches everything
// below it.
func Dynamic(globs ...string) BackendOption {
	return func(b *backendConfig) { b.dynamic = append(b.dynamic, globs...) }
}

// Credentials makes Live and backend requests carry the user's cookies.
// Lax cookies reach only a same-site backend, so a backend on another site
// is S021 unless Proxy is set.
func Credentials() BackendOption { return func(b *backendConfig) { b.credentials = true } }

// LiveShell sets the shell mode of one Live route, by name or path.
// Default Render.
func LiveShell(route string, mode ShellMode) BackendOption {
	return func(b *backendConfig) {
		if _, ok := b.shells[route]; !ok {
			b.shellOrder = append(b.shellOrder, route)
		}
		b.shells[route] = mode
	}
}

// Rewrite serves the exported file to at every path matching from, with
// status 200, as a host rule: an SPA fallback such as
// Rewrite("/docs-app/*", "/docs-app/index.html"). It needs no Backend.
func Rewrite(from, to string) Option {
	return func(c *config) {
		c.rewrites = append(c.rewrites, RedirectRule{From: from, To: to, Status: 200})
	}
}

// Manifest is /_fletch/static.json: what a split export expects of its
// backend. verify-backend compares a deployed backend's contract to it.
type Manifest struct {
	Version     int            `json:"version"`
	Site        string         `json:"site"`
	Backend     string         `json:"backend"`
	Topology    string         `json:"topology"`
	Credentials bool           `json:"credentials"`
	Proto       int            `json:"proto,omitempty"`
	Build       string         `json:"build,omitempty"`
	Live        []ManifestLive `json:"live"`
	Dynamic     []string       `json:"dynamic"`
	Proxy       []string       `json:"proxy"`
	Rewrites    []RedirectRule `json:"rewrites,omitempty"`
}

// ManifestLive is one exported Live shell.
type ManifestLive struct {
	Name string `json:"name,omitempty"`
	// Path is the Live page's route path, the key of the backend contract.
	Path string `json:"path"`
	// Page is the URL path of the exported shell.
	Page string `json:"page"`
	// Endpoint is what the shell joins: absolute, or relative to the site
	// under Proxy.
	Endpoint string `json:"endpoint"`
	FP       string `json:"fp"`
	Mode     string `json:"mode"`
}

// splitState is the resolved backend of one export.
type splitState struct {
	cfg         backendConfig
	backend     *url.URL
	topology    string
	liveBase    string
	proxy       []string
	credentials bool
	origin      string // the site origin, as browsers send it
}

func (s *splitState) proxied() bool { return s.topology != TopologySeparate }

func (s *splitState) liveProxied() bool { return s.topology == TopologyProxy }

func (s *splitState) backendOrigin() string { return s.backend.Scheme + "://" + s.backend.Host }

// dynamic reports whether p is a backend-owned path.
func (s *splitState) dynamic(p string) bool {
	if s == nil {
		return false
	}
	for _, g := range s.cfg.dynamic {
		if globMatch(g, p) {
			return true
		}
	}
	return false
}

// proxiedPath reports whether the host proxies p to the backend.
func (s *splitState) proxiedPath(p string) bool {
	if s == nil {
		return false
	}
	for _, g := range s.proxy {
		if globMatch(g, p) || g == p {
			return true
		}
	}
	return false
}

func (e *exporter) splitError(code string, sev ax.Severity, msg, hint string) {
	e.diags.add(diagSpec{code: code, severity: sev, message: msg, hint: hint})
}

// resolveSplit settles the backend URL, topology and Live base before any
// page renders, since shells carry the endpoint.
func (e *exporter) resolveSplit() {
	cfg := e.cfg.backend
	if cfg == nil && e.opts.Backend == "" {
		for _, r := range e.cfg.rewrites {
			e.checkRewrite(r)
		}
		return
	}
	if cfg == nil {
		cfg = &backendConfig{shells: map[string]ShellMode{}}
	}
	for _, r := range e.cfg.rewrites {
		e.checkRewrite(r)
	}
	for _, g := range append(slices.Clone(cfg.dynamic), cfg.prefixes...) {
		if !strings.HasPrefix(g, "/") {
			e.splitError(CodeSplitConfig, ax.SeverityError, "static.Dynamic/Proxy glob "+quote(g)+" must start with /", "Write it as a URL path glob such as \"/app/*\"")
		}
	}
	raw := cmpOr(e.opts.Backend, cfg.url, os.Getenv("FLETCH_BACKEND_URL"))
	if raw == "" {
		e.splitError(CodeSplitConfig, ax.SeverityError, "static.Backend has no URL",
			"Pass the backend origin to static.Backend, run export with --backend, or set $FLETCH_BACKEND_URL")
		return
	}
	u, err := url.Parse(raw)
	bad := func(msg, hint string) { e.splitError(CodeBackendURL, ax.SeverityError, msg, hint) }
	switch {
	case err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "":
		bad("backend URL "+quote(raw)+" must be an absolute http(s) URL", "Use the backend's origin, such as https://app.example.com")
		return
	case strings.Trim(u.Path, "/") != "" || u.RawQuery != "" || u.Fragment != "" || u.User != nil:
		bad("backend URL "+quote(raw)+" must be an origin, with no path, query or credentials", "Use "+u.Scheme+"://"+u.Host)
		return
	}
	s := &splitState{cfg: *cfg, backend: &url.URL{Scheme: u.Scheme, Host: strings.ToLower(u.Host)}, credentials: cfg.credentials}
	s.origin = e.site.Scheme + "://" + e.site.Host
	if e.site.Scheme == "https" && s.backend.Scheme == "http" && !loopback(s.backend.Hostname()) {
		bad("backend "+s.backendOrigin()+" is http, but the site "+s.origin+" is https; browsers block it as mixed content",
			"Serve the backend over https")
	}
	if s.backendOrigin() == s.origin && !cfg.proxy {
		bad("backend "+s.backendOrigin()+" is the site's own origin", "Give the backend its own host (app.example.com), or add static.Proxy()")
	}

	s.topology = TopologySeparate
	if cfg.proxy {
		s.topology = TopologyProxy
		if cfg.liveDirect {
			s.topology = TopologyMixed
		}
	}
	switch name := e.target.Name(); {
	case cfg.proxy && name == "github-pages":
		e.splitError(CodeTargetSplit, ax.SeverityError, "GitHub Pages can't proxy; static.Proxy() needs a host that does",
			"Remove static.Proxy() or pick cloudflare/netlify/vercel")
		s.topology = TopologySeparate
	case s.topology == TopologyProxy && (name == "netlify" || name == "vercel"):
		e.splitError(CodeTargetSplit, ax.SeverityWarning, name+" proxies HTTP but is not known to proxy WebSockets, so Live joins the backend directly (LiveDirect)",
			"Add static.LiveDirect() to make this explicit, or use the cloudflare target to proxy Live too")
		s.topology = TopologyMixed
	}
	if s.proxied() {
		s.proxy = append(s.proxy, cmpSlice(cfg.prefixes, cfg.dynamic)...)
		s.proxy = append(s.proxy, ContractPath)
		if s.liveProxied() {
			s.proxy = append(s.proxy, LivePrefix+"/*")
		}
		s.proxy = dedupe(s.proxy)
	}
	s.liveBase = s.backendOrigin() + LivePrefix
	if s.liveProxied() {
		s.liveBase = LivePrefix
	}
	if s.credentials && !s.liveProxied() && !sameSite(e.site.Hostname(), s.backend.Hostname()) {
		e.splitError(CodeCrossSite, ax.SeverityError,
			"static.Credentials(): "+e.site.Hostname()+" and "+s.backend.Hostname()+" are different sites; Lax cookies are not sent cross-site",
			"Use a same-site backend host (app."+siteOf(e.site.Hostname())+") or static.Proxy()")
	}
	e.split = s
}

func (e *exporter) checkRewrite(r RedirectRule) {
	if !strings.HasPrefix(r.From, "/") || !strings.HasPrefix(r.To, "/") {
		e.splitError(CodeSplitConfig, ax.SeverityError, "static.Rewrite("+quote(r.From)+", "+quote(r.To)+"): both paths must start with /", "")
		return
	}
	if e.target.Name() == "github-pages" {
		e.splitError(CodeTargetSplit, ax.SeverityError, "GitHub Pages can't rewrite "+r.From+" to "+r.To+"; it serves files and 404.html only",
			"Remove static.Rewrite or pick cloudflare/netlify/vercel")
		return
	}
	if e.cfg.backend != nil {
		for _, g := range e.cfg.backend.dynamic {
			if globsOverlap(g, r.From) {
				e.diags.add(diagSpec{code: CodeSplitConflict, severity: ax.SeverityError, path: r.From,
					message: "static.Rewrite(" + quote(r.From) + ") overlaps static.Dynamic(" + quote(g) + ")",
					hint:    "A path is served by the static host or the backend, not both; narrow one of them"})
			}
		}
	}
	e.rewrites = append(e.rewrites, r)
}

// globsOverlap reports whether some path matches both globs, judged by a
// sample path of each.
func globsOverlap(a, b string) bool {
	sample := func(g string) string {
		if pre, ok := strings.CutSuffix(g, "/*"); ok {
			return pre + "/x"
		}
		return g
	}
	return globMatch(a, sample(b)) || globMatch(b, sample(a))
}

func cmpSlice(a, b []string) []string {
	if len(a) > 0 {
		return a
	}
	return b
}

func dedupe(in []string) []string {
	var out []string
	for _, s := range in {
		if !slices.Contains(out, s) {
			out = append(out, s)
		}
	}
	return out
}

func quote(s string) string { return `"` + s + `"` }

func loopback(host string) bool {
	if host == "localhost" || strings.HasSuffix(host, ".localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

// siteOf is the registrable domain of host (eTLD+1), or host itself for
// an IP address or a name with no public suffix.
func siteOf(host string) string {
	host = strings.ToLower(strings.TrimSuffix(host, "."))
	if net.ParseIP(host) != nil || host == "localhost" || strings.HasSuffix(host, ".localhost") {
		if host != "localhost" && strings.HasSuffix(host, ".localhost") {
			return "localhost"
		}
		return host
	}
	if s, err := publicsuffix.EffectiveTLDPlusOne(host); err == nil {
		return s
	}
	return host
}

func sameSite(a, b string) bool { return siteOf(a) == siteOf(b) }

// shellMode is the LiveShell mode of r.
func (s *splitState) shellMode(r *route) ShellMode {
	if s == nil || r == nil {
		return Render
	}
	if m, ok := s.cfg.shells[r.info.Name]; ok && r.info.Name != "" {
		return m
	}
	return s.cfg.shells[r.info.Path]
}

// exportInfo is the router.ExportInfo every export request of path p
// carries under a backend.
func (e *exporter) exportInfo(p string) router.ExportInfo {
	r := e.routeFor(p)
	return router.ExportInfo{
		SiteOrigin:  e.split.origin,
		LiveBase:    e.split.liveBase,
		Credentials: e.split.credentials,
		ShellEmpty:  r != nil && r.info.Kind == "live" && e.split.shellMode(r) == Empty,
	}
}

// checkShellNames reports LiveShell options that name no Live route.
func (e *exporter) checkShellNames() {
	if e.split == nil {
		return
	}
	for _, name := range e.split.cfg.shellOrder {
		found := false
		for _, r := range e.routes {
			found = found || (r.info.Kind == "live" && (r.info.Name == name || r.info.Path == name))
		}
		if !found {
			e.splitError(CodeSplitConfig, ax.SeverityError, "static.LiveShell("+quote(name)+") names no Live route",
				"Use the name or path of a page mounted with fletch.MountLive")
		}
	}
}

// suggestDynamic is the Dynamic glob that would cover p: its first
// segment with /*, or p itself for a one-segment path.
func suggestDynamic(p string) string {
	t := strings.Trim(p, "/")
	if first, _, ok := strings.Cut(t, "/"); ok {
		return "/" + first + "/*"
	}
	return path.Clean("/" + t)
}

func dynamicHint(p string) string {
	return "Add static.Dynamic(" + quote(suggestDynamic(p)) + ") to static.Backend(...) so the backend serves it, or stop linking to it"
}
