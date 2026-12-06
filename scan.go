package static

import (
	"bytes"
	"regexp"
	"strings"

	"golang.org/x/net/html"
)

// rawAttr is one attribute of a start tag, with byte offsets into the raw tag
// so a pass can drop or replace it and leave every other byte alone.
type rawAttr struct {
	name       string // lower-case
	val        string // entity-decoded
	start, end int    // the attribute, including its leading whitespace
	valStart   int    // -1 when the attribute has no value
	valEnd     int
}

func isSpace(c byte) bool { return c == ' ' || c == '\t' || c == '\n' || c == '\r' || c == '\f' }

func rawAttrs(raw []byte) []rawAttr {
	i := 1
	for i < len(raw) && !isSpace(raw[i]) && raw[i] != '>' && raw[i] != '/' {
		i++
	}
	var out []rawAttr
	for i < len(raw) {
		ws := i
		for i < len(raw) && (isSpace(raw[i]) || raw[i] == '/') {
			i++
		}
		if i >= len(raw) || raw[i] == '>' {
			break
		}
		ns := i
		for i < len(raw) && !isSpace(raw[i]) && raw[i] != '=' && raw[i] != '>' && !(raw[i] == '/' && i+1 < len(raw) && raw[i+1] == '>') {
			i++
		}
		a := rawAttr{name: strings.ToLower(string(raw[ns:i])), start: ws, valStart: -1}
		j := i
		for j < len(raw) && isSpace(raw[j]) {
			j++
		}
		if j < len(raw) && raw[j] == '=' {
			j++
			for j < len(raw) && isSpace(raw[j]) {
				j++
			}
			if j < len(raw) && (raw[j] == '"' || raw[j] == '\'') {
				q := raw[j]
				k := bytes.IndexByte(raw[j+1:], q)
				if k < 0 {
					k = len(raw) - j - 1
				}
				a.valStart, a.valEnd = j+1, j+1+k
				i = min(j+1+k+1, len(raw))
			} else {
				k := j
				for k < len(raw) && !isSpace(raw[k]) && raw[k] != '>' {
					k++
				}
				a.valStart, a.valEnd = j, k
				i = k
			}
			a.val = html.UnescapeString(string(raw[a.valStart:a.valEnd]))
		}
		a.end = i
		out = append(out, a)
	}
	return out
}

func attrVal(attrs []rawAttr, name string) (string, bool) {
	for _, a := range attrs {
		if a.name == name {
			return a.val, true
		}
	}
	return "", false
}

func tagName(raw []byte) string {
	i := 1
	for i < len(raw) && !isSpace(raw[i]) && raw[i] != '>' && raw[i] != '/' {
		i++
	}
	return strings.ToLower(string(raw[1:i]))
}

var urlAttrs = map[string]bool{"href": true, "src": true, "poster": true}

var (
	cssURL    = regexp.MustCompile(`url\(\s*(?:"([^"]*)"|'([^']*)'|([^)'"\s]+))\s*\)`)
	cssImport = regexp.MustCompile(`@import\s+(?:"([^"]+)"|'([^']+)')`)
	// jsRootPath finds a quoted root-relative path in inline script text.
	jsRootPath = regexp.MustCompile("[\"'`](/[A-Za-z0-9_\\-.~][^\"'`\\s]*)[\"'`]")
)

func cssRefs(css string) []string {
	var out []string
	for _, m := range cssURL.FindAllStringSubmatch(css, -1) {
		out = append(out, m[1]+m[2]+m[3])
	}
	for _, m := range cssImport.FindAllStringSubmatch(css, -1) {
		out = append(out, m[1]+m[2])
	}
	return out
}

func srcsetRefs(v string) []string {
	var out []string
	for c := range strings.SplitSeq(v, ",") {
		if f := strings.Fields(c); len(f) > 0 {
			out = append(out, f[0])
		}
	}
	return out
}

type htmlFacts struct {
	refs      []string
	ids       map[string]bool
	noindex   bool
	canonical string
	modified  string
	live      bool
	csrfForms []string
	jsPaths   []string
	roots     []liveRoot
}

// liveRoot is the data-f-* state of one Live root element.
type liveRoot struct {
	sid, endpoint, fp, proto, build string
	csrf                            bool
}

// csrfFields are hidden form fields that only a server can check.
var csrfFields = map[string]bool{"_csrf": true, "csrf_token": true, "_token": true, "authenticity_token": true}

func scanHTML(body []byte) htmlFacts {
	f := htmlFacts{ids: map[string]bool{}}
	z := html.NewTokenizer(bytes.NewReader(body))
	var inScript, inStyle bool
	var form struct {
		open   bool
		post   bool
		action string
	}
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return f
		case html.TextToken:
			switch {
			case inStyle:
				f.refs = append(f.refs, cssRefs(string(z.Raw()))...)
			case inScript:
				for _, m := range jsRootPath.FindAllStringSubmatch(string(z.Raw()), -1) {
					f.jsPaths = append(f.jsPaths, m[1])
				}
			}
		case html.EndTagToken:
			name, _ := z.TagName()
			switch string(name) {
			case "script":
				inScript = false
			case "style":
				inStyle = false
			case "form":
				form.open = false
			}
		case html.StartTagToken, html.SelfClosingTagToken:
			raw := z.Raw()
			name := tagName(raw)
			attrs := rawAttrs(raw)
			for _, a := range attrs {
				switch {
				case a.name == "id" || (a.name == "name" && name == "a"):
					f.ids[a.val] = true
				case urlAttrs[a.name] && a.val != "":
					f.refs = append(f.refs, a.val)
				case a.name == "srcset":
					f.refs = append(f.refs, srcsetRefs(a.val)...)
				case a.name == "style":
					f.refs = append(f.refs, cssRefs(a.val)...)
				case a.name == "data-f-live":
					f.live = true
				}
			}
			if _, ok := attrVal(attrs, "data-f-live"); ok {
				var lr liveRoot
				lr.sid, _ = attrVal(attrs, "data-f-sid")
				lr.endpoint, _ = attrVal(attrs, "data-f-endpoint")
				lr.fp, _ = attrVal(attrs, "data-f-fp")
				lr.proto, _ = attrVal(attrs, "data-f-proto")
				lr.build, _ = attrVal(attrs, "data-f-build")
				_, lr.csrf = attrVal(attrs, "data-f-csrf")
				f.roots = append(f.roots, lr)
			}
			switch name {
			case "script":
				typ, _ := attrVal(attrs, "type")
				_, hasSrc := attrVal(attrs, "src")
				inScript = tt == html.StartTagToken && ((!hasSrc && isJSType(typ)) || isDataBlock(typ))
			case "style":
				inStyle = tt == html.StartTagToken
			case "meta":
				n, _ := attrVal(attrs, "name")
				prop, _ := attrVal(attrs, "property")
				content, _ := attrVal(attrs, "content")
				if strings.EqualFold(n, "robots") && strings.Contains(strings.ToLower(content), "noindex") {
					f.noindex = true
				}
				if prop == "article:modified_time" {
					f.modified = content
				}
			case "link":
				rel, _ := attrVal(attrs, "rel")
				if hasToken(rel, "canonical") {
					f.canonical, _ = attrVal(attrs, "href")
				}
			case "form":
				method, _ := attrVal(attrs, "method")
				action, _ := attrVal(attrs, "action")
				form.open, form.post, form.action = true, strings.EqualFold(method, "post"), action
			case "input":
				typ, _ := attrVal(attrs, "type")
				n, _ := attrVal(attrs, "name")
				if form.open && form.post && strings.EqualFold(typ, "hidden") && csrfFields[n] {
					f.csrfForms = append(f.csrfForms, form.action)
				}
			}
		}
	}
}

func hasToken(list, tok string) bool {
	for f := range strings.FieldsSeq(strings.ToLower(list)) {
		if f == tok {
			return true
		}
	}
	return false
}

// isJSType reports whether a script type attribute runs code, so CSP
// script-src applies to it.
func isJSType(t string) bool {
	t = strings.ToLower(strings.TrimSpace(t))
	if i := strings.IndexByte(t, ';'); i >= 0 {
		t = strings.TrimSpace(t[:i])
	}
	switch t {
	case "", "module", "importmap", "speculationrules", "text/javascript", "application/javascript",
		"text/ecmascript", "application/ecmascript", "application/x-javascript", "text/jscript":
		return true
	}
	return false
}

// isDataBlock reports a JSON data block such as application/ld+json, whose
// text is still scanned for root-relative paths (S010).
func isDataBlock(t string) bool {
	t = strings.ToLower(strings.TrimSpace(t))
	return strings.HasSuffix(t, "json")
}
