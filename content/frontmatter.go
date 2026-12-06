package content

import (
	"bytes"
	"errors"
	"fmt"
	"io"
	"reflect"
	"regexp"
	"strconv"
	"strings"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/fletch/router"
	"github.com/pelletier/go-toml/v2"
	"gopkg.in/yaml.v3"
)

type fmKind int

const (
	fmNone fmKind = iota
	fmYAML
	fmTOML
)

// frontmatter is the result of splitting a file. line is the 1-based line
// of the first frontmatter line (the one after the opening delimiter);
// bodyLine is the line the body starts on.
type frontmatter struct {
	kind     fmKind
	data     []byte
	line     int
	body     []byte
	bodyLine int
}

var errUnclosed = errors.New("frontmatter is not closed")

// splitFrontmatter separates a leading --- (YAML) or +++ (TOML) block from
// the body. A file with neither has no frontmatter.
func splitFrontmatter(src []byte) (frontmatter, error) {
	src = bytes.TrimPrefix(src, []byte("\xef\xbb\xbf"))
	first, rest, _ := cutLine(src)
	var kind fmKind
	switch string(bytes.TrimRight(first, " \t")) {
	case "---":
		kind = fmYAML
	case "+++":
		kind = fmTOML
	default:
		return frontmatter{body: src, bodyLine: 1}, nil
	}
	delim := bytes.TrimRight(first, " \t")
	off := len(src) - len(rest)
	line := 2
	for len(rest) > 0 {
		l, next, _ := cutLine(rest)
		if bytes.Equal(bytes.TrimRight(l, " \t"), delim) {
			start := len(src) - len(rest)
			return frontmatter{kind: kind, data: src[off:start], line: 2, body: next, bodyLine: line + 1}, nil
		}
		rest = next
		line++
	}
	return frontmatter{}, errUnclosed
}

// cutLine returns the first line of b without its \n or \r\n, and the rest.
func cutLine(b []byte) (line, rest []byte, found bool) {
	line, rest, found = bytes.Cut(b, []byte("\n"))
	return bytes.TrimSuffix(line, []byte("\r")), rest, found
}

// decodeMeta decodes and validates fm into meta, returning a diagnostic per
// problem with positions in file.
func decodeMeta(file string, fm frontmatter, meta any) []ax.Diagnostic {
	var pos func(key string) (line, col int, val string, ok bool)
	var ds []ax.Diagnostic
	switch fm.kind {
	case fmYAML:
		ds, pos = decodeYAML(file, fm, meta)
	case fmTOML:
		ds, pos = decodeTOML(file, fm, meta)
	default:
		pos = func(string) (int, int, string, bool) { return 0, 0, "", false }
	}
	if len(ds) > 0 {
		return ds
	}
	delimLine := max(fm.line-1, 1)
	t := reflect.TypeOf(meta).Elem()
	for _, be := range router.ValidateStruct(meta) {
		key := metaKey(t, be.Field)
		if line, col, val, ok := pos(key); ok {
			ds = append(ds, diag(CodeFrontmatter, file, line, col, "%s: %s %s", key, val, be.Msg))
		} else {
			ds = append(ds, diag(CodeFrontmatter, file, delimLine, 1, "%s %s", key, be.Msg))
		}
	}
	if v, ok := meta.(interface{ Validate() error }); ok && len(ds) == 0 {
		if err := v.Validate(); err != nil {
			ds = append(ds, diag(CodeFrontmatter, file, delimLine, 1, "%v", err))
		}
	}
	return ds
}

var yamlLineRe = regexp.MustCompile(`^(?:yaml: )?line (\d+): (.*)$`)
var yamlUnknownRe = regexp.MustCompile(`^field (\S+) not found in type `)

func decodeYAML(file string, fm frontmatter, meta any) ([]ax.Diagnostic, func(string) (int, int, string, bool)) {
	var root yaml.Node
	if err := yaml.Unmarshal(fm.data, &root); err != nil {
		line, msg := 1, strings.TrimPrefix(err.Error(), "yaml: ")
		if m := yamlLineRe.FindStringSubmatch(err.Error()); m != nil {
			line, _ = strconv.Atoi(m[1])
			msg = m[2]
		}
		return []ax.Diagnostic{diag(CodeFrontmatter, file, fm.line+line-1, 1, "%s", msg)}, nil
	}
	var top *yaml.Node
	if len(root.Content) == 1 && root.Content[0].Kind == yaml.MappingNode {
		top = root.Content[0]
	}
	pos := func(key string) (int, int, string, bool) {
		if top == nil {
			return 0, 0, "", false
		}
		for i := 0; i+1 < len(top.Content); i += 2 {
			if top.Content[i].Value == key {
				v := top.Content[i+1]
				return fm.line + v.Line - 1, v.Column, yamlRepr(v), true
			}
		}
		return 0, 0, "", false
	}
	if len(bytes.TrimSpace(fm.data)) > 0 && top == nil {
		return []ax.Diagnostic{diag(CodeFrontmatter, file, fm.line, 1, "frontmatter must be a mapping of keys to values")}, pos
	}
	dec := yaml.NewDecoder(bytes.NewReader(fm.data))
	dec.KnownFields(true)
	err := dec.Decode(meta)
	if err == nil || errors.Is(err, io.EOF) {
		return nil, pos
	}
	var te *yaml.TypeError
	if !errors.As(err, &te) {
		return []ax.Diagnostic{diag(CodeFrontmatter, file, fm.line, 1, "%v", err)}, pos
	}
	var ds []ax.Diagnostic
	for _, e := range te.Errors {
		m := yamlLineRe.FindStringSubmatch(e)
		if m == nil {
			ds = append(ds, diag(CodeFrontmatter, file, fm.line, 1, "%s", e))
			continue
		}
		n, _ := strconv.Atoi(m[1])
		key, val := yamlAtLine(top, n)
		line, col, msg := fm.line+n-1, 1, m[2]
		if u := yamlUnknownRe.FindStringSubmatch(msg); u != nil {
			if key != nil {
				col = key.Column
			}
			msg = fmt.Sprintf("unknown key %q", u[1])
		} else if key != nil && val != nil {
			line, col = fm.line+val.Line-1, val.Column
			msg = key.Value + ": " + msg
		}
		ds = append(ds, diag(CodeFrontmatter, file, line, col, "%s", msg))
	}
	return ds, pos
}

// yamlAtLine finds the key and value nodes of the mapping entry on line n,
// searching nested mappings too.
func yamlAtLine(n *yaml.Node, line int) (key, val *yaml.Node) {
	if n == nil {
		return nil, nil
	}
	if n.Kind == yaml.MappingNode {
		for i := 0; i+1 < len(n.Content); i += 2 {
			if n.Content[i].Line == line {
				return n.Content[i], n.Content[i+1]
			}
		}
	}
	for _, c := range n.Content {
		if k, v := yamlAtLine(c, line); k != nil {
			return k, v
		}
	}
	return nil, nil
}

func yamlRepr(v *yaml.Node) string {
	if v.Kind == yaml.ScalarNode {
		if v.Tag == "!!str" {
			return strconv.Quote(v.Value)
		}
		return v.Value
	}
	return "value"
}

var tomlKeyRe = regexp.MustCompile(`^([ \t]*)("?)([A-Za-z0-9_-]+)("?)[ \t]*=[ \t]*`)

func decodeTOML(file string, fm frontmatter, meta any) ([]ax.Diagnostic, func(string) (int, int, string, bool)) {
	lines := strings.Split(string(fm.data), "\n")
	pos := func(key string) (int, int, string, bool) {
		for i, l := range lines {
			l = strings.TrimSuffix(l, "\r")
			if strings.HasPrefix(strings.TrimSpace(l), "[") {
				break
			}
			if m := tomlKeyRe.FindStringSubmatchIndex(l); m != nil && l[m[6]:m[7]] == key {
				return fm.line + i, m[1] + 1, strings.TrimSpace(l[m[1]:]), true
			}
		}
		return 0, 0, "", false
	}
	dec := toml.NewDecoder(bytes.NewReader(fm.data))
	dec.DisallowUnknownFields()
	err := dec.Decode(meta)
	if err == nil {
		return nil, pos
	}
	var sm *toml.StrictMissingError
	if errors.As(err, &sm) {
		var ds []ax.Diagnostic
		for _, e := range sm.Errors {
			row, col := e.Position()
			ds = append(ds, diag(CodeFrontmatter, file, fm.line+row-1, col, "unknown key %q", strings.Join(e.Key(), ".")))
		}
		return ds, pos
	}
	var de *toml.DecodeError
	if errors.As(err, &de) {
		row, col := de.Position()
		return []ax.Diagnostic{diag(CodeFrontmatter, file, fm.line+row-1, col, "%s", strings.TrimPrefix(de.Error(), "toml: "))}, pos
	}
	return []ax.Diagnostic{diag(CodeFrontmatter, file, fm.line, 1, "%s", strings.TrimPrefix(err.Error(), "toml: "))}, pos
}

// metaKey maps a router.BindError field name (a json tag or the Go name) to
// the frontmatter key of that field.
func metaKey(t reflect.Type, bindName string) string {
	for _, f := range visibleFields(t) {
		if bindTagName(f) == bindName {
			return fieldKey(f)
		}
	}
	return bindName
}

func visibleFields(t reflect.Type) []reflect.StructField {
	if t.Kind() != reflect.Struct {
		return nil
	}
	var out []reflect.StructField
	for _, f := range reflect.VisibleFields(t) {
		if f.IsExported() && !f.Anonymous {
			out = append(out, f)
		}
	}
	return out
}

// bindTagName is the name router.ValidateStruct reports a field under.
func bindTagName(f reflect.StructField) string {
	for _, k := range []string{"form", "query", "path", "json"} {
		if v, ok := f.Tag.Lookup(k); ok {
			if name, _, _ := strings.Cut(v, ","); name != "" && name != "-" {
				return name
			}
		}
	}
	return f.Name
}

// fieldKey is the frontmatter key of f: its yaml tag, then its toml tag,
// then the lowercased Go name, as yaml.v3 does.
func fieldKey(f reflect.StructField) string {
	for _, k := range []string{"yaml", "toml"} {
		if v, ok := f.Tag.Lookup(k); ok {
			if name, _, _ := strings.Cut(v, ","); name != "" && name != "-" {
				return name
			}
		}
	}
	return strings.ToLower(f.Name)
}

func metaFieldIndex(t reflect.Type, field string) []int {
	for _, f := range visibleFields(t) {
		if fieldKey(f) == field || f.Name == field {
			return f.Index
		}
	}
	return nil
}
