package search

import (
	"strings"

	"golang.org/x/net/html"
	"golang.org/x/net/html/atom"
)

const (
	attrBody        = "data-pagefind-body"
	attrIgnore      = "data-pagefind-ignore"
	attrMeta        = "data-pagefind-meta"
	attrDefaultMeta = "data-pagefind-default-meta"
	attrIndexAttrs  = "data-pagefind-index-attrs"
)

// skipped are the elements Pagefind leaves out of the index by default.
var skipped = map[atom.Atom]bool{
	atom.Nav: true, atom.Footer: true, atom.Form: true, atom.Script: true, atom.Style: true,
	atom.Noscript: true, atom.Template: true, atom.Svg: true, atom.Iframe: true,
}

// inline elements join their text to the neighbouring words; every other
// element boundary separates words.
var inline = map[atom.Atom]bool{
	atom.A: true, atom.Abbr: true, atom.B: true, atom.Bdi: true, atom.Bdo: true, atom.Cite: true,
	atom.Code: true, atom.Data: true, atom.Dfn: true, atom.Em: true, atom.I: true, atom.Kbd: true,
	atom.Label: true, atom.Mark: true, atom.Q: true, atom.S: true, atom.Samp: true, atom.Small: true,
	atom.Span: true, atom.Strong: true, atom.Sub: true, atom.Sup: true, atom.Time: true, atom.U: true,
	atom.Var: true, atom.Wbr: true,
}

var headings = map[atom.Atom]bool{
	atom.H1: true, atom.H2: true, atom.H3: true, atom.H4: true, atom.H5: true, atom.H6: true,
}

// extracted is what one page contributes to the index.
type extracted struct {
	title    string
	meta     map[string]string
	text     string
	headings string
}

type walker struct {
	onlyBody bool
	text     strings.Builder
	heads    strings.Builder
	meta     map[string]string
	defMeta  map[string]string
	docTitle string
	h1       string
	sawH1    bool
	sawImg   bool
	image    string
	imageAlt string
}

func hasBodyAttr(n *html.Node) bool {
	if n.Type == html.ElementNode && hasAttr(n, attrBody) {
		return true
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		if hasBodyAttr(c) {
			return true
		}
	}
	return false
}

// extract walks a parsed page. With onlyBody, only text inside
// data-pagefind-body elements is indexed; metadata and the automatic title
// come from anywhere on the page, as in Pagefind.
func extract(doc *html.Node, onlyBody bool) extracted {
	w := &walker{onlyBody: onlyBody, meta: map[string]string{}, defMeta: map[string]string{}}
	w.walk(doc, false, false)

	meta := w.defMeta
	if w.sawH1 {
		meta["title"] = w.h1
	}
	if _, own := w.meta["image"]; !own && w.image != "" {
		meta["image"] = w.image
		if w.imageAlt != "" {
			meta["image_alt"] = w.imageAlt
		}
	}
	for k, v := range w.meta {
		meta[k] = v
	}
	title := meta["title"]
	if title == "" {
		title = w.docTitle
	}
	delete(meta, "title")
	return extracted{title: title, meta: meta, text: collapse(w.text.String()), headings: collapse(w.heads.String())}
}

func (w *walker) walk(n *html.Node, indexing, inHeading bool) {
	switch n.Type {
	case html.TextNode:
		if indexing {
			w.text.WriteString(n.Data)
			if inHeading {
				w.heads.WriteString(n.Data)
			}
		}
		return
	case html.ElementNode:
	case html.DocumentNode:
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			w.walk(c, indexing, inHeading)
		}
		return
	default:
		return
	}

	ignore, hasIgnore := attr(n, attrIgnore)
	if hasIgnore && strings.TrimSpace(ignore) == "all" {
		return
	}
	switch {
	case hasIgnore, skipped[n.DataAtom]:
		indexing = false
	case hasAttr(n, attrBody):
		indexing = true
	case n.DataAtom == atom.Body && !w.onlyBody:
		indexing = true
	}

	if spec, ok := attr(n, attrDefaultMeta); ok {
		parseMeta(spec, n, w.defMeta)
	}
	if spec, ok := attr(n, attrMeta); ok {
		parseMeta(spec, n, w.meta)
	}
	switch {
	case n.DataAtom == atom.Title && w.docTitle == "":
		w.docTitle = collapse(textOf(n))
	case n.DataAtom == atom.H1 && !w.sawH1:
		w.sawH1, w.h1 = true, collapse(textOf(n))
	case n.DataAtom == atom.Img && w.sawH1 && !w.sawImg:
		w.sawImg = true
		w.image, _ = attr(n, "src")
		w.imageAlt, _ = attr(n, "alt")
	}

	block := !inline[n.DataAtom]
	h := inHeading || (indexing && headings[n.DataAtom])
	if indexing && block {
		w.text.WriteByte(' ')
		if h {
			w.heads.WriteByte(' ')
		}
	}
	if spec, ok := attr(n, attrIndexAttrs); ok && indexing {
		for name := range strings.SplitSeq(spec, ",") {
			if v, ok := attr(n, strings.TrimSpace(name)); ok {
				w.text.WriteString(" " + v + " ")
			}
		}
	}
	for c := n.FirstChild; c != nil; c = c.NextSibling {
		w.walk(c, indexing, h)
	}
	if indexing && block {
		w.text.WriteByte(' ')
		if h {
			w.heads.WriteByte(' ')
		}
	}
}

// parseMeta reads a data-pagefind-meta value: comma-separated "key" (the
// element's text), "key[attr]" (an attribute) and a final "key:value", which
// runs to the end of the value. A key keeps its first value.
func parseMeta(spec string, n *html.Node, into map[string]string) {
	set := func(k, v string) {
		k = strings.TrimSpace(k)
		if _, done := into[k]; k != "" && !done {
			into[k] = v
		}
	}
	for s := strings.TrimSpace(spec); s != ""; {
		comma := strings.IndexByte(s, ',')
		colon := strings.IndexByte(s, ':')
		bracket := strings.IndexByte(s, '[')
		if colon >= 0 && (comma < 0 || colon < comma) && (bracket < 0 || colon < bracket) {
			set(s[:colon], strings.TrimSpace(s[colon+1:]))
			return
		}
		part, rest := s, ""
		if comma >= 0 {
			part, rest = s[:comma], s[comma+1:]
		}
		part = strings.TrimSpace(part)
		if k, a, ok := strings.Cut(part, "["); ok && strings.HasSuffix(a, "]") {
			v, _ := attr(n, strings.TrimSuffix(a, "]"))
			set(k, v)
		} else {
			set(part, collapse(textOf(n)))
		}
		s = strings.TrimSpace(rest)
	}
}

func attr(n *html.Node, name string) (string, bool) {
	for _, a := range n.Attr {
		if a.Namespace == "" && a.Key == name {
			return a.Val, true
		}
	}
	return "", false
}

func hasAttr(n *html.Node, name string) bool {
	_, ok := attr(n, name)
	return ok
}

func textOf(n *html.Node) string {
	var b strings.Builder
	var walk func(*html.Node)
	walk = func(n *html.Node) {
		if n.Type == html.TextNode {
			b.WriteString(n.Data)
		}
		if n.Type == html.ElementNode && !inline[n.DataAtom] {
			b.WriteByte(' ')
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			walk(c)
		}
	}
	walk(n)
	return b.String()
}

func collapse(s string) string { return strings.Join(strings.Fields(s), " ") }
