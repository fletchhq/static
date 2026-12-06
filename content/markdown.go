package content

import (
	"bytes"
	"html"
	"regexp"
	"strings"

	"github.com/fletchhq/fletch/ax"
	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/extension"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/renderer"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/text"
	"github.com/yuin/goldmark/util"
)

type markdown struct {
	gm  goldmark.Markdown
	cfg *config
}

func newMarkdown(cfg *config) *markdown {
	ropts := []renderer.Option{renderer.WithNodeRenderers(util.Prioritized(&nodeRenderer{classes: cfg.classes}, 100))}
	if !cfg.untrusted {
		ropts = append(ropts, gmhtml.WithUnsafe())
	}
	gm := goldmark.New(
		goldmark.WithExtensions(
			extension.NewTable(extension.WithTableCellAlignMethod(extension.TableCellAlignAttribute)),
			extension.Strikethrough,
			extension.TaskList,
			extension.Linkify,
			extension.Footnote,
			extension.DefinitionList,
		),
		goldmark.WithRendererOptions(ropts...),
	)
	return &markdown{gm: gm, cfg: cfg}
}

// compileState is shared by every Markdown run of one file.
type compileState struct {
	file    string
	id      string
	slugger *slugger
	heads   []Heading
	text    strings.Builder
	links   []linkRef
	diags   []ax.Diagnostic
	hl      *hlCache
}

type linkRef struct {
	target    string
	line, col int
}

// chunk is one Markdown run being compiled: its source and the file line of
// its first byte.
type chunk struct {
	src  []byte
	line int
}

func (c chunk) pos(off int) (line, col int) {
	off = min(max(off, 0), len(c.src))
	nl := bytes.Count(c.src[:off], []byte("\n"))
	start := bytes.LastIndexByte(c.src[:off], '\n') + 1
	return c.line + nl, len([]rune(string(c.src[start:off]))) + 1
}

func (m *markdown) compile(st *compileState, ch chunk) []byte {
	doc := m.gm.Parser().Parse(text.NewReader(ch.src))
	m.transform(st, ch, doc)
	var buf bytes.Buffer
	if err := m.gm.Renderer().Render(&buf, ch.src, doc); err != nil {
		st.diags = append(st.diags, diag(CodeMarkdown, st.file, ch.line, 1, "%v", err))
	}
	return buf.Bytes()
}

var calloutMark = regexp.MustCompile(`^\[!(TIP|NOTE|WARNING|DIAGNOSTIC)(?::\s*([^\]]+))?\]\s*`)

var calloutLabels = map[string]string{"TIP": "Tip", "NOTE": "Note", "WARNING": "Warning", "DIAGNOSTIC": "Diagnostic"}

var tabAttr = regexp.MustCompile(`tab="([^"]+)"`)

func (m *markdown) transform(st *compileState, ch chunk, doc ast.Node) {
	src := ch.src
	var callouts []*ast.Blockquote
	var codes []ast.Node
	_ = ast.Walk(doc, func(n ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			if n.Type() == ast.TypeBlock {
				st.text.WriteByte('\n')
			}
			return ast.WalkContinue, nil
		}
		switch n := n.(type) {
		case *ast.Heading:
			t := plainText(n, src)
			id := st.slugger.slug(t)
			n.SetAttributeString("id", []byte(id))
			st.heads = append(st.heads, Heading{Level: n.Level, Text: t, ID: id})
		case *ast.Blockquote:
			callouts = append(callouts, n)
		case *ast.FencedCodeBlock, *ast.CodeBlock:
			codes = append(codes, n)
			st.text.Write(blockLines(n, src))
			return ast.WalkSkipChildren, nil
		case *ast.Link:
			m.link(st, ch, n)
		case *ast.RawHTML:
			if raw := rawValue(n, src); upperTag(raw) {
				line, col := ch.pos(n.Segments.At(0).Start)
				st.diags = append(st.diags, diag(CodeComponent, st.file, line, col,
					"component %s must start its own line; inline components are not supported", firstTag(raw)))
			}
		case *ast.HTMLBlock:
			if lines := n.Lines(); lines.Len() > 0 {
				seg := lines.At(0)
				first := bytes.TrimSpace(seg.Value(src))
				if upperTag(first) {
					line, col := ch.pos(seg.Start)
					st.diags = append(st.diags, diag(CodeComponent, st.file, line, col,
						"component %s must start a line at the top level of the body or of another component", firstTag(first)))
				}
			}
		case *ast.Text, *ast.String:
			st.text.Write(plainBytes(n, src))
		case *ast.CodeSpan:
			st.text.Write(plainBytes(n, src))
			m.class(n, Code)
			return ast.WalkSkipChildren, nil
		}
		m.classify(n)
		return ast.WalkContinue, nil
	})
	for _, bq := range callouts {
		callout(bq, src)
	}
	for _, n := range codes {
		m.code(st, n, src)
	}
	groupTabs(doc)
}

// callout turns a blockquote whose first line is [!KIND] or [!KIND: Label]
// into an aside, as fletch.page's callouts.mjs does.
func callout(bq *ast.Blockquote, src []byte) {
	p, ok := bq.FirstChild().(*ast.Paragraph)
	if !ok || p.Lines().Len() == 0 {
		return
	}
	rest := src[p.Lines().At(0).Start:]
	m := calloutMark.FindSubmatchIndex(rest)
	if m == nil {
		return
	}
	cut := p.Lines().At(0).Start + m[1]
	kind := strings.ToLower(string(rest[m[2]:m[3]]))
	label := calloutLabels[string(rest[m[2]:m[3]])]
	if m[4] >= 0 {
		label = string(rest[m[4]:m[5]])
	}
	for c := p.FirstChild(); c != nil; {
		next := c.NextSibling()
		t, ok := c.(*ast.Text)
		if !ok || t.Segment.Start >= cut {
			break
		}
		if t.Segment.Stop <= cut {
			p.RemoveChild(p, c)
		} else {
			t.Segment = t.Segment.WithStart(cut)
		}
		c = next
	}
	aside := &calloutNode{kind: kind, label: label}
	parent := bq.Parent()
	parent.ReplaceChild(parent, bq, aside)
	for c := bq.FirstChild(); c != nil; {
		next := c.NextSibling()
		aside.AppendChild(aside, c)
		c = next
	}
	if p.ChildCount() == 0 {
		aside.RemoveChild(aside, p)
	}
}

func (m *markdown) code(st *compileState, n ast.Node, src []byte) {
	code := string(blockLines(n, src))
	cb := &codeNode{}
	if f, ok := n.(*ast.FencedCodeBlock); ok {
		cb.lang = string(f.Language(src))
		if f.Info != nil {
			if t := tabAttr.FindSubmatch(f.Info.Value(src)); t != nil {
				cb.tab = string(t[1])
			}
		}
	}
	if h := m.cfg.highlighter; h != nil && cb.lang != "" {
		cb.html, cb.highlighted = st.hl.highlight(h, cb.lang, code)
	}
	if !cb.highlighted {
		cb.html = string(util.EscapeHTML([]byte(code)))
	}
	parent := n.Parent()
	parent.ReplaceChild(parent, n, cb)
}

// groupTabs wraps runs of consecutive tabbed code blocks in a codeTabsNode,
// as fletch.page's code-tabs.mjs does.
func groupTabs(n ast.Node) {
	for c := n.FirstChild(); c != nil; {
		cb, ok := c.(*codeNode)
		if !ok || cb.tab == "" {
			groupTabs(c)
			c = c.NextSibling()
			continue
		}
		tabs := &codeTabsNode{}
		n.InsertBefore(n, c, tabs)
		for c != nil {
			cb, ok := c.(*codeNode)
			if !ok || cb.tab == "" {
				break
			}
			next := c.NextSibling()
			tabs.names = append(tabs.names, cb.tab)
			tabs.AppendChild(tabs, c)
			c = next
		}
	}
}

func (m *markdown) link(st *compileState, ch chunk, n *ast.Link) {
	dest := string(n.Destination)
	target, _, ok := LinkTarget(st.id, dest)
	if !ok {
		return
	}
	line, col := ch.pos(nodeOffset(n))
	st.links = append(st.links, linkRef{target: target, line: line, col: col})
	if m.cfg.resolveLink == nil {
		return
	}
	url, err := m.cfg.resolveLink(st.id, dest)
	if err != nil {
		st.diags = append(st.diags, diag(CodeLink, st.file, line, col, "link %s: %v", dest, err))
		return
	}
	n.Destination = []byte(url)
}

// LinkTarget resolves a relative link to a Markdown file, such as
// ../data/nock.md#schema written in the entry fromID, to the target entry
// ID and the fragment. ok is false for any other link.
func LinkTarget(fromID, relPath string) (id, fragment string, ok bool) {
	if relPath == "" || strings.HasPrefix(relPath, "/") || strings.HasPrefix(relPath, "#") || strings.Contains(relPath, "://") ||
		strings.HasPrefix(relPath, "mailto:") {
		return "", "", false
	}
	p, frag, _ := strings.Cut(relPath, "#")
	p, _, _ = strings.Cut(p, "?")
	var base string
	switch {
	case strings.HasSuffix(p, ".md"):
		base = strings.TrimSuffix(p, ".md")
	case strings.HasSuffix(p, ".markdown"):
		base = strings.TrimSuffix(p, ".markdown")
	default:
		return "", "", false
	}
	dir := ""
	if i := strings.LastIndexByte(fromID, '/'); i >= 0 {
		dir = fromID[:i]
	}
	id = cleanPath(dir + "/" + base)
	return id, frag, id != ""
}

func cleanPath(p string) string {
	var out []string
	for _, s := range strings.Split(p, "/") {
		switch s {
		case "", ".":
		case "..":
			if len(out) > 0 {
				out = out[:len(out)-1]
			}
		default:
			out = append(out, s)
		}
	}
	return strings.Join(out, "/")
}

// nodeOffset is the source offset of the first text under n, or of its
// block.
func nodeOffset(n ast.Node) int {
	off := -1
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if t, ok := c.(*ast.Text); ok && entering {
			off = t.Segment.Start - 1
			return ast.WalkStop, nil
		}
		return ast.WalkContinue, nil
	})
	if off >= 0 {
		return off
	}
	for p := n.Parent(); p != nil; p = p.Parent() {
		if p.Type() == ast.TypeBlock && p.Lines().Len() > 0 {
			return p.Lines().At(0).Start
		}
	}
	return 0
}

func blockLines(n ast.Node, src []byte) []byte {
	var b []byte
	for i := range n.Lines().Len() {
		seg := n.Lines().At(i)
		b = append(b, seg.Value(src)...)
	}
	return b
}

func rawValue(n *ast.RawHTML, src []byte) []byte {
	var b []byte
	for i := range n.Segments.Len() {
		seg := n.Segments.At(i)
		b = append(b, seg.Value(src)...)
	}
	return b
}

var tagRe = regexp.MustCompile(`<[^>]*>`)

func upperTag(b []byte) bool {
	return len(b) > 1 && b[0] == '<' && (isUpper(b[1]) || len(b) > 2 && b[1] == '/' && isUpper(b[2]))
}

func firstTag(b []byte) string {
	if m := tagRe.Find(b); m != nil {
		return string(m)
	}
	return string(b)
}

// plainText is the text content of n as hast's toString sees it: text,
// code spans, and the text inside raw inline HTML, with entities and
// backslash escapes decoded.
func plainText(n ast.Node, src []byte) string {
	return string(plainBytes(n, src))
}

func plainBytes(n ast.Node, src []byte) []byte {
	var b []byte
	_ = ast.Walk(n, func(c ast.Node, entering bool) (ast.WalkStatus, error) {
		if !entering {
			return ast.WalkContinue, nil
		}
		switch c := c.(type) {
		case *ast.Text:
			v := c.Value(src)
			if !c.IsRaw() {
				v = util.UnescapePunctuations(v)
				v = []byte(html.UnescapeString(string(v)))
			}
			b = append(b, v...)
			if c.SoftLineBreak() || c.HardLineBreak() {
				b = append(b, '\n')
			}
		case *ast.String:
			b = append(b, c.Value...)
		case *ast.RawHTML:
			b = append(b, html.UnescapeString(tagRe.ReplaceAllString(string(rawValue(c, src)), ""))...)
		case *ast.AutoLink:
			b = append(b, c.Label(src)...)
			return ast.WalkSkipChildren, nil
		}
		return ast.WalkContinue, nil
	})
	return b
}

// classify adds the configured classes for n's element.
func (m *markdown) classify(n ast.Node) {
	if len(m.cfg.classes) == 0 {
		return
	}
	switch n := n.(type) {
	case *ast.Heading:
		m.class(n, []Element{H1, H2, H3, H4, H5, H6}[n.Level-1])
	case *ast.Paragraph:
		m.class(n, P)
	case *ast.List:
		if n.IsOrdered() {
			m.class(n, OL)
		} else {
			m.class(n, UL)
			if isTaskList(n) {
				m.class(n, TaskList)
			}
		}
	case *ast.ListItem:
		m.class(n, LI)
		if isTaskItem(n) {
			m.class(n, TaskItem)
		}
	case *ast.Blockquote:
		m.class(n, Blockquote)
	case *ast.ThematicBreak:
		m.class(n, HR)
	case *ast.Link, *ast.AutoLink:
		m.class(n, A)
	case *ast.Image:
		m.class(n, Img)
	case *ast.Emphasis:
		if n.Level == 2 {
			m.class(n, Strong)
		} else {
			m.class(n, Em)
		}
	case *east.Strikethrough:
		m.class(n, Del)
	case *east.Table:
		m.class(n, Table)
	case *east.TableHeader:
		m.class(n, THead)
	case *east.TableRow:
		m.class(n, TR)
	case *east.TableCell:
		if n.Parent() != nil && n.Parent().Kind() == east.KindTableHeader {
			m.class(n, TH)
		} else {
			m.class(n, TD)
		}
	}
}

func (m *markdown) class(n ast.Node, e Element) {
	c := m.cfg.classes[e]
	if c == "" {
		return
	}
	if old, ok := n.AttributeString("class"); ok {
		c = string(old.([]byte)) + " " + c
	}
	n.SetAttributeString("class", []byte(c))
}

func isTaskItem(li *ast.ListItem) bool {
	if b := li.FirstChild(); b != nil {
		_, ok := b.FirstChild().(*east.TaskCheckBox)
		return ok
	}
	return false
}

func isTaskList(l *ast.List) bool {
	for c := l.FirstChild(); c != nil; c = c.NextSibling() {
		if li, ok := c.(*ast.ListItem); ok && isTaskItem(li) {
			return true
		}
	}
	return false
}
