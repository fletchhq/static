package static

import (
	"context"
	"fmt"
	"net/http"
	"net/url"
	"path"
	"slices"
	"strings"

	"fletch.page/ax"
	"fletch.page/router"
)

type route struct {
	info router.Route
	pat  *pattern
}

func (r *route) label() string {
	if r == nil {
		return ""
	}
	if r.info.Name != "" {
		return r.info.Name + " " + r.info.Path
	}
	return r.info.Path
}

func (r *route) public() bool {
	return r.info.Authorize == nil || r.info.Authorize.Public
}

const (
	sourceAuto  = "auto"
	sourcePaths = "paths"
	sourcePage  = "page"
	sourceCrawl = "crawl"
)

type planItem struct {
	path   string
	route  *route
	source string
}

var reservedPrefixes = []string{"/_fletch/", "/assets/"}

func reserved(p string) bool {
	if p == "/healthz" || p == "/readyz" {
		return true
	}
	for _, pre := range reservedPrefixes {
		if strings.HasPrefix(p, pre) {
			return true
		}
	}
	return false
}

func (e *exporter) loadRoutes() error {
	return e.loadRouteTable(slices.DeleteFunc(e.app.Router().RouteTable(), func(info router.Route) bool {
		return info.Host != "" && info.Host != e.host
	}))
}

func (e *exporter) loadRouteTable(table []router.Route) error {
	for _, info := range table {
		pat, err := compilePattern(info.Path)
		if err != nil {
			return fmt.Errorf("static: route %s: %w", info.Path, err)
		}
		r := &route{info: info, pat: pat}
		e.allRoutes = append(e.allRoutes, r)
		if info.Kind != "mount" && info.Method != http.MethodGet {
			continue
		}
		if info.Kind == "mount" {
			e.mounts = append(e.mounts, r)
		} else {
			e.routes = append(e.routes, r)
		}
	}
	slices.SortStableFunc(e.mounts, func(a, b *route) int { return len(b.info.Path) - len(a.info.Path) })
	return nil
}

// routeFor finds the route that serves the decoded path p: a static route
// first, then a parameterized one, then the longest mount.
func (e *exporter) routeFor(p string) *route {
	for _, r := range e.routes {
		if !r.pat.hasParams() && r.info.Path == p {
			return r
		}
	}
	for _, r := range e.routes {
		if r.pat.hasParams() && r.pat.match(p) {
			return r
		}
	}
	for _, r := range e.mounts {
		if strings.HasPrefix(p, r.info.Path) {
			return r
		}
	}
	return nil
}

func (e *exporter) routeByNameOrPattern(s string) *route {
	for _, r := range e.routes {
		if r.info.Name == s {
			return r
		}
	}
	for _, r := range e.routes {
		if r.info.Path == s {
			return r
		}
	}
	return nil
}

func hasExt(p string) bool {
	return path.Ext(path.Base(p)) != "" && !strings.HasSuffix(p, "/")
}

// globMatch matches a URL path against an Exclude glob. A glob ending in /*
// matches every path below its prefix; otherwise path.Match rules apply.
func globMatch(glob, p string) bool {
	if base, ok := strings.CutSuffix(glob, "/*"); ok {
		for i := 1; i < len(p); i++ {
			if p[i] != '/' || i == len(p)-1 {
				continue
			}
			if m, _ := path.Match(base, p[:i]); m {
				return true
			}
		}
		if base == "" {
			return true
		}
	}
	m, _ := path.Match(glob, p)
	return m
}

func (e *exporter) excluded(p string) bool {
	if e.split.dynamic(p) {
		return true
	}
	for _, g := range e.cfg.excludes {
		if globMatch(g, p) {
			return true
		}
	}
	return false
}

func (e *exporter) plan(ctx context.Context) ([]planItem, error) {
	return e.planFor(ctx, nil)
}

func (e *exporter) planFor(ctx context.Context, winner func(string) *route) ([]planItem, error) {
	var items []planItem
	seen := map[string]bool{}
	addItem := func(it planItem) {
		if seen[it.path] || e.excluded(it.path) {
			return
		}
		if winner != nil && it.route != winner(it.path) {
			return
		}
		seen[it.path] = true
		items = append(items, it)
	}

	for _, r := range e.routes {
		p := r.info.Path
		if strings.Contains(p, "{") || reserved(p) || !r.public() {
			continue
		}
		switch r.info.Kind {
		case "live":
			if e.split == nil {
				if !e.excluded(p) {
					e.diags.add(diagSpec{
						code: CodeLive, severity: ax.SeverityError, route: r.label(), path: p,
						message: "Live route " + p + " needs a server and cannot be exported",
						hint:    liveHint(r),
					})
				}
				continue
			}
		case "html", "http":
		default:
			if !hasExt(p) {
				e.diags.add(diagSpec{
					code: CodeContentType, severity: ax.SeverityInfo, route: r.label(), path: p,
					message: fmt.Sprintf("%s route %s has no file extension and was skipped; static hosts pick Content-Type by extension", r.info.Kind, p),
					hint:    "Give the route a path with an extension, such as " + p + ".json",
				})
				continue
			}
		}
		addItem(planItem{path: p, route: r, source: sourceAuto})
	}

	for _, ps := range e.cfg.paths {
		r := e.routeByNameOrPattern(ps.route)
		if r == nil {
			return nil, fmt.Errorf("static: Paths(%q): no GET route has that name or pattern", ps.route)
		}
		if ps.fn == nil {
			return nil, fmt.Errorf("static: Paths(%q): nil PathsFunc", ps.route)
		}
		sets, err := ps.fn(ctx)
		if err != nil {
			return nil, fmt.Errorf("static: Paths(%q): %w", ps.route, err)
		}
		for _, params := range sets {
			p, err := e.buildPath(r, params)
			if err != nil {
				return nil, fmt.Errorf("static: Paths(%q) route %s: %w", ps.route, r.label(), err)
			}
			if !e.checkExplicit(r, p) {
				continue
			}
			addItem(planItem{path: p, route: r, source: sourcePaths})
			e.checkDynamicConflict("static.Paths("+quote(ps.route)+")", p)
		}
	}

	for _, p := range e.cfg.pages {
		if !strings.HasPrefix(p, "/") {
			return nil, fmt.Errorf("static: Page(%q): path must start with /", p)
		}
		var r *route
		if winner != nil {
			r = winner(p)
			if r == nil {
				continue
			}
		} else {
			r = e.routeFor(p)
		}
		if !e.checkExplicit(r, p) {
			continue
		}
		addItem(planItem{path: p, route: r, source: sourcePage})
		e.checkDynamicConflict("static.Page("+quote(p)+")", p)
	}
	e.checkShellNames()
	return items, nil
}

func (e *exporter) checkDynamicConflict(what, p string) {
	if !e.split.dynamic(p) {
		return
	}
	e.diags.add(diagSpec{code: CodeSplitConflict, severity: ax.SeverityError, path: p,
		message: what + " exports " + p + ", which static.Dynamic declares backend-owned",
		hint:    "A path is served by the static host or the backend, not both; drop one of the two"})
}

// liveHint is S001's hint: the way to export a Live page is a backend.
func liveHint(r *route) string {
	return "If this site has a backend, add static.Backend(\"https://app.example.com\") (see docs/static.md#split-deploy); otherwise exclude " + r.info.Path
}

func (e *exporter) buildPath(r *route, params Params) (string, error) {
	var escaped string
	var err error
	if r.info.Name != "" {
		keys := make([]string, 0, len(params))
		for k := range params {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		pairs := make([]string, 0, 2*len(keys))
		for _, k := range keys {
			pairs = append(pairs, k, params[k])
		}
		escaped, err = e.app.Router().URL(r.info.Name, pairs...)
	} else {
		escaped, err = r.pat.build(params)
	}
	if err != nil {
		return "", err
	}
	return url.PathUnescape(escaped)
}

func (e *exporter) checkExplicit(r *route, p string) bool {
	if r == nil {
		return true
	}
	if r.info.Kind == "live" && e.split == nil {
		e.diags.add(diagSpec{
			code: CodeLive, severity: ax.SeverityError, route: r.label(), path: p,
			message: "Live route " + p + " needs a server and cannot be exported",
			hint:    liveHint(r),
		})
		return false
	}
	if !r.public() {
		e.diags.add(diagSpec{
			code: CodeNotPublic, severity: ax.SeverityError, route: r.label(), path: p,
			message: "route " + r.label() + " runs " + r.info.Authorize.Method + ", so " + p + " needs a signed-in user",
			hint:    "Embed router.Public in the route's input if the page is public, or stop exporting it",
		})
		return false
	}
	return true
}
