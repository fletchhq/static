package static

import (
	"bytes"
	"strings"

	"golang.org/x/net/html"
)

// baseAttrs are rewritten by the base path pass.
var baseAttrs = map[string]bool{"href": true, "src": true, "poster": true, "action": true, "formaction": true, "srcset": true, "style": true}

func withBase(base, u string) string {
	if !strings.HasPrefix(u, "/") || strings.HasPrefix(u, "//") || u == base || strings.HasPrefix(u, base+"/") {
		return u
	}
	return base + u
}

func rebaseCSS(base, css string) string {
	return cssURL.ReplaceAllStringFunc(css, func(m string) string {
		sub := cssURL.FindStringSubmatch(m)
		u := sub[1] + sub[2] + sub[3]
		nu := withBase(base, u)
		if nu == u {
			return m
		}
		return strings.Replace(m, u, nu, 1)
	})
}

func rebaseSrcset(base, v string) string {
	parts := strings.Split(v, ",")
	for i, c := range parts {
		f := strings.Fields(c)
		if len(f) == 0 {
			continue
		}
		parts[i] = strings.Replace(c, f[0], withBase(base, f[0]), 1)
	}
	return strings.Join(parts, ",")
}

// rebaseHTML prefixes root-relative URLs in attributes, style attributes and
// <style> elements with base. Every other byte is kept.
func rebaseHTML(base string, body []byte) []byte {
	var buf bytes.Buffer
	inStyle := false
	z := html.NewTokenizer(bytes.NewReader(body))
	for {
		tt := z.Next()
		if tt == html.ErrorToken {
			return buf.Bytes()
		}
		raw := z.Raw()
		switch tt {
		case html.StartTagToken, html.SelfClosingTagToken:
			inStyle = tt == html.StartTagToken && tagName(raw) == "style"
			buf.Write(rebaseTag(base, raw))
		case html.TextToken:
			if inStyle {
				buf.WriteString(rebaseCSS(base, string(raw)))
			} else {
				buf.Write(raw)
			}
		case html.EndTagToken:
			inStyle = false
			buf.Write(raw)
		default:
			buf.Write(raw)
		}
	}
}

func rebaseTag(base string, raw []byte) []byte {
	var b bytes.Buffer
	last := 0
	for _, a := range rawAttrs(raw) {
		if !baseAttrs[a.name] || a.valStart < 0 {
			continue
		}
		var nv string
		switch a.name {
		case "srcset":
			nv = rebaseSrcset(base, a.val)
		case "style":
			nv = rebaseCSS(base, a.val)
		default:
			nv = withBase(base, a.val)
		}
		if nv == a.val {
			continue
		}
		b.Write(raw[last:a.valStart])
		b.WriteString(html.EscapeString(nv))
		last = a.valEnd
	}
	if last == 0 {
		return raw
	}
	b.Write(raw[last:])
	return b.Bytes()
}
