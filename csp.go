package static

import (
	"bytes"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/fletchhq/fletch/ax"
	"golang.org/x/net/html"
)

const (
	headerCSP           = "Content-Security-Policy"
	headerCSPReportOnly = "Content-Security-Policy-Report-Only"
)

type directive struct {
	name   string
	values []string
}

type policy []directive

func parsePolicy(s string) policy {
	var p policy
	for part := range strings.SplitSeq(s, ";") {
		f := strings.Fields(part)
		if len(f) == 0 {
			continue
		}
		p = append(p, directive{name: strings.ToLower(f[0]), values: f[1:]})
	}
	return p
}

func (p policy) String() string {
	parts := make([]string, len(p))
	for i, d := range p {
		parts[i] = strings.Join(append([]string{d.name}, d.values...), " ")
	}
	return strings.Join(parts, "; ")
}

func (p policy) get(name string) *directive {
	for i := range p {
		if p[i].name == name {
			return &p[i]
		}
	}
	return nil
}

// effective returns the directive that governs a fetch kind: the first of
// names present, else default-src.
func (p policy) effective(names ...string) *directive {
	for _, n := range names {
		if d := p.get(n); d != nil {
			return d
		}
	}
	return p.get("default-src")
}

func nonceOf(p policy) string {
	for _, d := range p {
		for _, v := range d.values {
			if n, ok := strings.CutPrefix(v, "'nonce-"); ok && strings.HasSuffix(n, "'") {
				return strings.TrimSuffix(n, "'")
			}
		}
	}
	return ""
}

func (d *directive) hasValue(v string) bool { return d != nil && slices.Contains(d.values, v) }

// allows reports whether d already permits scripts from origin.
func (d *directive) allows(origin string) bool {
	if d == nil {
		return true
	}
	u, err := url.Parse(origin)
	if err != nil {
		return false
	}
	for _, v := range d.values {
		if v == "*" || v == origin || v == origin+"/" || v == u.Scheme+":" || v == u.Host {
			return true
		}
	}
	return false
}

func cspHash(b []byte) string {
	sum := sha256.Sum256(b)
	return "'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"
}

// cspPage is one page after the nonce-to-hash pass.
type cspPage struct {
	body       []byte
	headerName string
	policy     string
}

type cspIssue struct {
	code     string
	severity ax.Severity
	message  string
	hint     string
}

// metaDirectives cannot be delivered in a <meta> policy.
var metaDirectives = map[string]bool{"frame-ancestors": true, "report-uri": true, "report-to": true, "sandbox": true}

// rewriteCSP replaces the per-request nonce of a page's policy with hashes of
// the inline scripts and styles that carried it, strips the nonce attributes,
// and allowlists cross-origin scripts the nonce let in. The body is otherwise
// byte-identical. It is a pure function of its inputs, shared by export and
// prerender.
func rewriteCSP(body []byte, header http.Header, site *url.URL, strict bool) (cspPage, []cspIssue) {
	out := cspPage{body: body, headerName: headerCSP, policy: header.Get(headerCSP)}
	if out.policy == "" {
		out.headerName, out.policy = headerCSPReportOnly, header.Get(headerCSPReportOnly)
	}
	if out.policy == "" {
		return cspPage{body: body}, nil
	}
	p := parsePolicy(out.policy)
	nonce := nonceOf(p)
	if nonce == "" {
		return out, nil
	}
	nonceTok := "'nonce-" + nonce + "'"
	scriptDir := p.effective("script-src-elem", "script-src")
	scriptAttrDir := p.effective("script-src-attr", "script-src")
	styleAttrDir := p.effective("style-src-attr", "style-src")

	var issues []cspIssue
	var scriptHashes, styleHashes, origins []string
	needSelf := false
	var buf bytes.Buffer
	pending := ""
	z := html.NewTokenizer(bytes.NewReader(body))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		raw := z.Raw()
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			attrs := rawAttrs(raw)
			name := tagName(raw)
			var drop []rawAttr
			for _, a := range attrs {
				switch {
				case a.name == "nonce" && a.val == nonce:
					drop = append(drop, a)
				case len(a.name) > 2 && strings.HasPrefix(a.name, "on") && scriptAttrDir.hasValue(nonceTok):
					issues = append(issues, cspIssue{CodeInlineHandler, ax.SeverityError,
						"inline event handler " + a.name + "= on <" + name + "> is blocked by the hashed CSP",
						"Move the handler to a script with addEventListener, or use Alpine's CSP build"})
				case a.name == "style" && styleAttrDir.hasValue(nonceTok):
					issues = append(issues, cspIssue{CodeInlineHandler, ax.SeverityError,
						"style= attribute on <" + name + "> is blocked by the hashed CSP",
						"Move the declarations to a class in a stylesheet"})
				}
			}
			buf.Write(removeAttrs(raw, drop))
			if len(drop) == 0 {
				continue
			}
			switch name {
			case "script":
				typ, _ := attrVal(attrs, "type")
				src, hasSrc := attrVal(attrs, "src")
				switch {
				case hasSrc:
					u, err := site.Parse(src)
					if err != nil || u.Host == site.Host || (u.Scheme != "http" && u.Scheme != "https") {
						needSelf = true
						break
					}
					origin := u.Scheme + "://" + u.Host
					if scriptDir.allows(origin) {
						break
					}
					if strict {
						issues = append(issues, cspIssue{CodeScriptOrigin, ax.SeverityError,
							"cross-origin script " + src + " was allowed only by the nonce",
							"Add " + origin + " to script-src in secure.Config, or drop static.CSPStrict"})
						break
					}
					origins = append(origins, origin)
					issues = append(issues, cspIssue{CodeScriptOrigin, ax.SeverityInfo,
						"added " + origin + " to script-src for " + src,
						"List " + origin + " in secure.Config to make this explicit"})
				case isJSType(typ) && tt == html.StartTagToken:
					pending = "script"
				}
			case "style":
				if tt == html.StartTagToken {
					pending = "style"
				}
			}
		case html.TextToken:
			if pending != "" {
				scriptHashes, styleHashes = addHash(pending, raw, scriptHashes, styleHashes)
				pending = ""
			}
			buf.Write(raw)
		case html.EndTagToken:
			if pending != "" {
				scriptHashes, styleHashes = addHash(pending, nil, scriptHashes, styleHashes)
				pending = ""
			}
			buf.Write(raw)
		default:
			buf.Write(raw)
		}
	}
	out.body = buf.Bytes()
	if bytes.Contains(out.body, []byte(nonce)) {
		issues = append(issues, cspIssue{CodeNonceReuse, ax.SeverityError,
			"the CSP nonce appears outside a nonce attribute, so a hash cannot replace it",
			"Do not copy secure.Nonce(ctx) into scripts or data; use static.Exporting(ctx) to skip it"})
	}

	hasScriptDir := p.get("script-src") != nil || p.get("script-src-elem") != nil
	hasStyleDir := p.get("style-src") != nil || p.get("style-src-elem") != nil
	for i := range p {
		d := &p[i]
		if !d.hasValue(nonceTok) {
			continue
		}
		var add []string
		script := d.name == "script-src" || d.name == "script-src-elem" || (d.name == "default-src" && !hasScriptDir)
		style := d.name == "style-src" || d.name == "style-src-elem" || (d.name == "default-src" && !hasStyleDir)
		if script {
			add = append(add, scriptHashes...)
			add = append(add, origins...)
			if needSelf && !d.hasValue("'self'") {
				add = append(add, "'self'")
			}
		}
		if style {
			add = append(add, styleHashes...)
		}
		slices.Sort(add)
		add = slices.Compact(add)
		var vals []string
		for _, v := range d.values {
			if v == nonceTok {
				for _, a := range add {
					if !slices.Contains(d.values, a) && !slices.Contains(vals, a) {
						vals = append(vals, a)
					}
				}
				continue
			}
			vals = append(vals, v)
		}
		if len(vals) == 0 {
			vals = []string{"'none'"}
		}
		d.values = vals
	}
	out.policy = p.String()
	return out, issues
}

func addHash(kind string, text []byte, scripts, styles []string) ([]string, []string) {
	h := cspHash(text)
	if kind == "script" {
		return append(scripts, h), styles
	}
	return scripts, append(styles, h)
}

func removeAttrs(raw []byte, drop []rawAttr) []byte {
	if len(drop) == 0 {
		return raw
	}
	var b bytes.Buffer
	last := 0
	for _, a := range drop {
		b.Write(raw[last:a.start])
		last = a.end
	}
	b.Write(raw[last:])
	return b.Bytes()
}

// splitForMeta splits a policy into the part a <meta> can carry and the part
// that must stay in a header.
func splitForMeta(pol string) (meta, header string) {
	var m, h policy
	for _, d := range parsePolicy(pol) {
		if metaDirectives[d.name] {
			h = append(h, d)
		} else {
			m = append(m, d)
		}
	}
	return m.String(), h.String()
}

// insertMetaCSP puts a CSP <meta> at the top of <head>, or after <html> or
// the doctype when the page has no head tag.
func insertMetaCSP(body []byte, pol string) []byte {
	tag := []byte(`<meta http-equiv="Content-Security-Policy" content="` + html.EscapeString(pol) + `">`)
	at, fallback := -1, 0
	off := 0
	z := html.NewTokenizer(bytes.NewReader(body))
	for at < 0 {
		tt := z.Next()
		if tt == html.ErrorToken {
			break
		}
		n := len(z.Raw())
		switch tt {
		case html.StartTagToken:
			switch tagName(z.Raw()) {
			case "head":
				at = off + n
			case "html":
				fallback = off + n
			default:
				at = fallback
			}
		case html.DoctypeToken:
			fallback = off + n
		case html.TextToken:
			if len(bytes.TrimSpace(z.Raw())) > 0 {
				at = fallback
			}
		}
		off += n
	}
	if at < 0 {
		at = fallback
	}
	out := make([]byte, 0, len(body)+len(tag))
	out = append(out, body[:at]...)
	out = append(out, tag...)
	return append(out, body[at:]...)
}
