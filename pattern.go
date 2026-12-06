package static

import (
	"fmt"
	"net/url"
	"regexp"
	"strings"
)

// pattern is a router path pattern compiled for matching and building:
// literal text, {name}, {name:constraint} and a final {name...} catch-all.
type pattern struct {
	raw   string
	parts []patternPart
	re    *regexp.Regexp
}

type patternPart struct {
	lit        string
	param      string
	constraint *regexp.Regexp
	catchAll   bool
}

func compilePattern(raw string) (*pattern, error) {
	p := &pattern{raw: raw}
	var re strings.Builder
	re.WriteString("^")
	rest := raw
	for rest != "" {
		i := strings.IndexByte(rest, '{')
		if i < 0 {
			p.parts = append(p.parts, patternPart{lit: rest})
			re.WriteString(regexp.QuoteMeta(rest))
			break
		}
		if i > 0 {
			p.parts = append(p.parts, patternPart{lit: rest[:i]})
			re.WriteString(regexp.QuoteMeta(rest[:i]))
		}
		end := closingBrace(rest, i)
		if end < 0 {
			return nil, fmt.Errorf("pattern %q: unclosed {", raw)
		}
		body := rest[i+1 : end]
		part := patternPart{}
		switch {
		case strings.HasSuffix(body, "..."):
			part.param, part.catchAll = strings.TrimSuffix(body, "..."), true
			re.WriteString("(.+)")
		default:
			name, expr, hasExpr := strings.Cut(body, ":")
			part.param = name
			if hasExpr {
				c, err := regexp.Compile("^(?:" + expr + ")$")
				if err != nil {
					return nil, fmt.Errorf("pattern %q: constraint on {%s}: %v", raw, name, err)
				}
				part.constraint = c
			}
			re.WriteString("([^/]+)")
		}
		p.parts = append(p.parts, part)
		rest = rest[end+1:]
	}
	re.WriteString("$")
	p.re = regexp.MustCompile(re.String())
	return p, nil
}

func closingBrace(s string, open int) int {
	depth := 0
	for j := open; j < len(s); j++ {
		switch s[j] {
		case '{':
			depth++
		case '}':
			depth--
			if depth == 0 {
				return j
			}
		}
	}
	return -1
}

func (p *pattern) hasParams() bool {
	for _, part := range p.parts {
		if part.param != "" {
			return true
		}
	}
	return false
}

// match reports whether the decoded URL path matches p.
func (p *pattern) match(path string) bool {
	m := p.re.FindStringSubmatch(path)
	if m == nil {
		return false
	}
	i := 1
	for _, part := range p.parts {
		if part.param == "" {
			continue
		}
		if part.constraint != nil && !part.constraint.MatchString(m[i]) {
			return false
		}
		i++
	}
	return true
}

// build fills p's parameters from params, as router.URL does for a named
// route.
func (p *pattern) build(params Params) (string, error) {
	var b strings.Builder
	used := 0
	for _, part := range p.parts {
		if part.param == "" {
			b.WriteString(part.lit)
			continue
		}
		v, ok := params[part.param]
		if !ok || v == "" {
			return "", fmt.Errorf("missing parameter %q", part.param)
		}
		used++
		if part.constraint != nil && !part.constraint.MatchString(v) {
			return "", fmt.Errorf("parameter %q value %q does not match its constraint", part.param, v)
		}
		if part.catchAll {
			segs := strings.Split(v, "/")
			for i, s := range segs {
				segs[i] = url.PathEscape(s)
			}
			b.WriteString(strings.Join(segs, "/"))
		} else {
			b.WriteString(url.PathEscape(v))
		}
	}
	if used != len(params) {
		for k := range params {
			if !p.hasParam(k) {
				return "", fmt.Errorf("unknown parameter %q", k)
			}
		}
	}
	return b.String(), nil
}

func (p *pattern) hasParam(name string) bool {
	for _, part := range p.parts {
		if part.param == name {
			return true
		}
	}
	return false
}
