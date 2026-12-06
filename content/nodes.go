package content

import (
	"html"
	"strings"

	"github.com/yuin/goldmark/ast"
	east "github.com/yuin/goldmark/extension/ast"
	"github.com/yuin/goldmark/renderer"
	gmhtml "github.com/yuin/goldmark/renderer/html"
	"github.com/yuin/goldmark/util"
)

var (
	kindCallout  = ast.NewNodeKind("FletchCallout")
	kindCode     = ast.NewNodeKind("FletchCode")
	kindCodeTabs = ast.NewNodeKind("FletchCodeTabs")
)

type calloutNode struct {
	ast.BaseBlock
	kind, label string
}

func (n *calloutNode) Kind() ast.NodeKind { return kindCallout }

func (n *calloutNode) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Kind": n.kind, "Label": n.label}, nil)
}

// codeNode is a code block with its body already rendered: highlighted, or
// escaped when there is no highlighter or lexer.
type codeNode struct {
	ast.BaseBlock
	lang, tab   string
	html        string
	highlighted bool
}

func (n *codeNode) Kind() ast.NodeKind { return kindCode }

func (n *codeNode) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Lang": n.lang, "Tab": n.tab}, nil)
}

type codeTabsNode struct {
	ast.BaseBlock
	names []string
}

func (n *codeTabsNode) Kind() ast.NodeKind { return kindCodeTabs }

func (n *codeTabsNode) Dump(src []byte, level int) {
	ast.DumpHelper(n, src, level, map[string]string{"Tabs": strings.Join(n.names, "|")}, nil)
}

type nodeRenderer struct{ classes map[Element]string }

func (r *nodeRenderer) RegisterFuncs(reg renderer.NodeRendererFuncRegisterer) {
	reg.Register(kindCallout, r.renderCallout)
	reg.Register(kindCode, r.renderCode)
	reg.Register(kindCodeTabs, r.renderCodeTabs)
	reg.Register(east.KindTaskCheckBox, r.renderTaskCheckBox)
	reg.Register(east.KindTableHeader, r.renderTableHeader)
}

func (r *nodeRenderer) classAttr(e ...Element) string {
	var cs []string
	for _, x := range e {
		if c := r.classes[x]; c != "" {
			cs = append(cs, c)
		}
	}
	if len(cs) == 0 {
		return ""
	}
	return ` class="` + html.EscapeString(strings.Join(cs, " ")) + `"`
}

func (r *nodeRenderer) renderCallout(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*calloutNode)
	if entering {
		_, _ = w.WriteString(`<aside class="callout callout-` + html.EscapeString(n.kind) + `"><div class="callout-label">`)
		_, _ = w.WriteString(html.EscapeString(n.label))
		_, _ = w.WriteString("</div>\n")
	} else {
		_, _ = w.WriteString("</aside>\n")
	}
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderCode(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	n := node.(*codeNode)
	_, _ = w.WriteString("<pre" + r.classAttr(Pre))
	if n.lang != "" {
		_, _ = w.WriteString(` data-language="` + html.EscapeString(n.lang) + `"`)
	}
	_, _ = w.WriteString("><code")
	var cs []string
	if n.lang != "" {
		cs = append(cs, "language-"+n.lang)
	}
	if c := r.classes[PreCode]; c != "" {
		cs = append(cs, c)
	}
	if len(cs) > 0 {
		_, _ = w.WriteString(` class="` + html.EscapeString(strings.Join(cs, " ")) + `"`)
	}
	_, _ = w.WriteString(">" + n.html + "</code></pre>\n")
	return ast.WalkSkipChildren, nil
}

func (r *nodeRenderer) renderCodeTabs(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	n := node.(*codeTabsNode)
	if entering {
		_, _ = w.WriteString(`<div class="code-tabs" data-tabs="` + html.EscapeString(strings.Join(n.names, "|")) + `">`)
	} else {
		_, _ = w.WriteString("</div>\n")
	}
	return ast.WalkContinue, nil
}

func (r *nodeRenderer) renderTaskCheckBox(w util.BufWriter, _ []byte, node ast.Node, entering bool) (ast.WalkStatus, error) {
	if !entering {
		return ast.WalkContinue, nil
	}
	_, _ = w.WriteString("<input")
	if node.(*east.TaskCheckBox).IsChecked {
		_, _ = w.WriteString(` checked=""`)
	}
	_, _ = w.WriteString(` disabled="" type="checkbox"` + r.classAttr(TaskCheckbox) + "> ")
	return ast.WalkContinue, nil
}

// renderTableHeader is goldmark's, plus the TBody class on the <tbody> it
// opens.
func (r *nodeRenderer) renderTableHeader(w util.BufWriter, _ []byte, n ast.Node, entering bool) (ast.WalkStatus, error) {
	if entering {
		_, _ = w.WriteString("<thead")
		if n.Attributes() != nil {
			gmhtml.RenderAttributes(w, n, gmhtml.GlobalAttributeFilter)
		}
		_, _ = w.WriteString(">\n<tr>\n")
	} else {
		_, _ = w.WriteString("</tr>\n</thead>\n")
		if n.NextSibling() != nil {
			_, _ = w.WriteString("<tbody" + r.classAttr(TBody) + ">\n")
		}
	}
	return ast.WalkContinue, nil
}
