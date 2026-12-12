package static

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/base64"
	"fmt"
	"maps"
	"net/http"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/andybalholm/brotli"
)

// WarmMode picks when a Prerenderer renders its plan.
type WarmMode int

const (
	// AtBoot renders the whole plan in Warm, so a failing safety check stops
	// startup and the first request is already a hit. It is the default.
	// Keyed caches always render lazily.
	AtBoot WarmMode = iota
	// Lazy renders a planned path on its first cacheable request.
	Lazy
)

const defaultCacheControl = "public, max-age=0, must-revalidate"

var defaultSkipCookies = []string{"fletch_session", "session"}

// PrerenderOption configures a Prerenderer. Every Option is one too, so
// Paths, Page, Exclude, URL and CSPStrict work the same as for New.
type PrerenderOption interface{ applyPrerender(*prerenderConfig) }

func (o Option) applyPrerender(c *prerenderConfig) { o(&c.site) }

type prerenderOption func(*prerenderConfig)

func (o prerenderOption) applyPrerender(c *prerenderConfig) { o(c) }

type prerenderConfig struct {
	site        config
	keyed       bool
	variant     func(*http.Request) string
	globs       []string
	mode        WarmMode
	revalidate  time.Duration
	skipCookies []string
	skipRequest func(*http.Request) bool
	report      func(path string, err error)
}

// Routes limits prerendering to the planned paths that match one of globs,
// such as "/pricing" or "/blog/*". Without it the whole plan is served from
// memory.
func Routes(globs ...string) PrerenderOption {
	return prerenderOption(func(c *prerenderConfig) { c.globs = append(c.globs, globs...) })
}

// Warm picks when the plan is rendered. Default AtBoot.
func Warm(m WarmMode) PrerenderOption {
	return prerenderOption(func(c *prerenderConfig) { c.mode = m })
}

// Revalidate re-renders a snapshot older than d in the background while the
// old one is still served. Zero, the default, keeps snapshots until
// Invalidate or Refresh.
func Revalidate(d time.Duration) PrerenderOption {
	return prerenderOption(func(c *prerenderConfig) { c.revalidate = d })
}

// SkipCookies names the session cookies whose presence sends a request to
// the live handler, replacing the default "fletch_session" and "session".
func SkipCookies(names ...string) PrerenderOption {
	return prerenderOption(func(c *prerenderConfig) { c.skipCookies = names })
}

// SkipRequest sends every request for which fn returns true to the live
// handler.
func SkipRequest(fn func(*http.Request) bool) PrerenderOption {
	return prerenderOption(func(c *prerenderConfig) { c.skipRequest = fn })
}

// WithErrorReporter receives the renders that failed or could not be cached
// after Warm: a failed re-render (the stale snapshot is kept), or a page that
// looks per-user and is served live.
func WithErrorReporter(fn func(path string, err error)) PrerenderOption {
	return prerenderOption(func(c *prerenderConfig) { c.report = fn })
}

// PrerenderError lists the safety checks a prerender failed.
type PrerenderError struct {
	Diagnostics []Diagnostic
}

func (e *PrerenderError) Error() string {
	parts := make([]string, len(e.Diagnostics))
	for i, d := range e.Diagnostics {
		parts[i] = d.Code + " " + d.Path + ": " + d.Message
	}
	return "static: prerender: " + strings.Join(parts, "; ")
}

// Unwrap makes errors.Is(err, ErrExport) true, as for a failed export.
func (e *PrerenderError) Unwrap() error { return ErrExport }

type snapshot struct {
	status     int
	header     http.Header
	body       []byte
	br, gz     []byte
	etag       string
	renderedAt time.Time
	// live marks a planned path that rendered but must not be cached; the
	// request goes to the live handler.
	live bool
}

type flightKey struct {
	cacheKey
	gen uint64
}

type flight struct {
	done chan struct{}
	snap *snapshot
}

// Prerenderer serves pages of a dynamic app from in-memory snapshots made by
// the export engine: the same plan, render, CSP hash pass and safety checks.
type Prerenderer struct {
	app App
	cfg prerenderConfig

	snaps atomic.Pointer[map[cacheKey]*snapshot]

	planMu sync.Mutex // serializes planning

	mu          sync.Mutex // guards the fields below and every snaps swap
	engine      *exporter
	plan        map[string]planItem
	planned     bool
	hostPlans   map[string]*hostPlan
	added       map[string]bool
	rendering   int
	epoch       uint64
	allAt       uint64
	invalidated map[string]uint64
	flights     map[flightKey]*flight
}

// Prerender returns a Prerenderer for app. Install its Middleware inside
// secure.New and call Warm at startup:
//
//	pre := static.Prerender(app, static.Routes("/", "/pricing", "/blog/*"))
//	app.Use(pre.Middleware())
//	app.OnStart(pre.Warm)
func Prerender(app App, opts ...PrerenderOption) *Prerenderer {
	p := &Prerenderer{
		app:         app,
		cfg:         prerenderConfig{skipCookies: defaultSkipCookies},
		invalidated: map[string]uint64{},
		flights:     map[flightKey]*flight{},
	}
	for _, o := range opts {
		o.applyPrerender(&p.cfg)
	}
	empty := map[cacheKey]*snapshot{}
	p.snaps.Store(&empty)
	return p
}

// Warm plans the paths. Path-only caches in AtBoot mode also render them
// and return failing safety checks as a *PrerenderError. Keyed caches defer
// host selection and safety checks until the first cacheable request.
func (p *Prerenderer) Warm(ctx context.Context) error {
	if p.cfg.mode == Lazy || p.cfg.keyed {
		_, _, err := p.loadPlan(ctx, true)
		return err
	}
	return p.Refresh(ctx)
}

// Refresh re-plans and re-renders every path, then swaps in the new
// snapshots at once. Keyed caches instead flush on successful planning
// and fill lazily. On error the current snapshots stay.
func (p *Prerenderer) Refresh(ctx context.Context) error {
	e, plan, err := p.loadPlan(ctx, true)
	if err != nil || p.cfg.keyed {
		return err
	}
	p.mu.Lock()
	p.epoch++
	gen := p.epoch
	p.allAt = gen
	clear(p.invalidated)
	p.mu.Unlock()

	paths := sortedKeys(plan)
	snaps := make([]*snapshot, len(paths))
	var failing []Diagnostic
	var failMu sync.Mutex
	jobs := make(chan int)
	var wg sync.WaitGroup
	for range min(runtime.GOMAXPROCS(0), max(len(paths), 1)) {
		wg.Go(func() {
			for i := range jobs {
				snap, fail, reason := p.render(ctx, e, plan[paths[i]], cacheKey{})
				if len(fail) > 0 {
					failMu.Lock()
					failing = append(failing, fail...)
					failMu.Unlock()
					continue
				}
				if reason != nil {
					p.reportErr(paths[i], reason)
				}
				snaps[i] = snap
			}
		})
	}
	for i := range paths {
		jobs <- i
	}
	close(jobs)
	wg.Wait()
	if err := ctx.Err(); err != nil {
		return err
	}
	if len(failing) > 0 {
		return &PrerenderError{Diagnostics: failing}
	}

	p.mu.Lock()
	defer p.mu.Unlock()
	if p.allAt != gen {
		return nil // a later Refresh owns the swap
	}
	m := make(map[cacheKey]*snapshot, len(paths))
	for i, path := range paths {
		if p.genLocked(path) == gen {
			m[cacheKey{path: path}] = snaps[i]
		}
	}
	p.snaps.Store(&m)
	return nil
}

// Invalidate drops the snapshots of paths; each renders again on its next
// cacheable request. A path not yet planned that matches Routes, such as a
// new blog post, joins the plan.
func (p *Prerenderer) Invalidate(paths ...string) {
	if len(paths) == 0 {
		return
	}
	if p.cfg.keyed {
		p.evict("", "", paths)
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	p.epoch++
	m := maps.Clone(*p.snaps.Load())
	var plan map[string]planItem
	for _, path := range paths {
		p.invalidated[path] = p.epoch
		delete(m, cacheKey{path: path})
		if _, ok := p.plan[path]; ok || !p.planned || p.engine == nil || !p.selected(path) || p.engine.excluded(path) {
			continue
		}
		r := p.engine.routeFor(path)
		if r != nil && (r.info.Kind == "live" || !r.public()) {
			continue
		}
		if plan == nil {
			plan = maps.Clone(p.plan)
		}
		plan[path] = planItem{path: path, route: r, source: sourcePage}
	}
	if plan != nil {
		p.plan = plan
	}
	p.snaps.Store(&m)
}

// Middleware serves planned paths from their snapshots. Requests that are
// not GET or HEAD, carry a query string, Authorization or a session cookie,
// and the engine's own renders go to next.
func (p *Prerenderer) Middleware() func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if !p.cacheable(r) {
				next.ServeHTTP(w, r)
				return
			}
			s := p.lookup(r)
			if s == nil || s.live {
				next.ServeHTTP(w, r)
				return
			}
			h := w.Header()
			h.Del(headerCSP)
			h.Del(headerCSPReportOnly)
			serveSnapshot(w, r, s)
		})
	}
}

func (p *Prerenderer) cacheable(r *http.Request) bool {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		return false
	}
	if Exporting(r.Context()) || r.URL.RawQuery != "" || r.Header.Get("Authorization") != "" {
		return false
	}
	for _, name := range p.cfg.skipCookies {
		if _, err := r.Cookie(name); err == nil {
			return false
		}
	}
	return p.cfg.skipRequest == nil || !p.cfg.skipRequest(r)
}

func (p *Prerenderer) lookup(r *http.Request) *snapshot {
	k, ok := p.requestKey(r)
	if !ok {
		return nil
	}
	if s := (*p.snaps.Load())[k]; s != nil {
		if p.cfg.revalidate > 0 && time.Since(s.renderedAt) >= p.cfg.revalidate {
			p.start(k, s)
		}
		return s
	}
	f := p.start(k, nil)
	if f == nil {
		return nil
	}
	select {
	case <-f.done:
		return f.snap
	case <-r.Context().Done():
		return nil
	}
}

// start begins, or joins, the single render of path for its current
// generation. old is the stale snapshot a revalidation keeps on failure.
func (p *Prerenderer) start(k cacheKey, old *snapshot) *flight {
	if !p.isPlanned() {
		if _, _, err := p.loadPlan(context.Background(), false); err != nil {
			p.reportErr("", err)
		}
	}
	p.mu.Lock()
	if p.engine == nil {
		p.mu.Unlock()
		return nil
	}
	e := p.engine
	it, ok := p.plan[k.path]
	if p.cfg.keyed {
		hp, err := p.hostPlanLocked(k.host)
		if hp == nil {
			p.mu.Unlock()
			if err != nil {
				p.reportErr(k.path, err)
			}
			return nil
		}
		e = hp.engine
		it, ok = hp.items[k.path]
		if !ok && p.added[k.path] {
			r := e.publicRoute(k.path)
			if r != nil && r.pat.hasParams() && r.info.Kind != "mount" {
				it, ok = planItem{path: k.path, route: r, source: sourcePage}, true
			}
		}
	}
	defer p.mu.Unlock()
	if !ok {
		return nil
	}
	// A flight may have stored a snapshot after the caller read the map.
	if cur := (*p.snaps.Load())[k]; cur != old {
		if old != nil || cur == nil {
			return nil
		}
		f := &flight{done: make(chan struct{}), snap: cur}
		close(f.done)
		return f
	}
	key := flightKey{k, p.genLocked(k.path)}
	if f, ok := p.flights[key]; ok {
		return f
	}
	// Revalidation replaces an existing key, even when every slot is full.
	// Count detached renders until they actually finish.
	if p.cfg.keyed && (p.rendering >= maxKeyedEntries || old == nil && len(*p.snaps.Load())+p.rendering >= maxKeyedEntries) {
		return nil
	}
	f := &flight{done: make(chan struct{})}
	p.flights[key] = f
	p.rendering++
	go p.renderAndStore(e, it, key, f, old)
	return f
}

func (p *Prerenderer) renderAndStore(e *exporter, it planItem, key flightKey, f *flight, old *snapshot) {
	snap, failing, reason := p.render(context.Background(), e, it, key.cacheKey)
	switch {
	case len(failing) > 0:
		p.reportErr(it.path, &PrerenderError{Diagnostics: failing})
		if old != nil {
			kept := *old
			kept.renderedAt = time.Now()
			snap = &kept
		} else {
			snap = &snapshot{live: true, renderedAt: time.Now()}
		}
	case reason != nil:
		p.reportErr(it.path, reason)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	defer close(f.done)
	p.rendering--
	// Eviction detaches the old flight. Neither publish to its waiters nor
	// remove a newer flight that has since claimed the same key.
	if p.flights[key] != f {
		return
	}
	delete(p.flights, key)
	f.snap = snap
	if key.gen == p.genLocked(it.path) {
		m := maps.Clone(*p.snaps.Load())
		m[key.cacheKey] = snap
		p.snaps.Store(&m)
	}
}

// render runs one path through the export engine. It returns the failing
// diagnostics, or a snapshot; a live snapshot comes with the reason it is not
// cached.
func (p *Prerenderer) render(ctx context.Context, e *exporter, it planItem, k cacheKey) (*snapshot, []Diagnostic, error) {
	run := e.fork()
	if k.host != "" {
		site := *run.site
		site.Host = k.host
		run.site, run.reqHost = &site, k.host
		if k.variant != "" {
			ctx = context.WithValue(ctx, variantContextKey{}, k.variant)
		}
	}
	res := run.fetch(ctx, it.path, acceptFor(it.path))
	run.accept(it.path, it.route, it.source, res)
	pg := run.pages[it.path]
	if pg != nil && pg.html {
		run.postProcess()
	}
	var failing []Diagnostic
	var reason error
	for _, d := range run.diags.sorted(nil) {
		switch {
		case d.Failing():
			failing = append(failing, d)
		case d.Code == CodePrivateCache || (pg == nil && d.Code == CodeContentType):
			reason = fmt.Errorf("static: %s %s: %s; served live", d.Code, it.path, d.Message)
		}
	}
	if len(failing) > 0 {
		return nil, failing, nil
	}
	if p.cfg.keyed && reason == nil && !keyedHeadersSafe(res.header) {
		reason = fmt.Errorf("static: %s has private or unsupported variation headers; served live", it.path)
	}
	if pg == nil && reason == nil {
		reason = fmt.Errorf("static: %s answered %d; only 2xx responses are prerendered, so it is served live", it.path, res.status)
	}
	if reason != nil {
		return &snapshot{live: true, renderedAt: time.Now()}, nil, reason
	}
	snap := newSnapshot(pg)
	if k.variant != "" {
		snap.header.Set("Cache-Control", "private, no-store")
	}
	return snap, nil, nil
}

// loadPlan builds the engine and the plan once, or again when force is set.
func (p *Prerenderer) loadPlan(ctx context.Context, force bool) (*exporter, map[string]planItem, error) {
	p.planMu.Lock()
	defer p.planMu.Unlock()
	if !force && p.isPlanned() {
		p.mu.Lock()
		defer p.mu.Unlock()
		return p.engine, p.plan, nil
	}
	e, plan, err := p.buildPlan(ctx)
	p.mu.Lock()
	defer p.mu.Unlock()
	p.planned = true
	if err != nil {
		if p.engine == nil {
			p.plan = map[string]planItem{}
		}
		return nil, nil, err
	}
	if p.cfg.keyed {
		p.hostPlans = map[string]*hostPlan{}
		p.added = map[string]bool{}
		clear(p.flights)
		empty := map[cacheKey]*snapshot{}
		p.snaps.Store(&empty)
	}
	p.engine, p.plan = e, plan
	return e, plan, nil
}

func (p *Prerenderer) isPlanned() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.planned
}

func (p *Prerenderer) buildPlan(ctx context.Context) (*exporter, map[string]planItem, error) {
	site := &Site{app: p.app, cfg: p.cfg.site}
	e, err := site.newExporter(ExportOptions{})
	if err != nil {
		return nil, nil, err
	}
	e.base = ""
	if p.cfg.keyed {
		return e, nil, e.prepareKeyed(ctx)
	}
	if err := e.loadRoutes(); err != nil {
		return nil, nil, err
	}
	run := e.fork()
	items, err := run.plan(ctx)
	if err != nil {
		return nil, nil, err
	}
	var failing []Diagnostic
	for _, d := range run.diags.sorted(nil) {
		if d.Failing() && p.selected(d.Path) {
			failing = append(failing, d)
		}
	}
	if len(failing) > 0 {
		return nil, nil, &PrerenderError{Diagnostics: failing}
	}
	plan := map[string]planItem{}
	for _, it := range items {
		if p.selected(it.path) {
			plan[it.path] = it
		}
	}
	return e, plan, nil
}

func (p *Prerenderer) selected(path string) bool {
	if len(p.cfg.globs) == 0 {
		return true
	}
	for _, g := range p.cfg.globs {
		if globMatch(g, path) {
			return true
		}
	}
	return false
}

// genLocked is the generation a snapshot of path must have been started in
// to be stored: the last Refresh or the last Invalidate of path.
func (p *Prerenderer) genLocked(path string) uint64 {
	return max(p.allAt, p.invalidated[path])
}

func (p *Prerenderer) reportErr(path string, err error) {
	if p.cfg.report != nil {
		p.cfg.report(path, err)
	}
}

// fork returns a copy of the engine for one render, sharing the routes and
// settings but nothing a render writes.
func (e *exporter) fork() *exporter {
	c := *e
	c.diags = &diagnostics{}
	c.pages = map[string]*page{}
	c.hostFiles = map[string][]byte{}
	c.notes, c.redirects, c.links, c.extra, c.notFound = nil, nil, nil, nil, nil
	return &c
}

// snapshotDropped are the response headers a snapshot does not keep:
// transport headers, ones the middleware sets per response, and per-request
// IDs.
var snapshotDropped = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Proxy-Connection": true, "Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	"Date": true, "Content-Length": true, "Etag": true, "Set-Cookie": true, "Vary": true,
	"Content-Encoding": true, "Accept-Ranges": true,
	"X-Request-Id": true, "Server-Timing": true, "Traceparent": true, "Tracestate": true,
}

func newSnapshot(pg *page) *snapshot {
	h := http.Header{}
	for k, v := range pg.res.header {
		if !snapshotDropped[http.CanonicalHeaderKey(k)] {
			h[http.CanonicalHeaderKey(k)] = slices.Clone(v)
		}
	}
	if pg.html {
		h.Del(headerCSP)
		h.Del(headerCSPReportOnly)
		if pg.csp.policy != "" {
			h.Set(pg.csp.headerName, pg.csp.policy)
		}
	}
	if h.Get("Cache-Control") == "" {
		h.Set("Cache-Control", defaultCacheControl)
	}
	vary := []string{}
	for _, v := range pg.res.header.Values("Vary") {
		for f := range strings.SplitSeq(v, ",") {
			if f = strings.TrimSpace(f); f != "" && !strings.EqualFold(f, "Accept-Encoding") {
				vary = append(vary, f)
			}
		}
	}
	h.Set("Vary", strings.Join(append(vary, "Accept-Encoding"), ", "))
	s := &snapshot{status: pg.res.status, header: h, body: pg.body, etag: strongETag(pg.body), renderedAt: time.Now()}
	if compressible(h.Get("Content-Type")) {
		s.br, s.gz = compress(pg.body)
	}
	return s
}

func strongETag(body []byte) string {
	sum := sha256.Sum256(body)
	return `"sha256-` + base64.StdEncoding.EncodeToString(sum[:]) + `"`
}

func compressible(ct string) bool {
	mt := mediaType(ct)
	switch {
	case strings.HasPrefix(mt, "text/"), strings.HasSuffix(mt, "+xml"), strings.HasSuffix(mt, "+json"):
		return true
	}
	switch mt {
	case "application/json", "application/javascript", "application/xml", "application/wasm":
		return true
	}
	return false
}

// compress returns the Brotli and gzip encodings of body, each only when it
// is smaller than body.
func compress(body []byte) (br, gz []byte) {
	var b bytes.Buffer
	bw := brotli.NewWriterLevel(&b, 9)
	_, _ = bw.Write(body)
	if bw.Close() == nil && b.Len() < len(body) {
		br = bytes.Clone(b.Bytes())
	}
	b.Reset()
	gw, _ := gzip.NewWriterLevel(&b, gzip.BestCompression)
	_, _ = gw.Write(body)
	if gw.Close() == nil && b.Len() < len(body) {
		gz = bytes.Clone(b.Bytes())
	}
	return br, gz
}

// serveSnapshot writes s: its headers replace any set earlier, a matching
// If-None-Match answers 304, and the body is the best encoding the client
// accepts.
func serveSnapshot(w http.ResponseWriter, r *http.Request, s *snapshot) {
	h := w.Header()
	for k, v := range s.header {
		h[k] = slices.Clone(v)
	}
	h.Set("Etag", s.etag)
	if etagMatches(r.Header.Get("If-None-Match"), s.etag) {
		h.Del("Content-Type")
		h.Del("Content-Length")
		w.WriteHeader(http.StatusNotModified)
		return
	}
	body := s.body
	switch enc := negotiate(r.Header.Values("Accept-Encoding"), s.br != nil, s.gz != nil); enc {
	case "br":
		body = s.br
		h.Set("Content-Encoding", enc)
	case "gzip":
		body = s.gz
		h.Set("Content-Encoding", enc)
	}
	h.Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(s.status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(body)
	}
}

// etagMatches applies If-None-Match's weak comparison.
func etagMatches(header, etag string) bool {
	if header == "" {
		return false
	}
	for t := range strings.SplitSeq(header, ",") {
		t = strings.TrimPrefix(strings.TrimSpace(t), "W/")
		if t == "*" || t == etag {
			return true
		}
	}
	return false
}

// negotiate picks br, then gzip, then identity, skipping codings the client
// lists with q=0.
func negotiate(accept []string, hasBr, hasGz bool) string {
	ok := map[string]bool{}
	for _, v := range accept {
		for part := range strings.SplitSeq(v, ",") {
			name, params, _ := strings.Cut(part, ";")
			name = strings.ToLower(strings.TrimSpace(name))
			q := 1.0
			for prm := range strings.SplitSeq(params, ";") {
				if k, val, found := strings.Cut(strings.TrimSpace(prm), "="); found && strings.EqualFold(k, "q") {
					if f, err := strconv.ParseFloat(strings.TrimSpace(val), 64); err == nil {
						q = f
					}
				}
			}
			ok[name] = q > 0
		}
	}
	switch {
	case hasBr && (ok["br"] || (ok["*"] && !hasKey(ok, "br"))):
		return "br"
	case hasGz && (ok["gzip"] || ok["x-gzip"] || (ok["*"] && !hasKey(ok, "gzip"))):
		return "gzip"
	}
	return ""
}

func hasKey(m map[string]bool, k string) bool {
	_, ok := m[k]
	return ok
}
