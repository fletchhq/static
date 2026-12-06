package static

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/fletchhq/fletch/ax"
)

const probePath = "/__fletch_static_404__"

type page struct {
	url    string
	route  *route
	source string
	res    response
	html   bool
	kind   string // "page", "file" or "404"
	facts  htmlFacts
	body   []byte
	csp    cspPage
	file   string

	backendForms bool
}

type link struct {
	from, target, frag string
}

type exporter struct {
	app     App
	handler http.Handler
	cfg     config
	opts    ExportOptions
	target  Target
	site    *url.URL
	hasURL  bool
	reqHost string
	host    string
	base    string
	timeout time.Duration
	workers int

	routes, mounts []*route
	diags          *diagnostics
	notes          []string

	pages     map[string]*page
	notFound  *page
	redirects []RedirectRule
	extra     []File // assets and public files
	extraSet  map[string]bool
	hostFiles map[string][]byte
	links     []link
	csp       string
	pagefind  string

	split        *splitState
	rewrites     []RedirectRule
	allRoutes    []*route
	shells       []shellRef
	forms        []formRef
	backendLinks []link
	rewritten    int
}

func (s *Site) newExporter(o ExportOptions) (*exporter, error) {
	e := &exporter{
		app: s.app, cfg: s.cfg, opts: o, target: o.Target,
		timeout: o.PageTimeout, workers: o.Workers, host: o.Host,
		diags: &diagnostics{}, pages: map[string]*page{}, hostFiles: map[string][]byte{},
	}
	if e.app == nil {
		return nil, errors.New("static: nil App")
	}
	e.handler = e.app.Handler()
	if e.target == nil {
		e.target = Cloudflare()
	}
	if o.VercelJSON {
		vt, ok := e.target.(vercelTarget)
		if !ok {
			return nil, fmt.Errorf("static: VercelJSON applies to the vercel target, not %s", e.target.Name())
		}
		vt.json = true
		e.target = vt
	}
	if o.CNAME != "" {
		if e.target.Name() != "github-pages" {
			return nil, fmt.Errorf("static: CNAME applies to the github-pages target, not %s", e.target.Name())
		}
		if !validCNAME(o.CNAME) {
			return nil, fmt.Errorf("static: CNAME %q must be a bare domain such as docs.example.com", o.CNAME)
		}
	}
	if o.Pagefind && !o.DryRun {
		p, err := exec.LookPath("pagefind")
		if err != nil {
			return nil, errors.New("static: Pagefind needs the pagefind binary on PATH; static.Search builds an index without it")
		}
		e.pagefind = p
	}
	if e.timeout <= 0 {
		e.timeout = 30 * time.Second
	}
	if e.workers <= 0 {
		e.workers = runtime.GOMAXPROCS(0)
	}
	raw := cmpOr(o.URL, s.cfg.url, os.Getenv("APP_URL"))
	e.hasURL = raw != ""
	if raw == "" {
		raw = "http://localhost"
		e.notes = append(e.notes, "no site URL (--url, static.URL or APP_URL): absolute URLs use http://localhost and no sitemap is generated")
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("static: site URL %q must be an absolute http(s) URL", raw)
	}
	urlBase := strings.TrimSuffix(u.Path, "/")
	e.site = &url.URL{Scheme: u.Scheme, Host: u.Host}
	e.reqHost = cmpOr(o.Host, u.Host)
	e.base = normalizeBase(cmpOr(o.Base, s.cfg.base, urlBase))
	for _, r := range s.cfg.redirects {
		if !strings.HasPrefix(r.From, "/") {
			return nil, fmt.Errorf("static: Redirect(%q): from must start with /", r.From)
		}
		if !isRedirect(r.Status) {
			return nil, fmt.Errorf("static: Redirect(%q): status %d is not 301, 302, 303, 307 or 308", r.From, r.Status)
		}
	}
	e.resolveSplit()
	return e, nil
}

func cmpOr(vals ...string) string {
	for _, v := range vals {
		if v != "" {
			return v
		}
	}
	return ""
}

func normalizeBase(b string) string {
	b = strings.Trim(b, "/")
	if b == "" {
		return ""
	}
	return "/" + b
}

// Export renders the site, checks it, and writes it into o.Out through the
// target, replacing the previous export only when everything succeeded. The
// Report is returned even when the export fails; an error diagnostic makes
// the error wrap ErrExport.
func (s *Site) Export(ctx context.Context, o ExportOptions) (*Report, error) {
	return s.export(ctx, o, true)
}

// export is Export; prove false skips the in-process proofs, for a backend
// that runs in another process and is verified over the network instead.
func (s *Site) export(ctx context.Context, o ExportOptions, prove bool) (*Report, error) {
	start := time.Now()
	e, err := s.newExporter(o)
	if err != nil {
		return nil, err
	}
	built, tm, err := e.build(ctx)
	if err != nil {
		return nil, err
	}
	if o.Verify {
		e2, _ := s.newExporter(o)
		second, _, err := e2.build(ctx)
		if err != nil {
			return nil, err
		}
		e.compare(built, second)
	}
	e.checkRewriteTargets()
	if e.split != nil {
		e.reportRewrites()
		if prove {
			e.prove(ctx)
		}
	}
	for _, c := range s.cfg.checks {
		e.diags.appendAll(c(ctx, built))
	}
	if o.VerifyBackend {
		if built.Split == nil {
			return nil, errors.New("static: VerifyBackend needs static.Backend or a Backend URL")
		}
		vr, err := VerifyBackend(ctx, VerifyOptions{Manifest: built.Split, RequireBuildMatch: o.RequireBuildMatch})
		if vr == nil {
			return nil, err
		}
		e.diags.appendAll(vr.Diagnostics)
	}

	out := cmpOr(o.Out, "dist")
	rep := e.report(built, out, tm)
	if rep.Failed() {
		rep.Timings.TotalMS = ms(since(start))
		return rep, fmt.Errorf("%w: %d error(s)", ErrExport, rep.errorCount())
	}
	if !o.DryRun {
		w := time.Now()
		if err := writeAtomic(ctx, out, e.target, built, e.runPagefind); err != nil {
			return rep, err
		}
		rep.Timings.WriteMS = ms(since(w))
	}
	rep.Timings.TotalMS = ms(since(start))
	return rep, nil
}

type timings struct {
	plan, render time.Duration
}

func (e *exporter) build(ctx context.Context) (*Built, timings, error) {
	var tm timings
	t0 := time.Now()
	if err := e.loadRoutes(); err != nil {
		return nil, tm, err
	}
	items, err := e.plan(ctx)
	if err != nil {
		return nil, tm, err
	}
	tm.plan = since(t0)

	t1 := time.Now()
	paths := make([]string, len(items))
	for i, it := range items {
		paths[i] = it.path
	}
	results := e.renderAll(ctx, paths, acceptFor)
	for _, it := range items {
		e.accept(it.path, it.route, it.source, results[it.path])
	}
	e.probe404(ctx)
	if err := e.collectAssets(); err != nil {
		return nil, tm, err
	}
	if err := e.collectPublic(); err != nil {
		return nil, tm, err
	}
	e.extraSet = make(map[string]bool, len(e.extra))
	for _, f := range e.extra {
		e.extraSet[f.Path] = true
	}
	if e.cfg.searchOn {
		e.extraSet[searchIndexFile] = true
		e.extraSet[searchClientFile] = true
	}
	e.crawl(ctx)
	e.checkFragments()
	tm.render = since(t1)

	e.postProcess()
	b := e.assemble()
	return b, tm, nil
}

func (e *exporter) accept(p string, r *route, source string, res response) {
	label := r.label()
	if res.err != nil {
		e.diags.add(diagSpec{code: CodeStatus, severity: ax.SeverityError, route: label, path: p, meta: res.meta,
			message: "GET " + p + ": " + res.err.Error(),
			hint:    "Exclude the route, or make it answer without streaming"})
		return
	}
	for _, c := range (&http.Response{Header: res.header}).Cookies() {
		e.diags.add(diagSpec{code: CodeSetCookie, severity: ax.SeverityError, route: label, path: p, meta: res.meta,
			message: "GET " + p + " sets cookie " + c.Name + "; a static host cannot send it",
			hint:    "Skip the cookie when static.Exporting(ctx) is true, or exclude the page"})
	}
	if e.split != nil && r != nil && r.info.Kind == "live" && (res.status == http.StatusUnauthorized || res.status == http.StatusForbidden || isRedirect(res.status)) {
		e.diags.add(diagSpec{code: CodeShellAuth, severity: ax.SeverityError, route: label, path: p, meta: res.meta,
			message: fmt.Sprintf("Live shell %s answered %d at export; its Mount needs a user or redirects", p, res.status),
			hint:    "Use static.LiveShell(" + quote(cmpOr(r.info.Name, r.info.Path)) + ", static.Empty) or check live.IsShell(ctx) in Mount"})
		return
	}
	if rd, ok := e.redirectFrom(p, res); ok {
		e.redirects = append(e.redirects, rd)
		return
	}
	if res.status < 200 || res.status > 299 {
		e.diags.add(diagSpec{code: CodeStatus, severity: ax.SeverityError, route: label, path: p, meta: res.meta,
			message: fmt.Sprintf("GET %s answered %d: %s", p, res.status, snippet(res.body)),
			hint:    "Fix the handler, or leave the path out with static.Exclude"})
		return
	}
	pg := &page{url: p, route: r, source: source, res: res, body: res.body, kind: "file"}
	ct := mediaType(res.header.Get("Content-Type"))
	if !hasExt(p) {
		if ct != "text/html" {
			e.diags.add(diagSpec{code: CodeContentType, severity: ax.SeverityWarning, route: label, path: p, meta: res.meta,
				message: fmt.Sprintf("GET %s answered %s with no file extension; it was not exported", p, cmpOr(ct, "no Content-Type")),
				hint:    "Serve it from a path with an extension"})
			return
		}
		pg.html, pg.kind = true, "page"
	} else if want, ok := extTypes[strings.ToLower(path.Ext(p))]; ok && ct != "" && !typeMatches(want, ct) {
		e.diags.add(diagSpec{code: CodeContentType, severity: ax.SeverityWarning, route: label, path: p, meta: res.meta,
			message: fmt.Sprintf("GET %s answered %s, but hosts serve %s as %s", p, ct, path.Ext(p), want),
			hint:    "Match the route's extension to its Content-Type"})
	}
	if cc := strings.ToLower(res.header.Get("Cache-Control")); strings.Contains(cc, "private") || strings.Contains(cc, "no-store") || varyCookie(res.header) {
		e.diags.add(diagSpec{code: CodePrivateCache, severity: ax.SeverityWarning, route: label, path: p, meta: res.meta,
			message: "GET " + p + " looks per-user (Cache-Control: " + res.header.Get("Cache-Control") + ", Vary: " + strings.Join(res.header.Values("Vary"), ", ") + ")",
			hint:    "A static file is the same for everyone; check the page does not depend on the session"})
	}
	e.scan(pg)
	e.pages[p] = pg
}

// extTypes are the media types static hosts send for common extensions.
// A fixed table keeps S015 independent of the machine's MIME database.
var extTypes = map[string]string{
	".html": "text/html", ".htm": "text/html", ".css": "text/css", ".js": "text/javascript",
	".mjs": "text/javascript", ".json": "application/json", ".xml": "application/xml",
	".txt": "text/plain", ".md": "text/markdown", ".svg": "image/svg+xml", ".png": "image/png",
	".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".gif": "image/gif", ".webp": "image/webp",
	".avif": "image/avif", ".ico": "image/x-icon", ".woff2": "font/woff2", ".pdf": "application/pdf",
	".webmanifest": "application/manifest+json",
}

// typeMatches reports whether a served type fits the host's type for the
// extension: same type, or the same family (any +xml for .xml, any +json for
// .json, either JavaScript type for .js).
func typeMatches(want, got string) bool {
	switch {
	case want == got:
		return true
	case want == "application/xml":
		return got == "text/xml" || strings.HasSuffix(got, "+xml")
	case want == "application/json":
		return strings.HasSuffix(got, "+json")
	case want == "text/javascript":
		return got == "application/javascript"
	case want == "image/x-icon":
		return got == "image/vnd.microsoft.icon"
	}
	return false
}

func varyCookie(h http.Header) bool {
	for _, v := range h.Values("Vary") {
		for f := range strings.SplitSeq(v, ",") {
			if strings.EqualFold(strings.TrimSpace(f), "cookie") {
				return true
			}
		}
	}
	return false
}

func mediaType(ct string) string {
	mt, _, err := mime.ParseMediaType(ct)
	if err != nil {
		return ""
	}
	return mt
}

func snippet(b []byte) string {
	if len(b) > 200 {
		b = b[:200]
	}
	return strings.TrimSpace(string(b))
}

// pageURL is the URL a browser shows for p under the slash policy, which is
// what relative references resolve against.
func (e *exporter) pageURL(p string, html bool) *url.URL {
	u := *e.site
	u.Path = p
	if html && p != "/" {
		u.Path = strings.TrimSuffix(p, "/")
		if e.cfg.slash == Always {
			u.Path += "/"
		}
	}
	return &u
}

func (e *exporter) scan(pg *page) {
	from := pg.url
	var refs []string
	switch {
	case pg.html:
		pg.facts = scanHTML(pg.body)
		refs = pg.facts.refs
		if pg.facts.live && e.split == nil {
			e.diags.add(diagSpec{code: CodeLive, severity: ax.SeverityError, route: pg.route.label(), path: from, meta: pg.res.meta,
				message: from + " renders a Live root (data-f-live), which needs a server",
				hint:    "Exclude the page, or render it without Live when static.Exporting(ctx) is true"})
		}
		if e.split != nil {
			e.checkShells(pg)
		}
		for _, action := range pg.facts.csrfForms {
			if e.split != nil {
				continue
			}
			if _, _, same := e.sameOrigin(e.pageURL(from, true), action); same {
				e.diags.add(diagSpec{code: CodeCSRF, severity: ax.SeverityError, route: pg.route.label(), path: from, meta: pg.res.meta,
					message: "form posting to " + cmpOr(action, from) + " carries a CSRF token; no server will accept it",
					hint:    "Post to a form service (Formspree and the like) or a separate API, or exclude the page"})
			}
		}
	case strings.HasSuffix(from, ".css"):
		refs = cssRefs(string(pg.body))
	case strings.HasSuffix(from, ".xml"):
		refs = e.xmlRefs(pg.body)
	}
	base := e.pageURL(from, pg.html)
	for _, ref := range refs {
		e.addLink(base, pg.url, ref)
	}
}

func (e *exporter) addLink(base *url.URL, from, ref string) {
	p, frag, ok := e.sameOrigin(base, ref)
	if !ok {
		return
	}
	if e.base != "" {
		if rest, ok := strings.CutPrefix(p, e.base); ok && (rest == "" || rest[0] == '/') {
			p = cmpOr(rest, "/")
		}
	}
	e.links = append(e.links, link{from: from, target: p, frag: frag})
}

func (e *exporter) xmlRefs(b []byte) []string {
	var out []string
	prefix := []byte(e.site.String() + "/")
	for i := 0; ; {
		j := bytes.Index(b[i:], prefix)
		if j < 0 {
			return out
		}
		start := i + j
		end := start
		for end < len(b) && !strings.ContainsRune("<\"' \t\r\n", rune(b[end])) {
			end++
		}
		out = append(out, string(b[start:end]))
		i = end
	}
}

func (e *exporter) probe404(ctx context.Context) {
	p := cmpOr(e.cfg.notFound, probePath)
	res := e.fetch(ctx, p, "text/html")
	fail := func(msg, hint string) {
		e.diags.add(diagSpec{code: CodeStatus, severity: ax.SeverityError, path: p, meta: res.meta, message: msg, hint: hint})
	}
	switch {
	case res.err != nil:
		fail("404 probe "+p+": "+res.err.Error(), "")
		return
	case e.cfg.notFound == "" && res.status == http.StatusOK:
		fail("404 probe "+p+" answered 200; a catch-all route serves every path",
			"Name the not-found page with static.NotFound(path)")
		return
	case res.status != http.StatusNotFound && !(e.cfg.notFound != "" && res.status == http.StatusOK):
		fail(fmt.Sprintf("404 probe %s answered %d: %s", p, res.status, snippet(res.body)),
			"Give the router an error page with router.WithErrorPage")
		return
	}
	for _, c := range (&http.Response{Header: res.header}).Cookies() {
		e.diags.add(diagSpec{code: CodeSetCookie, severity: ax.SeverityError, path: p, meta: res.meta,
			message: "the 404 page sets cookie " + c.Name + "; a static host cannot send it"})
	}
	pg := &page{url: "/404.html", res: res, body: res.body, html: true, kind: "404", file: "404.html"}
	e.scan(pg)
	e.notFound = pg
}

// crawl fetches every same-origin URL the export references but did not plan,
// until nothing new turns up.
func (e *exporter) crawl(ctx context.Context) {
	tried := map[string]bool{}
	done := 0
	for done < len(e.links) {
		pending := map[string]link{}
		for _, l := range e.links[done:] {
			if tried[l.target] || e.resolves(l.target) {
				continue
			}
			tried[l.target] = true
			if e.split.dynamic(l.target) {
				e.backendLinks = append(e.backendLinks, l)
				continue
			}
			if e.excluded(l.target) {
				e.diags.add(diagSpec{code: CodeNotPublic, severity: ax.SeverityError, path: l.from,
					message: l.from + " links to " + l.target + ", which static.Exclude leaves out",
					hint:    "Remove the link, or stop excluding the page"})
				continue
			}
			r := e.routeFor(l.target)
			if r != nil && r.info.Kind == "live" && e.split == nil {
				e.diags.add(diagSpec{code: CodeLive, severity: ax.SeverityError, route: r.label(), path: l.from,
					message: l.from + " links to Live route " + l.target + ", which needs a server",
					hint:    liveHint(r)})
				continue
			}
			if r != nil && !r.public() {
				hint := "Link only to public pages from a static site"
				if e.split != nil {
					hint = dynamicHint(l.target)
				}
				e.diags.add(diagSpec{code: CodeNotPublic, severity: ax.SeverityError, route: r.label(), path: l.from,
					message: l.from + " links to " + l.target + ", which runs " + r.info.Authorize.Method,
					hint:    hint})
				continue
			}
			pending[l.target] = l
		}
		done = len(e.links)
		if len(pending) == 0 {
			break
		}
		targets := sortedKeys(pending)
		results := e.renderAll(ctx, targets, acceptFor)
		for _, t := range targets {
			res := results[t]
			l := pending[t]
			if res.err == nil && (isRedirect(res.status) || (res.status >= 200 && res.status < 300)) {
				e.accept(t, e.routeFor(t), sourceCrawl, res)
				continue
			}
			msg := fmt.Sprintf("broken link to %s (GET answered %d)", t, res.status)
			if res.err != nil {
				msg = "broken link to " + t + ": " + res.err.Error()
			}
			e.diags.add(diagSpec{code: CodeBrokenLink, severity: ax.SeverityError, path: l.from, meta: e.metaOf(l.from),
				message: msg, hint: "Fix the URL, add the page, or list it with static.Page"})
		}
	}
}

func (e *exporter) metaOf(p string) pageMeta {
	if pg, ok := e.pages[p]; ok {
		return pg.res.meta
	}
	return pageMeta{}
}

// lookupPage finds an exported page or file for a link target, trying both
// slash forms and the .html file name.
func (e *exporter) lookupPage(p string) *page {
	if pg, ok := e.pages[p]; ok {
		return pg
	}
	t := strings.TrimSuffix(p, "/")
	if pg, ok := e.pages[t]; ok && t != "" {
		return pg
	}
	if pg, ok := e.pages[t+"/"]; ok {
		return pg
	}
	if s, ok := strings.CutSuffix(t, ".html"); ok {
		if s, ok := strings.CutSuffix(s, "/index"); ok {
			return e.pages[cmpOr(s, "/")]
		}
		return e.pages[s]
	}
	return nil
}

func (e *exporter) resolves(p string) bool {
	if e.lookupPage(p) != nil {
		return true
	}
	t := strings.TrimPrefix(strings.TrimSuffix(p, "/"), "/")
	if e.extraSet[t] || e.extraSet[t+".html"] || e.extraSet[path.Join(t, "index.html")] {
		return true
	}
	for _, r := range e.rewrites {
		if globMatch(r.From, p) || r.From == p {
			return true
		}
	}
	for _, r := range e.allRedirects() {
		if r.From == p {
			return true
		}
		if alt, ok := altSlash(r.From); ok && alt == p {
			return true
		}
		if pre, ok := strings.CutSuffix(r.From, "*"); ok && strings.HasPrefix(p, pre) {
			return true
		}
	}
	return false
}

func (e *exporter) allRedirects() []RedirectRule {
	return append(slices.Clone(e.cfg.redirects), e.redirects...)
}

func (e *exporter) checkFragments() {
	for _, l := range e.links {
		if l.frag == "" || l.frag == "top" {
			continue
		}
		target := e.lookupPage(l.target)
		if target == nil || !target.html {
			continue
		}
		if !target.facts.ids[l.frag] {
			e.diags.add(diagSpec{code: CodeBrokenLink, severity: ax.SeverityError, path: l.from, meta: e.metaOf(l.from),
				message: fmt.Sprintf("link to %s#%s: %s has no element with id %q", l.target, l.frag, l.target, l.frag),
				hint:    "Fix the fragment, or add the id to the target page"})
		}
	}
}

func (e *exporter) postProcess() {
	for _, pg := range e.htmlPages() {
		if e.split != nil {
			pg.body = e.rewriteForBackend(pg)
		}
		body := pg.body
		if e.base != "" {
			for _, lit := range pg.facts.jsPaths {
				e.diags.add(diagSpec{code: CodeBaseLiteral, severity: ax.SeverityWarning, route: pg.route.label(), path: pg.url, meta: pg.res.meta,
					message: "inline script holds root-relative URL " + lit + ", which the base path rewrite cannot reach",
					hint:    "Build the URL with static.BasePath(ctx)"})
			}
			body = rebaseHTML(e.base, body)
		}
		var issues []cspIssue
		pg.csp, issues = rewriteCSP(body, pg.res.header, e.site, e.cfg.cspStrict)
		pg.body = pg.csp.body
		if e.split != nil {
			issues = append(issues, e.splitCSP(pg)...)
		}
		for _, is := range issues {
			e.diags.add(diagSpec{code: is.code, severity: is.severity, route: pg.route.label(), path: pg.url, meta: pg.res.meta,
				message: is.message, hint: is.hint})
		}
	}
	if e.base != "" {
		for _, pg := range e.pages {
			if strings.HasSuffix(pg.url, ".css") {
				pg.body = []byte(rebaseCSS(e.base, string(pg.body)))
			}
		}
		for i, f := range e.extra {
			if strings.HasSuffix(f.Path, ".css") {
				e.extra[i].Data = []byte(rebaseCSS(e.base, string(f.Data)))
			}
		}
	}
}

// htmlPages lists the HTML pages, 404 last, in URL order.
func (e *exporter) htmlPages() []*page {
	var out []*page
	for _, k := range sortedKeys(e.pages) {
		if e.pages[k].html {
			out = append(out, e.pages[k])
		}
	}
	if e.notFound != nil {
		out = append(out, e.notFound)
	}
	return out
}

func outputFile(p string, html bool, slash SlashPolicy) string {
	if p == "/" {
		return "index.html"
	}
	t := strings.Trim(p, "/")
	if !html {
		return t
	}
	if slash == Always {
		return t + "/index.html"
	}
	return t + ".html"
}

func (e *exporter) canonicalURL(p string) string { return e.pageURL(p, true).Path }

func (e *exporter) assemble() *Built {
	b := &Built{URL: e.site.String(), Base: e.base, Slash: e.cfg.slash, HostFiles: e.hostFiles}
	for _, k := range sortedKeys(e.pages) {
		pg := e.pages[k]
		pg.file = outputFile(pg.url, pg.html, e.cfg.slash)
		u := pg.url
		if pg.html {
			u = e.canonicalURL(pg.url)
		}
		b.Files = append(b.Files, File{Path: pg.file, URL: u, ContentType: pg.res.header.Get("Content-Type"), Kind: pg.kind, Route: pg.route.label(), Data: pg.body})
	}
	if e.notFound != nil {
		b.Files = append(b.Files, File{Path: "404.html", URL: "/404", ContentType: "text/html; charset=utf-8", Kind: "404", Data: e.notFound.body})
	}
	b.Files = append(b.Files, e.extra...)

	e.addGenerated(b)
	e.addSearch(b)
	b.Redirects = e.finalRedirects()
	if e.target.Limits().RedirectPages {
		e.addRedirectStubs(b)
	}
	if e.target.Name() == "github-pages" {
		b.CNAME = ghCNAME(e.opts.CNAME, e.site.String(), e.hasURL)
	}
	b.Rewrites = e.rewrites
	e.addManifest(b)
	e.checkCollisions(b)
	b.Headers = e.headerRules(b)
	e.checkLimits(b)
	slices.SortFunc(b.Files, func(x, y File) int { return strings.Compare(x.Path, y.Path) })
	return b
}

func (e *exporter) finalRedirects() []RedirectRule {
	var out []RedirectRule
	seen := map[string]bool{}
	captured := slices.Clone(e.redirects)
	slices.SortFunc(captured, func(a, b RedirectRule) int { return strings.Compare(a.From, b.From) })
	for _, r := range append(slices.Clone(e.cfg.redirects), captured...) {
		if seen[r.From] {
			continue
		}
		seen[r.From] = true
		out = append(out, r)
	}
	return out
}

func (e *exporter) checkCollisions(b *Built) {
	files := map[string]File{}
	dirs := map[string]string{}
	for _, f := range b.Files {
		key := strings.ToLower(f.Path)
		if prev, ok := files[key]; ok {
			e.diags.add(diagSpec{code: CodePathCollision, severity: ax.SeverityError, path: f.URL, route: f.Route,
				message: fmt.Sprintf("%s and %s both write %s", cmpOr(prev.URL, "/"+prev.Path), cmpOr(f.URL, "/"+f.Path), f.Path),
				hint:    "Rename one of the routes, or Exclude one; case-insensitive file systems see these as the same file"})
			continue
		}
		files[key] = f
		for d := path.Dir(f.Path); d != "."; d = path.Dir(d) {
			dirs[strings.ToLower(d)] = f.Path
		}
	}
	for key, f := range files {
		if other, ok := dirs[key]; ok {
			e.diags.add(diagSpec{code: CodePathCollision, severity: ax.SeverityError, path: f.URL, route: f.Route,
				message: fmt.Sprintf("%s is a file, but %s needs it to be a directory", f.Path, other),
				hint:    "Give one of the two URLs a different path"})
		}
	}
}

// writeAtomic writes the export into a fresh sibling directory, runs post on
// it when post is not nil, and renames it over out, so a failure leaves the
// previous export in place.
func writeAtomic(ctx context.Context, out string, t Target, b *Built, post func(ctx context.Context, dir string) error) error {
	out = filepath.Clean(out)
	if err := os.MkdirAll(filepath.Dir(out), 0o755); err != nil {
		return err
	}
	tmp := out + ".tmp-" + randHex()
	if err := os.Mkdir(tmp, 0o755); err != nil {
		return err
	}
	root, err := os.OpenRoot(tmp)
	if err != nil {
		os.RemoveAll(tmp)
		return err
	}
	err = t.Write(ctx, b, root)
	if cerr := root.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		os.RemoveAll(tmp)
		return fmt.Errorf("static: target %s: %w", t.Name(), err)
	}
	if post != nil {
		if err := post(ctx, filepath.Join(tmp, filepath.FromSlash(siteRoot(t)))); err != nil {
			os.RemoveAll(tmp)
			return err
		}
	}
	old := ""
	if _, err := os.Stat(out); err == nil {
		old = out + ".old-" + randHex()
		if err := os.Rename(out, old); err != nil {
			os.RemoveAll(tmp)
			return err
		}
	}
	if err := os.Rename(tmp, out); err != nil {
		os.RemoveAll(tmp)
		if old != "" {
			if rerr := os.Rename(old, out); rerr != nil {
				return fmt.Errorf("%w (the previous export is at %s)", err, old)
			}
		}
		return err
	}
	if old != "" {
		os.RemoveAll(old)
	}
	return nil
}

func randHex() string {
	b := make([]byte, 6)
	rand.Read(b)
	return hex.EncodeToString(b)
}

func (e *exporter) compare(a, b *Built) {
	other := map[string][]byte{}
	for _, f := range b.Files {
		other[f.Path] = f.Data
	}
	for _, f := range a.Files {
		d, ok := other[f.Path]
		if ok && bytes.Equal(d, f.Data) {
			continue
		}
		msg := f.Path + " is missing from the second render"
		if ok {
			msg = f.Path + " differs between two renders: " + firstDiff(f.Data, d)
		}
		e.diags.add(diagSpec{code: CodeNondeterministic, severity: ax.SeverityWarning, path: f.URL, route: f.Route,
			message: msg, hint: "Remove time.Now, random IDs or map order from the page, or inject a fixed clock"})
	}
}

func firstDiff(a, b []byte) string {
	la, lb := bytes.Split(a, []byte("\n")), bytes.Split(b, []byte("\n"))
	for i := range max(len(la), len(lb)) {
		var x, y []byte
		if i < len(la) {
			x = la[i]
		}
		if i < len(lb) {
			y = lb[i]
		}
		if !bytes.Equal(x, y) {
			return fmt.Sprintf("line %d: %q vs %q", i+1, snippet(x), snippet(y))
		}
	}
	return "lengths differ"
}
