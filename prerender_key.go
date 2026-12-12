package static

import (
	"context"
	"fmt"
	"maps"
	"net/http"
	"slices"
	"strings"

	"fletch.page/router"
)

const (
	maxKeyedEntries = 4096
	maxVariantBytes = 256
)

type cacheKey struct{ host, variant, path string }
type variantContextKey struct{}

// CacheKey returns the public variant during a WithCacheKeyFunc render.
// It is absent on live requests and in path-only and host-only renders.
func CacheKey(ctx context.Context) (string, bool) {
	key, ok := ctx.Value(variantContextKey{}).(string)
	return key, ok
}

// WithHostKey partitions snapshots by normalized request host and path.
// Validate the tenant before this middleware. Keyed renders are always lazy.
// Supplying more than one key option panics.
func WithHostKey() PrerenderOption { return keyOption(nil) }

// WithCacheKeyFunc adds a public variant to the normalized host and path.
// Return an empty string to bypass caching. Keys over 256 bytes also bypass.
// A nil function or more than one key option panics.
func WithCacheKeyFunc(fn func(*http.Request) string) PrerenderOption {
	if fn == nil {
		panic("static: nil cache key function")
	}
	return keyOption(fn)
}

func keyOption(fn func(*http.Request) string) PrerenderOption {
	return prerenderOption(func(c *prerenderConfig) {
		if c.keyed {
			panic("static: multiple prerender key options")
		}
		c.keyed, c.variant = true, fn
	})
}

func (p *Prerenderer) requestKey(r *http.Request) (cacheKey, bool) {
	k := cacheKey{path: r.URL.Path}
	if !p.cfg.keyed {
		return k, true
	}
	host, ok := router.NormalizeHost(r.Host)
	if !ok || len(r.Header.Values("Authorization")) > 0 || r.URL.ForceQuery {
		return cacheKey{}, false
	}
	k.host = host
	if p.cfg.variant != nil {
		k.variant = p.cfg.variant(r)
		if k.variant == "" || len(k.variant) > maxVariantBytes {
			return cacheKey{}, false
		}
	}
	return k, true
}

// InvalidateHost drops all variants for a normalized host, optionally limited
// to paths. An invalid host or a path-only cache returns an error.
func (p *Prerenderer) InvalidateHost(host string, paths ...string) error {
	h, ok := router.NormalizeHost(host)
	if !p.cfg.keyed || !ok {
		return fmt.Errorf("static: InvalidateHost requires keyed caching and a valid host")
	}
	p.evict(h, "", paths)
	return nil
}

// InvalidateKey drops a public variant across all hosts, optionally limited
// to paths. An invalid key or missing WithCacheKeyFunc returns an error.
func (p *Prerenderer) InvalidateKey(key string, paths ...string) error {
	if p.cfg.variant == nil || key == "" || len(key) > maxVariantBytes {
		return fmt.Errorf("static: InvalidateKey requires WithCacheKeyFunc and a 1 to 256 byte key")
	}
	p.evict("", key, paths)
	return nil
}

func (p *Prerenderer) evict(host, variant string, paths []string) {
	matches := func(k cacheKey) bool {
		return (host == "" || host == k.host) && (variant == "" || variant == k.variant) && (len(paths) == 0 || slices.Contains(paths, k.path))
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	m := maps.Clone(*p.snaps.Load())
	maps.DeleteFunc(m, func(k cacheKey, _ *snapshot) bool { return matches(k) })
	maps.DeleteFunc(p.flights, func(k flightKey, _ *flight) bool { return matches(k.cacheKey) })
	p.snaps.Store(&m)
	if host != "" || variant != "" || p.engine == nil {
		return
	}
	for _, path := range paths {
		if len(p.added) >= maxKeyedEntries || !p.selected(path) || reserved(path) || p.engine.excluded(path) {
			continue
		}
		for _, r := range p.engine.routes {
			if r.pat.hasParams() && r.pat.match(path) && r.public() && r.info.Kind != "live" {
				p.added[path] = true
				break
			}
		}
	}
}

type hostPlan struct {
	engine *exporter
	items  map[string]planItem
}

// Freeze the shared Paths results before swapping plans. A failed enumeration
// must not flush good snapshots, and a host miss must not run user callbacks.
func (e *exporter) prepareKeyed(ctx context.Context) error {
	if err := e.loadRouteTable(e.app.Router().RouteTable()); err != nil {
		return err
	}
	for _, path := range e.cfg.pages {
		if !strings.HasPrefix(path, "/") {
			return fmt.Errorf("static: Page(%q): path must start with /", path)
		}
	}
	e.cfg.paths = slices.Clone(e.cfg.paths)
	for i, ps := range e.cfg.paths {
		r := e.routeByNameOrPattern(ps.route)
		if r == nil || ps.fn == nil {
			return fmt.Errorf("static: Paths(%q): requires a GET route and PathsFunc", ps.route)
		}
		sets, err := ps.fn(ctx)
		if err != nil {
			return fmt.Errorf("static: Paths(%q): %w", ps.route, err)
		}
		frozen := make([]Params, len(sets))
		for j, params := range sets {
			if _, err := e.buildPath(r, params); err != nil {
				return fmt.Errorf("static: Paths(%q): %w", ps.route, err)
			}
			frozen[j] = maps.Clone(params)
		}
		e.cfg.paths[i].fn = func(context.Context) ([]Params, error) { return frozen, nil }
	}
	return ctx.Err()
}

// RoutesFor returns registration order, not dispatch order. A hosted mount
// or parameter route can shadow even a literal global route.
func (p *Prerenderer) hostPlanLocked(host string) (*hostPlan, error) {
	table, err := p.app.Router().RoutesFor(host)
	if err != nil {
		return nil, err
	}
	if len(table) == 0 {
		return nil, nil
	}
	pattern := ""
	for _, info := range table {
		if info.Host != "" {
			pattern = info.Host
			break
		}
	}
	if hp := p.hostPlans[pattern]; hp != nil {
		return hp, nil
	}
	e := p.engine.fork()
	e.routes, e.mounts, e.allRoutes = nil, nil, nil
	if err := e.loadRouteTable(table); err != nil {
		return nil, err
	}
	slices.SortStableFunc(e.routes, func(a, b *route) int { return strings.Compare(b.info.Host, a.info.Host) })
	e.cfg.paths = slices.DeleteFunc(slices.Clone(e.cfg.paths), func(ps pathsSpec) bool { return e.routeByNameOrPattern(ps.route) == nil })
	items, err := e.planFor(context.Background(), e.publicRoute)
	if err != nil {
		return nil, err
	}
	hp := &hostPlan{engine: e, items: map[string]planItem{}}
	for _, it := range items {
		if !p.selected(it.path) {
			continue
		}
		hp.items[it.path] = it
	}
	p.hostPlans[pattern] = hp
	return hp, nil
}

func (e *exporter) publicRoute(path string) *route {
	for _, hosted := range []bool{true, false} {
		var match *route
		for _, r := range e.routes {
			if (r.info.Host != "") != hosted || !r.pat.match(path) {
				continue
			}
			if !r.pat.hasParams() {
				match = r
				break
			}
			if match != nil {
				return nil
			}
			match = r
		}
		if match != nil {
			if !match.public() || match.info.Kind == "live" {
				return nil
			}
			return match
		}
		for _, r := range e.mounts {
			if (r.info.Host != "") == hosted && (strings.HasPrefix(path, r.info.Path) || path == strings.TrimSuffix(r.info.Path, "/")) {
				return r
			}
		}
	}
	return nil
}

func keyedHeadersSafe(h http.Header) bool {
	for name, values := range h {
		switch http.CanonicalHeaderKey(name) {
		case "Set-Cookie":
			return false
		case "Cache-Control":
			cc := strings.ToLower(strings.Join(values, ","))
			if strings.Contains(cc, "no-store") || strings.Contains(cc, "private") {
				return false
			}
		case "Vary":
			for _, v := range values {
				for field := range strings.SplitSeq(v, ",") {
					if field = strings.TrimSpace(field); field != "" && !strings.EqualFold(field, "Accept-Encoding") {
						return false
					}
				}
			}
		}
	}
	return true
}
