package static

import (
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strconv"
	"strings"
)

// PreviewOptions configure Preview.
type PreviewOptions struct {
	// Target is the host to emulate: "cloudflare" (default) or "plain".
	Target string
	// Base is the path prefix the site is served under.
	Base string
	// Slash is the export's policy; it picks Cloudflare's html_handling.
	Slash SlashPolicy
}

// Preview returns a handler that serves an export the way its host would:
// for Cloudflare, _redirects, _headers, html_handling and the 404.html page.
// It is the production behavior, not a plain file server.
func Preview(fsys fs.FS, o PreviewOptions) (http.Handler, error) {
	if _, err := TargetByName(o.Target); err != nil {
		return nil, err
	}
	h := &previewHandler{fsys: fsys, base: normalizeBase(o.Base), slash: o.Slash, plain: o.Target == "plain"}
	if !h.plain {
		if b, err := fs.ReadFile(fsys, "_redirects"); err == nil {
			for _, f := range parseRedirectLines(b) {
				status := http.StatusFound
				if len(f) > 2 {
					if n, err := strconv.Atoi(f[2]); err == nil {
						status = n
					}
				}
				h.redirects = append(h.redirects, previewRedirect{from: f[0], to: f[1], status: status})
			}
		}
		if b, err := fs.ReadFile(fsys, "_headers"); err == nil {
			h.headers = parseHeaderBlocks(b)
		}
	}
	return h, nil
}

type previewRedirect struct {
	from, to string
	status   int
}

type previewHandler struct {
	fsys      fs.FS
	base      string
	slash     SlashPolicy
	plain     bool
	redirects []previewRedirect
	headers   []headerBlock
}

func (h *previewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	full := r.URL.Path
	for _, rd := range h.redirects {
		if to, ok := matchRedirect(rd.from, rd.to, full); ok {
			if r.URL.RawQuery != "" && !strings.Contains(to, "?") {
				to += "?" + r.URL.RawQuery
			}
			http.Redirect(w, r, to, rd.status)
			return
		}
	}
	p, ok := strings.CutPrefix(full, h.base)
	if !ok || (p != "" && p[0] != '/') {
		h.notFound(w, r)
		return
	}
	p = cmpOr(p, "/")
	if !h.plain && hostFileNames[strings.TrimPrefix(p, "/")] {
		h.notFound(w, r)
		return
	}
	file, redirect := h.resolve(p)
	if redirect != "" {
		http.Redirect(w, r, h.base+redirect, http.StatusTemporaryRedirect)
		return
	}
	if file == "" {
		h.notFound(w, r)
		return
	}
	h.serve(w, r, file, http.StatusOK)
}

func (h *previewHandler) exists(name string) bool {
	st, err := fs.Stat(h.fsys, name)
	return err == nil && !st.IsDir()
}

// resolve maps a URL path to a file the way Cloudflare's html_handling does:
// drop-trailing-slash for Never, force-trailing-slash for Always.
func (h *previewHandler) resolve(p string) (file, redirect string) {
	rel := strings.TrimPrefix(p, "/")
	if p == "/" {
		if h.exists("index.html") {
			return "index.html", ""
		}
		return "", ""
	}
	if !strings.HasSuffix(rel, ".html") && !strings.HasSuffix(rel, "/") && h.exists(rel) {
		return rel, ""
	}
	if h.plain {
		t := strings.TrimSuffix(rel, "/")
		for _, c := range []string{rel, t + ".html", t + "/index.html"} {
			if h.exists(c) {
				return c, ""
			}
		}
		return "", ""
	}
	stem := strings.TrimSuffix(rel, "/")
	if s, ok := strings.CutSuffix(stem, ".html"); ok {
		stem = strings.TrimSuffix(s, "/index")
		if s == "index" {
			stem = ""
		}
	}
	var target string
	switch {
	case h.exists(stem + ".html"):
		target = stem + ".html"
	case h.exists(path.Join(stem, "index.html")):
		target = path.Join(stem, "index.html")
	default:
		return "", ""
	}
	canonical := "/" + stem
	if h.slash == Always && stem != "" {
		canonical += "/"
	}
	if p != canonical {
		return "", canonical
	}
	return target, ""
}

func matchRedirect(from, to, p string) (string, bool) {
	if pre, ok := strings.CutSuffix(from, "*"); ok {
		rest, ok := strings.CutPrefix(p, pre)
		if !ok {
			return "", false
		}
		return strings.ReplaceAll(to, ":splat", rest), true
	}
	fs, ps := strings.Split(from, "/"), strings.Split(p, "/")
	if len(fs) != len(ps) {
		return "", false
	}
	for i := range fs {
		if name, ok := strings.CutPrefix(fs[i], ":"); ok && ps[i] != "" {
			to = strings.ReplaceAll(to, ":"+name, ps[i])
			continue
		}
		if fs[i] != ps[i] {
			return "", false
		}
	}
	return to, true
}

func matchHeaderPath(pat, p string) bool {
	if pre, ok := strings.CutSuffix(pat, "*"); ok {
		return strings.HasPrefix(p, pre)
	}
	fs, ps := strings.Split(pat, "/"), strings.Split(p, "/")
	if len(fs) != len(ps) {
		return false
	}
	for i := range fs {
		if !strings.HasPrefix(fs[i], ":") && fs[i] != ps[i] {
			return false
		}
	}
	return true
}

func (h *previewHandler) notFound(w http.ResponseWriter, r *http.Request) {
	dir := path.Dir(strings.TrimPrefix(strings.TrimPrefix(r.URL.Path, h.base), "/"))
	for {
		c := path.Join(dir, "404.html")
		if h.exists(c) {
			h.serve(w, r, c, http.StatusNotFound)
			return
		}
		if dir == "." || dir == "/" {
			break
		}
		dir = path.Dir(dir)
	}
	http.NotFound(w, r)
}

func (h *previewHandler) serve(w http.ResponseWriter, r *http.Request, file string, status int) {
	data, err := fs.ReadFile(h.fsys, file)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	ct := mime.TypeByExtension(path.Ext(file))
	if ct == "" {
		ct = http.DetectContentType(data)
	}
	w.Header().Set("Content-Type", ct)
	for _, blk := range h.headers {
		if !matchHeaderPath(blk.path, r.URL.Path) {
			continue
		}
		for _, hd := range blk.headers {
			if name, ok := strings.CutPrefix(hd.Name, "! "); ok {
				w.Header().Del(name)
				continue
			}
			w.Header().Add(hd.Name, hd.Value)
		}
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
