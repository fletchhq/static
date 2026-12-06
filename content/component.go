package content

import (
	"bytes"
	"fmt"
	"reflect"
	"slices"
	"strings"

	"github.com/fletchhq/fletch/crest"
	"github.com/fletchhq/fletch/router"
)

// ComponentDef is a component Markdown bodies may use, made by Component and
// registered with Components.
type ComponentDef struct {
	name  string
	attrs map[string][]int // attr name -> props field index
	bind  func(attrs map[string]string) (func(children crest.Component) crest.Component, []attrError)
}

type attrError struct{ attr, msg string }

// Component defines a component named name (it must start with a capital
// letter) rendered by fn. P is a struct whose string fields carry `attr:`
// tags naming the attributes they take, plus optional validate tags with the
// rules of router.ValidateStruct. Markdown between the opening and closing
// tags is compiled and passed as children; a self-closing tag passes an
// empty component. Component panics when name or P is not usable, like
// registering a bad route does.
func Component[P any](name string, fn func(props P, children crest.Component) crest.Component) ComponentDef {
	if name == "" || name[0] < 'A' || name[0] > 'Z' {
		panic(fmt.Sprintf("content: component name %q must start with a capital letter", name))
	}
	t := reflect.TypeFor[P]()
	if t.Kind() != reflect.Struct {
		panic(fmt.Sprintf("content: component %s: props type %s is not a struct", name, t))
	}
	attrs := map[string][]int{}
	for _, f := range visibleFields(t) {
		a, ok := f.Tag.Lookup("attr")
		if !ok {
			continue
		}
		if f.Type.Kind() != reflect.String {
			panic(fmt.Sprintf("content: component %s: field %s has an attr tag but is not a string", name, f.Name))
		}
		attrs[a] = f.Index
	}
	def := ComponentDef{name: name, attrs: attrs}
	def.bind = func(in map[string]string) (func(crest.Component) crest.Component, []attrError) {
		var p P
		v := reflect.ValueOf(&p).Elem()
		var errs []attrError
		for k, val := range in {
			idx, ok := attrs[k]
			if !ok {
				errs = append(errs, attrError{k, fmt.Sprintf("unknown attribute %q on <%s>", k, name)})
				continue
			}
			v.FieldByIndex(idx).SetString(val)
		}
		if len(errs) > 0 {
			return nil, errs
		}
		for _, be := range router.ValidateStruct(&p) {
			a := be.Field
			for k, idx := range attrs {
				if f := t.FieldByIndex(idx); f.Name == be.Field || bindTagName(f) == be.Field {
					a = k
				}
			}
			errs = append(errs, attrError{a, fmt.Sprintf("<%s> %s: %s", name, a, be.Msg)})
		}
		if v, ok := any(&p).(interface{ Validate() error }); ok && len(errs) == 0 {
			if err := v.Validate(); err != nil {
				errs = append(errs, attrError{"", fmt.Sprintf("<%s>: %v", name, err)})
			}
		}
		if len(errs) > 0 {
			return nil, errs
		}
		return func(children crest.Component) crest.Component { return fn(p, children) }, nil
	}
	return def
}

// mdxNode is a run of Markdown or one component use.
type mdxNode struct {
	md   []byte
	line int // 1-based file line of md's first line
	comp *mdxComp
}

type mdxComp struct {
	name      string
	line, col int
	attrs     []mdxAttr
	children  []mdxNode
}

type mdxAttr struct {
	name, value string
	line, col   int
}

type mdxError struct {
	line, col int
	msg       string
}

// splitComponents finds component tags that start a line (outside fenced
// code) and splits body into Markdown runs and component uses. firstLine is
// the file line body starts on.
func splitComponents(body []byte, firstLine int) ([]mdxNode, []mdxError) {
	lines := splitLines(body)
	nodes, _, _, errs := parseNodes(lines, 0, firstLine, "")
	return nodes, errs
}

type srcLine struct {
	text []byte // without the line ending
	full []byte // with it
}

func splitLines(b []byte) []srcLine {
	var out []srcLine
	for len(b) > 0 {
		i := bytes.IndexByte(b, '\n')
		var full []byte
		if i < 0 {
			full, b = b, nil
		} else {
			full, b = b[:i+1], b[i+1:]
		}
		out = append(out, srcLine{text: bytes.TrimRight(full, "\r\n"), full: full})
	}
	return out
}

// parseNodes parses lines from i until the closing tag of parent (or the
// end when parent is ""). It returns the nodes, the index after the close,
// and whether the close was found.
func parseNodes(lines []srcLine, i, firstLine int, parent string) ([]mdxNode, int, bool, []mdxError) {
	var nodes []mdxNode
	var errs []mdxError
	var md []byte
	mdLine := 0
	flush := func() {
		if len(md) > 0 {
			nodes = append(nodes, mdxNode{md: md, line: mdLine})
		}
		md, mdLine = nil, 0
	}
	var fence []byte
	for i < len(lines) {
		ln := lines[i]
		lineNo := firstLine + i
		if fence != nil {
			if isFenceClose(ln.text, fence) {
				fence = nil
			}
		} else if f := fenceOpen(ln.text); f != nil {
			fence = f
		} else if indent, rest, ok := tagStart(ln.text); ok {
			if rest[1] == '/' {
				name := tagName(rest[2:])
				if name == parent && strings.TrimSpace(string(rest[2+len(name):])) == ">" {
					flush()
					return nodes, i + 1, true, errs
				}
				errs = append(errs, mdxError{lineNo, indent + 1, fmt.Sprintf("closing tag </%s> has no matching opening tag", name)})
				i++
				continue
			}
			flush()
			comp, next, cerrs := parseComponent(lines, i, firstLine, indent)
			errs = append(errs, cerrs...)
			if comp != nil {
				nodes = append(nodes, mdxNode{comp: comp, line: lineNo})
			}
			i = next
			continue
		}
		if mdLine == 0 {
			mdLine = lineNo
		}
		md = append(md, ln.full...)
		i++
	}
	flush()
	return nodes, i, false, errs
}

// tagStart reports a line that starts, after at most three spaces, with <X
// or </X where X is a capital letter.
func tagStart(line []byte) (indent int, rest []byte, ok bool) {
	for indent < len(line) && indent < 4 && line[indent] == ' ' {
		indent++
	}
	if indent > 3 {
		return 0, nil, false
	}
	rest = line[indent:]
	if len(rest) >= 2 && rest[0] == '<' && isUpper(rest[1]) {
		return indent, rest, true
	}
	if len(rest) >= 3 && rest[0] == '<' && rest[1] == '/' && isUpper(rest[2]) {
		return indent, rest, true
	}
	return 0, nil, false
}

func isUpper(c byte) bool { return c >= 'A' && c <= 'Z' }

func isNameByte(c byte) bool {
	return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || c == '_' || c == '.'
}

func isAttrByte(c byte) bool { return isNameByte(c) || c == '-' || c == ':' }

func tagName(b []byte) string {
	n := 0
	for n < len(b) && isNameByte(b[n]) {
		n++
	}
	return string(b[:n])
}

// parseComponent parses the opening tag starting at lines[i] (which may span
// lines), then its children up to the matching close.
func parseComponent(lines []srcLine, i, firstLine, indent int) (*mdxComp, int, []mdxError) {
	startLine := firstLine + i
	c := &mdxComp{line: startLine, col: indent + 1}
	// Join the tag's lines so the scanner can run over one buffer while
	// still reporting positions per line.
	type pos struct{ line, col int }
	var buf []byte
	var at []pos
	j := i
	for ; j < len(lines); j++ {
		start := 0
		if j == i {
			start = indent
		}
		for k := start; k < len(lines[j].text); k++ {
			buf = append(buf, lines[j].text[k])
			at = append(at, pos{firstLine + j, k + 1})
		}
		buf = append(buf, '\n')
		at = append(at, pos{firstLine + j, len(lines[j].text) + 1})
		if bytes.Contains(lines[j].text, []byte(">")) && tagEnds(buf) {
			break
		}
	}
	errAt := func(k int, format string, args ...any) []mdxError {
		k = min(k, len(at)-1)
		return []mdxError{{at[k].line, at[k].col, fmt.Sprintf(format, args...)}}
	}
	if j == len(lines) {
		return nil, j, errAt(0, "opening tag is not closed with >")
	}
	k := 1
	c.name = tagName(buf[k:])
	k += len(c.name)
	selfClosing := false
	for {
		for k < len(buf) && (buf[k] == ' ' || buf[k] == '\t' || buf[k] == '\n') {
			k++
		}
		if k >= len(buf) {
			return nil, j + 1, errAt(0, "opening tag <%s is not closed with >", c.name)
		}
		if buf[k] == '>' {
			k++
			break
		}
		if buf[k] == '/' && k+1 < len(buf) && buf[k+1] == '>' {
			selfClosing = true
			k += 2
			break
		}
		start := k
		for k < len(buf) && isAttrByte(buf[k]) {
			k++
		}
		if k == start {
			return nil, j + 1, errAt(k, "<%s>: unexpected %q in tag", c.name, buf[k])
		}
		a := mdxAttr{name: string(buf[start:k]), line: at[start].line, col: at[start].col}
		if k >= len(buf) || buf[k] != '=' {
			return nil, j + 1, errAt(start, "<%s> attribute %s needs a quoted string value", c.name, a.name)
		}
		k++
		if k >= len(buf) || buf[k] != '"' && buf[k] != '\'' {
			return nil, j + 1, errAt(k, "<%s> attribute %s: values are quoted strings only", c.name, a.name)
		}
		q := buf[k]
		end := bytes.IndexByte(buf[k+1:], q)
		if end < 0 {
			return nil, j + 1, errAt(k, "<%s> attribute %s: unterminated string", c.name, a.name)
		}
		a.value = string(buf[k+1 : k+1+end])
		k += end + 2
		if slices.ContainsFunc(c.attrs, func(x mdxAttr) bool { return x.name == a.name }) {
			return nil, j + 1, errAt(start, "<%s> attribute %s is repeated", c.name, a.name)
		}
		c.attrs = append(c.attrs, a)
	}
	tail := strings.TrimSpace(string(buf[k:]))
	if selfClosing {
		if tail != "" {
			return nil, j + 1, errAt(k, "<%s />: text after a component tag must start on a new line", c.name)
		}
		return c, j + 1, nil
	}
	if tail != "" {
		closeTag := "</" + c.name + ">"
		if !strings.HasSuffix(tail, closeTag) {
			return nil, j + 1, errAt(k, "<%s>: content after the opening tag must start on the next line, or close with %s on the same line", c.name, closeTag)
		}
		inner := strings.TrimSuffix(tail, closeTag)
		c.children = []mdxNode{{md: []byte(inner + "\n"), line: at[k].line}}
		return c, j + 1, nil
	}
	children, next, closed, errs := parseNodes(lines, j+1, firstLine, c.name)
	if !closed {
		errs = append(errs, mdxError{startLine, indent + 1, fmt.Sprintf("<%s> is not closed: add </%s> on its own line", c.name, c.name)})
		return nil, next, errs
	}
	c.children = children
	return c, next, errs
}

// tagEnds reports whether buf holds a complete tag: a > outside quotes.
func tagEnds(buf []byte) bool {
	var q byte
	for _, c := range buf {
		switch {
		case q != 0:
			if c == q {
				q = 0
			}
		case c == '"' || c == '\'':
			q = c
		case c == '>':
			return true
		}
	}
	return false
}

func fenceOpen(line []byte) []byte {
	t := bytes.TrimLeft(line, " ")
	if len(line)-len(t) > 3 || len(t) < 3 || (t[0] != '`' && t[0] != '~') {
		return nil
	}
	n := 0
	for n < len(t) && t[n] == t[0] {
		n++
	}
	if n < 3 || (t[0] == '`' && bytes.IndexByte(t[n:], '`') >= 0) {
		return nil
	}
	return t[:n]
}

func isFenceClose(line, fence []byte) bool {
	t := bytes.TrimLeft(line, " ")
	if len(line)-len(t) > 3 {
		return false
	}
	n := 0
	for n < len(t) && t[n] == fence[0] {
		n++
	}
	return n >= len(fence) && len(bytes.TrimSpace(t[n:])) == 0
}
