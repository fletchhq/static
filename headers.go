package static

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"net/http"
	"slices"
	"strings"

	"github.com/fletchhq/fletch/ax"
)

const immutable = "public, max-age=31536000, immutable"

// droppedHeaders never become header rules: transport and per-response
// headers, ones the host sets itself, and per-request IDs that would make the
// output differ on every export.
var droppedHeaders = map[string]bool{
	"Connection": true, "Keep-Alive": true, "Proxy-Authenticate": true, "Proxy-Authorization": true,
	"Proxy-Connection": true, "Te": true, "Trailer": true, "Transfer-Encoding": true, "Upgrade": true,
	"Date": true, "Content-Length": true, "Etag": true, "Set-Cookie": true, "Vary": true,
	"Content-Type": true, "Content-Encoding": true, "Last-Modified": true, "Location": true, "Accept-Ranges": true,
	headerCSP: true, headerCSPReportOnly: true,
	"X-Request-Id": true, "Server-Timing": true, "Traceparent": true, "Tracestate": true,
}

func keptHeaders(h http.Header) []Header {
	var out []Header
	for _, name := range sortedKeys(h) {
		if droppedHeaders[http.CanonicalHeaderKey(name)] {
			continue
		}
		for _, v := range h[name] {
			out = append(out, Header{Name: http.CanonicalHeaderKey(name), Value: v})
		}
	}
	return out
}

// CSP emission strategies, recorded in the Report.
const (
	CSPNone    = "none"
	CSPGlobal  = "global"
	CSPPerPath = "per-path"
	CSPMeta    = "meta"
)

type ruleSet struct {
	global []Header
	paths  map[string][]Header
}

func (rs *ruleSet) add(p string, h Header) {
	if p == "/*" {
		rs.global = append(rs.global, h)
		return
	}
	rs.paths[p] = append(rs.paths[p], h)
}

func (rs *ruleSet) rules() []HeaderRule {
	var out []HeaderRule
	if len(rs.global) > 0 {
		out = append(out, HeaderRule{Path: "/*", Headers: sortHeaders(rs.global)})
	}
	keys := sortedKeys(rs.paths)
	slices.SortStableFunc(keys, func(a, b string) int {
		return cmp.Compare(boolInt(!strings.HasSuffix(a, "*")), boolInt(!strings.HasSuffix(b, "*")))
	})
	for _, k := range keys {
		out = append(out, HeaderRule{Path: k, Headers: sortHeaders(rs.paths[k])})
	}
	return out
}

func boolInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func sortHeaders(hs []Header) []Header {
	hs = slices.Clone(hs)
	slices.SortStableFunc(hs, func(a, b Header) int { return cmp.Compare(a.Name, b.Name) })
	return hs
}

// hoist moves headers present with the same value on every source to /*
// and keeps the rest per path.
func hoist(rs *ruleSet, srcs map[string][]Header) {
	keys := sortedKeys(srcs)
	if len(keys) == 0 {
		return
	}
	var common []Header
	for _, h := range srcs[keys[0]] {
		all := true
		for _, k := range keys[1:] {
			all = all && slices.Contains(srcs[k], h)
		}
		if all && !slices.Contains(common, h) {
			common = append(common, h)
		}
	}
	for _, h := range common {
		rs.add("/*", h)
	}
	for _, k := range keys {
		for _, h := range srcs[k] {
			if !slices.Contains(common, h) {
				rs.add(k, h)
			}
		}
	}
}

func (e *exporter) headerRules(b *Built) []HeaderRule {
	lim := e.target.Limits()
	srcs := map[string][]Header{}
	for _, k := range sortedKeys(e.pages) {
		pg := e.pages[k]
		u := pg.url
		if pg.html {
			u = e.canonicalURL(pg.url)
		}
		srcs[u] = keptHeaders(pg.res.header)
	}

	base := func() *ruleSet {
		rs := &ruleSet{paths: map[string][]Header{}}
		hoist(rs, srcs)
		if e.opts.NoIndex {
			rs.add("/*", Header{Name: "X-Robots-Tag", Value: "noindex"})
		}
		for _, f := range b.Files {
			if f.Kind == "asset" {
				rs.add("/assets/*", Header{Name: "Cache-Control", Value: immutable})
				break
			}
		}
		return rs
	}

	// The 404 page is served at any path, so it does not vote on the
	// strategy; under a global policy its sources are merged in instead.
	var pages []*page
	anyPolicy := false
	for _, pg := range e.htmlPages() {
		anyPolicy = anyPolicy || pg.csp.policy != ""
		if pg.kind != "404" {
			pages = append(pages, pg)
		}
	}
	same := len(pages) > 0
	for _, pg := range pages {
		same = same && pg.csp.headerName == pages[0].csp.headerName && pg.csp.policy == pages[0].csp.policy
	}
	if same && pages[0].csp.policy == "" {
		same = false
	}

	rs := base()
	switch {
	case !anyPolicy:
		e.csp = CSPNone
	case !lim.Headers:
		e.csp = CSPMeta
	case same:
		e.csp = CSPGlobal
		pol := pages[0].csp.policy
		if nf := e.notFound; nf != nil && nf.csp.policy != "" && nf.csp.headerName == pages[0].csp.headerName {
			pol = unionPolicy(pol, nf.csp.policy)
		}
		rs.add("/*", Header{Name: pages[0].csp.headerName, Value: pol})
	default:
		e.csp = CSPPerPath
		for _, pg := range pages {
			if pg.csp.policy == "" || pg.kind == "404" {
				continue
			}
			rs.add(e.canonicalURL(pg.url), Header{Name: pg.csp.headerName, Value: pg.csp.policy})
		}
		if !e.fits(rs.rules(), lim) {
			e.csp = CSPMeta
			rs = base()
		}
	}
	if e.csp == CSPMeta || e.csp == CSPPerPath {
		e.metaCSP(b, rs, lim)
	}

	rules := rs.rules()
	if !lim.Headers && len(rules) > 0 {
		var names []string
		for _, r := range rules {
			for _, h := range r.Headers {
				if !slices.Contains(names, h.Name) {
					names = append(names, h.Name)
				}
			}
		}
		slices.Sort(names)
		e.diags.add(diagSpec{code: CodeHeaderLost, severity: ax.SeverityInfo,
			message: fmt.Sprintf("target %s cannot set response headers; %s are listed in the report only", e.target.Name(), strings.Join(names, ", ")),
			hint:    "Configure them on the server in front of the files"})
	}
	return rules
}

// metaCSP moves each page's policy into a <meta> tag where no header rule
// carries it. Directives a meta policy cannot hold stay in a header.
func (e *exporter) metaCSP(b *Built, rs *ruleSet, lim Limits) {
	rests := map[string][]Header{}
	for _, pg := range e.htmlPages() {
		if pg.csp.policy == "" {
			continue
		}
		u := e.canonicalURL(pg.url)
		if e.csp == CSPPerPath && pg.kind != "404" {
			continue
		}
		if pg.csp.headerName == headerCSPReportOnly {
			if lim.Headers && pg.kind != "404" {
				rs.add(u, Header{Name: headerCSPReportOnly, Value: pg.csp.policy})
			} else {
				e.diags.add(diagSpec{code: CodeHeaderLost, severity: ax.SeverityInfo,
					message: "a report-only CSP cannot be delivered by <meta>; pages without a header rule lose it"})
			}
			continue
		}
		meta, rest := splitForMeta(pg.csp.policy)
		pg.body = insertMetaCSP(pg.body, meta)
		if f, ok := b.File(pg.file); ok {
			f.Data = pg.body
		}
		if rest == "" {
			continue
		}
		if lim.Headers && pg.kind != "404" {
			rests[u] = []Header{{Name: headerCSP, Value: rest}}
		} else {
			e.diags.add(diagSpec{code: CodeHeaderLost, severity: ax.SeverityInfo,
				message: "CSP directives " + rest + " need a header; pages whose policy is in <meta> (including 404.html) lose them"})
		}
	}
	hoist(rs, rests)
}

// unionPolicy adds every source of b missing from a, directive by
// directive, so one header policy allows what either page needs.
func unionPolicy(a, b string) string {
	pa := parsePolicy(a)
	for _, d := range parsePolicy(b) {
		da := pa.get(d.name)
		if da == nil {
			continue
		}
		for _, v := range d.values {
			if !da.hasValue(v) && v != "'none'" {
				da.values = append(da.values, v)
			}
		}
		if len(da.values) > 1 {
			da.values = slices.DeleteFunc(da.values, func(v string) bool { return v == "'none'" })
		}
	}
	return pa.String()
}

func (e *exporter) fits(rules []HeaderRule, lim Limits) bool {
	if lim.MaxTotalRules > 0 && len(rules)+len(e.finalRedirects()) > lim.MaxTotalRules {
		return false
	}
	if lim.MaxHeaderRules > 0 && len(rules)+e.publicHeaderRules() > lim.MaxHeaderRules {
		return false
	}
	for _, r := range rules {
		for _, h := range r.Headers {
			if lim.MaxHeaderLine > 0 && len(h.Name)+2+len(h.Value) > lim.MaxHeaderLine {
				return false
			}
		}
	}
	return true
}

func (e *exporter) publicHeaderRules() int {
	return len(parseHeaderBlocks(e.hostFiles["_headers"]))
}

type headerBlock struct {
	path    string
	headers []Header
}

func parseHeaderBlocks(b []byte) []headerBlock {
	var out []headerBlock
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		line := sc.Text()
		t := strings.TrimSpace(line)
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if line[0] != ' ' && line[0] != '\t' {
			out = append(out, headerBlock{path: t})
			continue
		}
		if len(out) == 0 {
			continue
		}
		if name, ok := strings.CutPrefix(t, "!"); ok {
			out[len(out)-1].headers = append(out[len(out)-1].headers,
				Header{Name: "! " + http.CanonicalHeaderKey(strings.TrimSpace(name))})
			continue
		}
		name, val, ok := strings.Cut(t, ":")
		if !ok {
			continue
		}
		out[len(out)-1].headers = append(out[len(out)-1].headers,
			Header{Name: http.CanonicalHeaderKey(strings.TrimSpace(name)), Value: strings.TrimSpace(val)})
	}
	return out
}

func parseRedirectLines(b []byte) [][]string {
	var out [][]string
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		t := strings.TrimSpace(sc.Text())
		if t == "" || strings.HasPrefix(t, "#") {
			continue
		}
		if f := strings.Fields(t); len(f) >= 2 {
			out = append(out, f)
		}
	}
	return out
}

func dynamicRule(from string) bool { return strings.Contains(from, "*") || strings.Contains(from, ":") }

// ruleCounter is a target whose rules share one budget, such as Vercel's
// routes.
type ruleCounter interface{ ruleCount(b *Built) int }

// hasRuleFiles reports whether the target reads _redirects and _headers, so
// public/ copies of them are merged rather than served.
func hasRuleFiles(t Target) bool {
	switch t.(type) {
	case cloudflareTarget, netlifyTarget:
		return true
	}
	return false
}

func (e *exporter) checkLimits(b *Built) {
	lim := e.target.Limits()
	limit := func(msg string) {
		e.diags.add(diagSpec{code: CodeHostLimit, severity: ax.SeverityError, message: msg,
			hint: "Collapse rules with a splat, or move redirects into the app"})
	}
	if rc, ok := e.target.(ruleCounter); ok && lim.MaxTotalRules > 0 {
		if n := rc.ruleCount(b); n > lim.MaxTotalRules {
			limit(fmt.Sprintf("%d routes; %s allows %d per deployment", n, e.target.Name(), lim.MaxTotalRules))
		}
	}
	switch {
	case hasRuleFiles(e.target):
		e.checkRuleFiles(b, lim, limit)
	case !lim.Redirects && !lim.RedirectPages && len(b.Redirects) > 0:
		e.notes = append(e.notes, fmt.Sprintf("target %s has no redirect rules; %d redirects are listed in the report", e.target.Name(), len(b.Redirects)))
	}
}

func (e *exporter) checkRuleFiles(b *Built, lim Limits, limit func(string)) {
	conflict := func(msg string) {
		e.diags.add(diagSpec{code: CodeHostLimit, severity: ax.SeverityWarning, message: msg,
			hint: "The generated rule comes first and wins; remove the one in public/ to silence this"})
	}

	lines := cfRedirectLines(b)
	gen := map[string]string{}
	var static, dynamic int
	for _, l := range lines {
		f := strings.Fields(l)
		gen[f[0]] = strings.Join(f[1:], " ")
		if dynamicRule(f[0]) {
			dynamic++
		} else {
			static++
		}
		if lim.MaxRedirectLine > 0 && len(l) > lim.MaxRedirectLine {
			limit(fmt.Sprintf("redirect line for %s is %d characters; %s allows %d", f[0], len(l), e.target.Name(), lim.MaxRedirectLine))
		}
	}
	for _, f := range parseRedirectLines(b.HostFiles["_redirects"]) {
		if dynamicRule(f[0]) {
			dynamic++
		} else {
			static++
		}
		if g, ok := gen[f[0]]; ok && g != strings.Join(f[1:], " ") && lim.Redirects {
			conflict("public/_redirects sends " + f[0] + " to " + strings.Join(f[1:], " ") + ", but the export sends it to " + g)
		}
	}
	if lim.Redirects {
		if lim.MaxStaticRedirects > 0 && static > lim.MaxStaticRedirects {
			limit(fmt.Sprintf("%d static redirects; %s allows %d", static, e.target.Name(), lim.MaxStaticRedirects))
		}
		if lim.MaxDynamicRedirects > 0 && dynamic > lim.MaxDynamicRedirects {
			limit(fmt.Sprintf("%d dynamic redirects; %s allows %d", dynamic, e.target.Name(), lim.MaxDynamicRedirects))
		}
	}

	if !lim.Headers {
		return
	}
	pub := parseHeaderBlocks(b.HostFiles["_headers"])
	if lim.MaxHeaderRules > 0 && len(b.Headers)+len(pub) > lim.MaxHeaderRules {
		limit(fmt.Sprintf("%d header rules; %s allows %d", len(b.Headers)+len(pub), e.target.Name(), lim.MaxHeaderRules))
	}
	for _, r := range b.Headers {
		for _, h := range r.Headers {
			if lim.MaxHeaderLine > 0 && len(h.Name)+2+len(h.Value) > lim.MaxHeaderLine {
				limit(fmt.Sprintf("header %s on %s is %d characters; %s allows %d", h.Name, r.Path, len(h.Name)+2+len(h.Value), e.target.Name(), lim.MaxHeaderLine))
			}
		}
		for _, blk := range pub {
			if blk.path != r.Path {
				continue
			}
			for _, ph := range blk.headers {
				for _, h := range r.Headers {
					if h.Name == ph.Name && h.Value != ph.Value {
						conflict("public/_headers sets " + h.Name + " on " + r.Path + " to " + ph.Value + ", but the export sets " + h.Value)
					}
				}
			}
		}
	}
}
