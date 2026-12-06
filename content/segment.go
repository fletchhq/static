package content

import (
	"context"
	"io"

	"github.com/fletchhq/fletch/crest"
)

// segment is pre-rendered HTML, or a component call with compiled children.
type segment struct {
	html     []byte
	call     func(children crest.Component) crest.Component
	children []segment
}

func renderSegments(ctx context.Context, w io.Writer, segs []segment) error {
	for i := range segs {
		s := &segs[i]
		if s.call == nil {
			if _, err := w.Write(s.html); err != nil {
				return err
			}
			continue
		}
		children := s.children
		kids := crest.ComponentFunc(func(ctx context.Context, w io.Writer) error {
			return renderSegments(ctx, w, children)
		})
		if err := s.call(kids).Render(ctx, w); err != nil {
			return err
		}
	}
	return nil
}

// compileNodes compiles split Markdown runs and component uses into
// segments, merging adjacent HTML.
func (m *markdown) compileNodes(st *compileState, nodes []mdxNode) []segment {
	var out []segment
	for _, n := range nodes {
		if n.comp == nil {
			b := m.compile(st, chunk{src: n.md, line: n.line})
			if k := len(out); k > 0 && out[k-1].call == nil {
				out[k-1].html = append(out[k-1].html, b...)
			} else {
				out = append(out, segment{html: b})
			}
			continue
		}
		c := n.comp
		children := m.compileNodes(st, c.children)
		def, ok := m.cfg.components[c.name]
		if !ok {
			st.diags = append(st.diags, diag(CodeComponent, st.file, c.line, c.col, "unknown component <%s>", c.name))
			continue
		}
		attrs := map[string]string{}
		at := map[string]mdxAttr{}
		for _, a := range c.attrs {
			attrs[a.name] = a.value
			at[a.name] = a
		}
		call, errs := def.bind(attrs)
		for _, e := range errs {
			line, col := c.line, c.col
			if a, ok := at[e.attr]; ok {
				line, col = a.line, a.col
			}
			st.diags = append(st.diags, diag(CodeComponent, st.file, line, col, "%s", e.msg))
		}
		if call != nil {
			out = append(out, segment{call: call, children: children})
		}
	}
	return out
}
