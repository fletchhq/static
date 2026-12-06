package static

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"

	"github.com/fletchhq/fletch/ax"
	"golang.org/x/net/html"
)

type shellRef struct {
	page  *page
	route *route
	root  liveRoot
	path  string // the Live route path the endpoint names
}

type formRef struct {
	page, path string
}

// checkShells records the Live roots of a page exported under a backend.
// A root with a session id or CSRF token was rendered for one visitor, and
// would ship that visitor's state to everyone.
func (e *exporter) checkShells(pg *page) {
	for _, root := range pg.facts.roots {
		leak := func(what string) {
			e.diags.add(diagSpec{code: CodeShellLeak, severity: ax.SeverityError, route: pg.route.label(), path: pg.url, meta: pg.res.meta,
				message: pg.url + " has a Live root with " + what + "; the backend rendered a session page instead of a shell",
				hint:    "Mount the page with fletch.MountLive on a Fletch version with split-deploy support, and do not copy the session into the page"})
		}
		switch {
		case root.sid != "":
			leak("a session id (data-f-sid)")
			continue
		case root.csrf:
			leak("a CSRF token (data-f-csrf)")
			continue
		case root.endpoint == "":
			leak("no endpoint (data-f-endpoint)")
			continue
		}
		p := root.endpoint
		if i := strings.Index(p, LivePrefix); i >= 0 {
			p = p[i+len(LivePrefix):]
		}
		e.shells = append(e.shells, shellRef{page: pg, route: pg.route, root: root, path: p})
	}
}

// backendRoute finds a route serving method at p, any kind.
func (e *exporter) backendRoute(method, p string) *route {
	for _, r := range e.allRoutes {
		if r.info.Method != method && r.info.Kind != "mount" {
			continue
		}
		if r.info.Kind == "mount" && strings.HasPrefix(p, r.info.Path) {
			return r
		}
		if r.info.Path == p || (r.pat.hasParams() && r.pat.match(p)) {
			return r
		}
	}
	return nil
}

// rewriteForBackend points the page's backend-bound links and forms at the
// backend, and drops CSRF fields from forms posting there, since a token
// rendered at export would be stale for every visitor. Every other byte is
// kept.
func (e *exporter) rewriteForBackend(pg *page) []byte {
	base := e.pageURL(pg.url, true)
	var buf bytes.Buffer
	var form struct{ open, post, backend, same bool }
	z := html.NewTokenizer(bytes.NewReader(pg.body))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return buf.Bytes()
		}
		raw := z.Raw()
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			name := tagName(raw)
			attrs := rawAttrs(raw)
			switch name {
			case "form":
				method, _ := attrVal(attrs, "method")
				action, hasAction := attrVal(attrs, "action")
				post := strings.EqualFold(method, "post")
				form.open, form.post = tt == html.StartTagToken, post
				p, abs, backend, same := e.backendTarget(base, action, post)
				form.backend, form.same = backend, same
				if backend && post {
					e.forms = append(e.forms, formRef{page: pg.url, path: p})
				}
				if abs != "" {
					pg.backendForms = true
					raw = setAttr(raw, attrs, "action", abs, hasAction)
					e.rewritten++
				}
			case "input":
				typ, _ := attrVal(attrs, "type")
				n, _ := attrVal(attrs, "name")
				if form.open && form.post && strings.EqualFold(typ, "hidden") && csrfFields[n] {
					if form.backend {
						continue
					}
					if form.same {
						e.diags.add(diagSpec{code: CodeCSRF, severity: ax.SeverityError, route: pg.route.label(), path: pg.url, meta: pg.res.meta,
							message: "form on " + pg.url + " carries a CSRF token, but no backend route answers its POST",
							hint:    "Post to a route the backend serves, or declare it with static.Dynamic"})
					}
				}
			case "a", "area":
				if href, ok := attrVal(attrs, "href"); ok {
					if _, abs, _, _ := e.backendTarget(base, href, false); abs != "" {
						raw = setAttr(raw, attrs, "href", abs, true)
						e.rewritten++
					}
				}
			}
		case html.EndTagToken:
			if n, _ := z.TagName(); string(n) == "form" {
				form.open = false
			}
		}
		buf.Write(raw)
	}
}

// backendTarget resolves ref on the page. backend reports a backend-owned
// target: a Dynamic path, or a POST to a backend route. abs is the URL to
// write instead of ref when the browser must leave the site for it.
func (e *exporter) backendTarget(base *url.URL, ref string, post bool) (p, abs string, backend, same bool) {
	t, err := base.Parse(ref)
	if err != nil || (t.Host != e.site.Host && t.Host != e.reqHost) {
		return "", "", false, false
	}
	p, same = t.Path, true
	backend = e.split.dynamic(p) || (post && e.backendRoute(http.MethodPost, p) != nil)
	if !backend || e.split.proxiedPath(p) {
		return p, "", backend, same
	}
	abs = e.split.backendOrigin() + t.EscapedPath()
	if t.RawQuery != "" {
		abs += "?" + t.RawQuery
	}
	if t.Fragment != "" {
		abs += "#" + t.EscapedFragment()
	}
	return p, abs, backend, same
}

// setAttr replaces the value of attribute name in a raw start tag, or adds
// it before the tag's end when the tag has none.
func setAttr(raw []byte, attrs []rawAttr, name, val string, has bool) []byte {
	esc := html.EscapeString(val)
	for _, a := range attrs {
		if a.name != name || !has {
			continue
		}
		var b bytes.Buffer
		if a.valStart < 0 {
			b.Write(raw[:a.end])
			b.WriteString(`="` + esc + `"`)
			b.Write(raw[a.end:])
			return b.Bytes()
		}
		b.Write(raw[:a.valStart])
		b.WriteString(esc)
		b.Write(raw[a.valEnd:])
		return b.Bytes()
	}
	end := len(raw) - 1
	if end > 0 && raw[end-1] == '/' {
		end--
	}
	var b bytes.Buffer
	b.Write(raw[:end])
	b.WriteString(` ` + name + `="` + esc + `"`)
	b.Write(raw[end:])
	return b.Bytes()
}

// splitCSP adds the sources a shell or a rewritten form needs to the
// page's policy: connect-src for Live, form-action for the backend. Under
// CSPStrict a missing source is an error instead.
func (e *exporter) splitCSP(pg *page) []cspIssue {
	if pg.csp.policy == "" {
		return nil
	}
	pol := parsePolicy(pg.csp.policy)
	var issues []cspIssue
	add := func(name string, fallback bool, sources []string, why string) {
		d := pol.get(name)
		if d == nil {
			def := pol.get("default-src")
			if !fallback || def == nil {
				return
			}
			pol = append(pol, directive{name: name, values: slices.Clone(def.values)})
			d = &pol[len(pol)-1]
		}
		var missing []string
		for _, src := range sources {
			if !d.hasValue(src) && (src == "'self'" || !d.allows(src)) {
				missing = append(missing, src)
			}
		}
		if len(missing) == 0 {
			return
		}
		list := strings.Join(missing, " ")
		if e.cfg.cspStrict {
			issues = append(issues, cspIssue{CodeSplitCSP, ax.SeverityError,
				name + " does not allow " + list + ", which " + why,
				"Add " + list + " to " + name + " in secure.Config, or drop static.CSPStrict"})
			return
		}
		d.values = slices.DeleteFunc(d.values, func(v string) bool { return v == "'none'" })
		d.values = append(d.values, missing...)
		issues = append(issues, cspIssue{CodeSplitCSP, ax.SeverityInfo,
			"added " + list + " to " + name + ", which " + why,
			"List " + list + " in secure.Config to make this explicit"})
	}
	if len(pg.facts.roots) > 0 {
		var src []string
		if e.split.liveProxied() {
			src = []string{"'self'", wsScheme(e.site.Scheme) + "://" + e.site.Host}
		} else {
			src = []string{e.split.backendOrigin(), wsScheme(e.split.backend.Scheme) + "://" + e.split.backend.Host}
		}
		add("connect-src", true, src, "the Live shell joins")
	}
	if pg.backendForms {
		add("form-action", false, []string{e.split.backendOrigin()}, "forms on the page post to")
	}
	pg.csp.policy = pol.String()
	return issues
}

func wsScheme(scheme string) string {
	if scheme == "https" {
		return "wss"
	}
	return "ws"
}

// addManifest writes /_fletch/static.json: the backend, topology, and
// every shell with its endpoint and template fingerprint.
func (e *exporter) addManifest(b *Built) {
	if e.split == nil {
		return
	}
	s := e.split
	m := &Manifest{
		Version: 1, Site: s.origin, Backend: s.backendOrigin(), Topology: s.topology, Credentials: s.credentials,
		Live: []ManifestLive{}, Dynamic: orEmpty(s.cfg.dynamic), Proxy: orEmpty(s.proxy), Rewrites: e.rewrites,
	}
	for _, sh := range e.shells {
		if m.Proto == 0 {
			m.Proto, _ = strconv.Atoi(sh.root.proto)
			m.Build = sh.root.build
		}
		name := ""
		if sh.route != nil {
			name = sh.route.info.Name
		}
		m.Live = append(m.Live, ManifestLive{Name: name, Path: sh.path, Page: e.canonicalURL(sh.page.url), Endpoint: sh.root.endpoint,
			FP: sh.root.fp, Mode: s.shellMode(sh.route).String()})
	}
	slices.SortStableFunc(m.Live, func(a, b ManifestLive) int {
		return strings.Compare(a.Page+"\x00"+a.Path, b.Page+"\x00"+b.Path)
	})
	data, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		panic(err)
	}
	b.Files = append(b.Files, File{Path: ManifestFile, URL: "/" + ManifestFile, ContentType: "application/json", Kind: "generated", Data: append(data, '\n')})
	b.Split = m
}

func orEmpty(s []string) []string {
	if s == nil {
		return []string{}
	}
	return slices.Clone(s)
}

// checkRewriteTargets reports Rewrite rules whose target was not exported.
func (e *exporter) checkRewriteTargets() {
	for _, r := range e.rewrites {
		if !e.resolves(r.To) {
			e.diags.add(diagSpec{code: CodeBrokenLink, severity: ax.SeverityError, path: r.From,
				message: fmt.Sprintf("static.Rewrite(%q, %q): %s is not an exported file", r.From, r.To, r.To),
				hint:    "Rewrite to a page or file the export writes, or add it with static.Page"})
		}
	}
}
