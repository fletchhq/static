package static

import (
	"encoding/json"
	"io/fs"
	"net/http"
	"path"
	"regexp"
	"strings"
)

// vercelPreview emulates Vercel for one of the two layouts the target
// writes: the Build Output API (.vercel/output) or plain files with a
// vercel.json.
type vercelPreview struct {
	// Build Output API: routes run in order, then the filesystem, then the
	// routes after { "handle": "filesystem" }.
	pre, post []compiledRoute
	// byURL maps a URL path without the leading slash to a file that an
	// override moved, and moved lists those files.
	byURL map[string]string
	moved map[string]bool

	// vercel.json
	json      bool
	cleanURLs bool
	slash     bool
	redirects []jsonRedirect
	headers   []jsonHeader
	rewrites  []jsonRedirect
}

type compiledRoute struct {
	re *regexp.Regexp
	vercelRoute
}

type jsonRedirect struct {
	re     *regexp.Regexp
	names  []string
	dest   string
	status int
}

type jsonHeader struct {
	re      *regexp.Regexp
	headers []vercelJSONHeader
}

func (h *previewHandler) initVercel() error {
	v := &vercelPreview{byURL: map[string]string{}, moved: map[string]bool{}}
	h.vercel = v
	if b, err := fs.ReadFile(h.fsys, vercelConfigFile); err == nil {
		sub, err := fs.Sub(h.fsys, vercelStaticDir)
		if err != nil {
			return err
		}
		h.fsys = sub
		var cfg vercelOutput
		if err := json.Unmarshal(b, &cfg); err != nil {
			return err
		}
		for file, o := range cfg.Overrides {
			v.byURL[o.Path] = file
			v.moved[file] = true
		}
		after := false
		for _, rt := range cfg.Routes {
			if rt.Handle == "filesystem" {
				after = true
				continue
			}
			c := compiledRoute{vercelRoute: rt}
			if rt.Src != "" {
				re, err := regexp.Compile(anchor(rt.Src))
				if err != nil {
					return err
				}
				c.re = re
			}
			if after {
				v.post = append(v.post, c)
			} else {
				v.pre = append(v.pre, c)
			}
		}
		return nil
	}
	v.json = true
	b, err := fs.ReadFile(h.fsys, vercelJSONFileName)
	if err != nil {
		return nil
	}
	var cfg vercelJSONDoc
	if err := json.Unmarshal(b, &cfg); err != nil {
		return err
	}
	v.cleanURLs, v.slash = cfg.CleanURLs, cfg.TrailingSlash
	for _, r := range cfg.Redirects {
		re, names, err := vercelSourceRegexp(r.Source)
		if err != nil {
			return err
		}
		v.redirects = append(v.redirects, jsonRedirect{re: re, names: names, dest: r.Destination, status: r.StatusCode})
	}
	for _, rw := range cfg.Rewrites {
		if !strings.HasPrefix(rw.Destination, "/") {
			continue
		}
		re, names, err := vercelSourceRegexp(rw.Source)
		if err != nil {
			return err
		}
		v.rewrites = append(v.rewrites, jsonRedirect{re: re, names: names, dest: rw.Destination})
	}
	for _, hd := range cfg.Headers {
		re, _, err := vercelSourceRegexp(hd.Source)
		if err != nil {
			return err
		}
		v.headers = append(v.headers, jsonHeader{re: re, headers: hd.Headers})
	}
	return nil
}

func anchor(src string) string {
	if !strings.HasPrefix(src, "^") {
		src = "^" + src
	}
	if !strings.HasSuffix(src, "$") {
		src += "$"
	}
	return src
}

// vercelSourceRegexp compiles a vercel.json source: :name matches a
// segment, :name* the rest, and (regexp) groups are kept. names lists the
// capture groups in order, empty for an unnamed one.
func vercelSourceRegexp(src string) (*regexp.Regexp, []string, error) {
	var re strings.Builder
	var names []string
	re.WriteByte('^')
	for i := 0; i < len(src); {
		switch c := src[i]; {
		case c == '(':
			end := strings.IndexByte(src[i:], ')')
			if end < 0 {
				end = len(src) - i - 1
			}
			re.WriteString(src[i : i+end+1])
			names = append(names, "")
			i += end + 1
		case c == ':' && i+1 < len(src) && isLetter(src[i+1]):
			j := i + 1
			for j < len(src) && (isLetter(src[j]) || src[j] >= '0' && src[j] <= '9' || src[j] == '_') {
				j++
			}
			names = append(names, src[i+1:j])
			switch {
			case j < len(src) && src[j] == '*':
				re.WriteString("(.*)")
				j++
			case j < len(src) && src[j] == '+':
				re.WriteString("(.+)")
				j++
			default:
				re.WriteString("([^/]+)")
			}
			i = j
		default:
			re.WriteString(regexp.QuoteMeta(string(c)))
			i++
		}
	}
	re.WriteByte('$')
	r, err := regexp.Compile(re.String())
	return r, names, err
}

func isLetter(c byte) bool { return c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' }

var destParam = regexp.MustCompile(`:[A-Za-z]\w*\*?`)

func fillDest(dest string, names, groups []string) string {
	return destParam.ReplaceAllStringFunc(dest, func(m string) string {
		name := strings.TrimSuffix(m[1:], "*")
		for i, n := range names {
			if n == name && i < len(groups) {
				return groups[i]
			}
		}
		return m
	})
}

func (h *previewHandler) serveVercel(w http.ResponseWriter, r *http.Request) {
	if h.vercel.json {
		h.serveVercelJSON(w, r)
		return
	}
	v := h.vercel
	p := r.URL.Path
	hdr := http.Header{}
	redirect := func(status int, to string) {
		for k, vals := range hdr {
			w.Header()[k] = vals
		}
		http.Redirect(w, r, to, status)
	}
	for _, rt := range v.pre {
		m := rt.re.FindStringSubmatchIndex(p)
		if m == nil {
			continue
		}
		expand := func(s string) string { return string(rt.re.ExpandString(nil, s, p, m)) }
		for k, val := range rt.Headers {
			if k == "Location" && rt.Status >= 300 && rt.Status < 400 {
				redirect(rt.Status, appendQuery(expand(val), r.URL.RawQuery))
				return
			}
			hdr.Set(k, expand(val))
		}
		if rt.Dest != "" {
			p = expand(rt.Dest)
			if !rt.Continue {
				break
			}
		}
	}
	rest, inBase := strings.CutPrefix(p, h.base)
	if inBase && (rest == "" || rest[0] == '/') {
		if file := v.file(h, cmpOr(rest, "/")); file != "" {
			h.serve(w, r, file, http.StatusOK, hdr)
			return
		}
	}
	for _, rt := range v.post {
		if rt.re != nil && !rt.re.MatchString(r.URL.Path) {
			continue
		}
		if rt.Dest != "" && h.exists(strings.TrimPrefix(rt.Dest, "/")) {
			h.serve(w, r, strings.TrimPrefix(rt.Dest, "/"), cmpOrInt(rt.Status, http.StatusOK), hdr)
			return
		}
	}
	http.NotFound(w, r)
}

func cmpOrInt(a, b int) int {
	if a != 0 {
		return a
	}
	return b
}

func appendQuery(to, q string) string {
	if q == "" || strings.Contains(to, "?") {
		return to
	}
	return to + "?" + q
}

// file finds the file that answers p. A file that an override moved answers
// only at its new path, and a directory index answers its directory.
func (v *vercelPreview) file(h *previewHandler, p string) string {
	rel := strings.TrimPrefix(p, "/")
	if p == "/" {
		if h.exists("index.html") {
			return "index.html"
		}
		return ""
	}
	if !strings.HasSuffix(rel, "/") {
		if f, ok := v.byURL[rel]; ok && h.exists(f) {
			return f
		}
		if h.exists(rel) && !v.moved[rel] {
			return rel
		}
	}
	if c := path.Join(rel, "index.html"); h.exists(c) {
		return c
	}
	return ""
}

func (h *previewHandler) serveVercelJSON(w http.ResponseWriter, r *http.Request) {
	v := h.vercel
	p := r.URL.Path
	for _, rd := range v.redirects {
		m := rd.re.FindStringSubmatch(p)
		if m == nil {
			continue
		}
		http.Redirect(w, r, appendQuery(fillDest(rd.dest, rd.names, m[1:]), r.URL.RawQuery), rd.status)
		return
	}
	rest, inBase := strings.CutPrefix(p, h.base)
	if !inBase || (rest != "" && rest[0] != '/') {
		h.notFound(w, r)
		return
	}
	rest = cmpOr(rest, "/")
	file, canonical := v.resolveJSON(h, rest)
	if canonical != "" {
		http.Redirect(w, r, h.base+canonical, http.StatusPermanentRedirect)
		return
	}
	hdr := http.Header{}
	for _, hd := range v.headers {
		if hd.re.MatchString(p) {
			for _, kv := range hd.headers {
				hdr.Set(kv.Key, kv.Value)
			}
		}
	}
	for _, rw := range v.rewrites {
		if m := rw.re.FindStringSubmatch(p); file == "" && m != nil {
			if f := strings.TrimPrefix(fillDest(rw.dest, rw.names, m[1:]), "/"); h.exists(f) {
				file = f
			}
		}
	}
	if file == "" {
		if h.exists("404.html") {
			h.serve(w, r, "404.html", http.StatusNotFound, hdr)
			return
		}
		http.NotFound(w, r)
		return
	}
	h.serve(w, r, file, http.StatusOK, hdr)
}

// resolveJSON applies cleanUrls and trailingSlash: with cleanUrls, x.html
// answers /x and /x.html moves there; trailingSlash picks /x or /x/.
func (v *vercelPreview) resolveJSON(h *previewHandler, p string) (file, redirect string) {
	if p == "/" {
		if h.exists("index.html") {
			return "index.html", ""
		}
		return "", ""
	}
	rel := strings.TrimPrefix(p, "/")
	stem := strings.TrimSuffix(rel, "/")
	canonical := func(stem string) string {
		if stem == "" {
			return "/"
		}
		if v.slash {
			return "/" + stem + "/"
		}
		return "/" + stem
	}
	if v.cleanURLs {
		if s, ok := strings.CutSuffix(rel, ".html"); ok && h.exists(rel) {
			if path.Base(rel) == "index.html" {
				s = strings.TrimSuffix(strings.TrimSuffix(s, "index"), "/")
			}
			return "", canonical(s)
		}
	}
	var page string
	switch {
	case !strings.HasSuffix(rel, "/") && h.exists(rel) && (!v.cleanURLs || !strings.HasSuffix(rel, ".html")):
		return rel, ""
	case v.cleanURLs && h.exists(stem+".html"):
		page = stem + ".html"
	case h.exists(path.Join(stem, "index.html")):
		page = path.Join(stem, "index.html")
	default:
		return "", ""
	}
	if v.cleanURLs && p != canonical(stem) {
		return "", canonical(stem)
	}
	return page, ""
}
