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
	// Target is the host to emulate: "cloudflare" (default), "vercel",
	// "netlify", "github-pages" or "plain".
	Target string
	// Base is the path prefix the site is served under.
	Base string
	// Slash is the export's policy; it picks Cloudflare's html_handling.
	Slash SlashPolicy
	// Backend overrides the backend of a split export's _fletch/static.json
	// for the paths the host proxies.
	Backend string
}

// Preview returns a handler that serves an export the way its host would:
// Cloudflare and Netlify run _redirects, _headers and their URL handling;
// Vercel runs .vercel/output/config.json (or vercel.json); GitHub Pages
// serves files, clean .html URLs and the redirect stubs; plain serves files.
// All answer misses with 404.html. It is the production behavior, not a
// plain file server.
func Preview(fsys fs.FS, o PreviewOptions) (http.Handler, error) {
	t, err := TargetByName(o.Target)
	if err != nil {
		return nil, err
	}
	h := &previewHandler{fsys: fsys, base: normalizeBase(o.Base), slash: o.Slash, target: t.Name()}
	switch h.target {
	case "cloudflare", "netlify":
		if b, err := fs.ReadFile(fsys, "_redirects"); err == nil {
			for _, f := range parseRedirectLines(b) {
				rd := previewRedirect{from: f[0], to: f[1], status: http.StatusFound}
				if h.target == "netlify" {
					rd.status = http.StatusMovedPermanently
				}
				if len(f) > 2 {
					code, force := strings.CutSuffix(f[2], "!")
					if n, err := strconv.Atoi(code); err == nil {
						rd.status = n
						rd.force = force
					}
				}
				h.redirects = append(h.redirects, rd)
			}
		}
		if b, err := fs.ReadFile(fsys, "_headers"); err == nil {
			h.headers = parseHeaderBlocks(b)
		}
	case "vercel":
		if err := h.initVercel(); err != nil {
			return nil, err
		}
	}
	px, err := newPreviewProxy(h.fsys, o.Backend, h.base)
	if err != nil {
		return nil, err
	}
	h.proxy = px
	return h, nil
}

type previewRedirect struct {
	from, to string
	status   int
	force    bool
}

type previewHandler struct {
	fsys      fs.FS
	base      string
	slash     SlashPolicy
	target    string
	redirects []previewRedirect
	headers   []headerBlock
	vercel    *vercelPreview
	proxy     *previewProxy
}

func (h *previewHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if h.proxy != nil && h.proxy.match(r.URL.Path) {
		h.proxy.ServeHTTP(w, r)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	if h.vercel != nil {
		h.serveVercel(w, r)
		return
	}
	full := r.URL.Path
	p, inBase := strings.CutPrefix(full, h.base)
	inBase = inBase && (p == "" || p[0] == '/')
	p = cmpOr(p, "/")
	file, canonical := "", ""
	if inBase {
		file, canonical = h.resolve(p)
	}
	for _, rd := range h.redirects {
		to, ok := matchRedirect(rd.from, rd.to, full)
		if !ok || (h.target == "netlify" && !rd.force && file != "") {
			continue
		}
		if rd.status == http.StatusOK {
			if f, _ := h.resolve(strings.TrimPrefix(to, h.base)); f != "" {
				h.serve(w, r, f, http.StatusOK, nil)
				return
			}
			continue
		}
		if r.URL.RawQuery != "" && !strings.Contains(to, "?") {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, rd.status)
		return
	}
	if !inBase || (h.hasRuleFiles() && hostFileNames[strings.TrimPrefix(p, "/")]) {
		h.notFound(w, r)
		return
	}
	if canonical != "" {
		http.Redirect(w, r, h.base+canonical, h.canonicalStatus())
		return
	}
	if file == "" {
		h.notFound(w, r)
		return
	}
	h.serve(w, r, file, http.StatusOK, nil)
}

func (h *previewHandler) hasRuleFiles() bool {
	return h.target == "cloudflare" || h.target == "netlify"
}

// canonicalStatus is the status the host uses to move a URL to its
// canonical form.
func (h *previewHandler) canonicalStatus() int {
	if h.target == "cloudflare" {
		return http.StatusTemporaryRedirect
	}
	return http.StatusMovedPermanently
}

func (h *previewHandler) exists(name string) bool {
	st, err := fs.Stat(h.fsys, name)
	return err == nil && !st.IsDir()
}

// resolve maps a URL path to the file the host serves, or to the canonical
// URL it redirects to.
func (h *previewHandler) resolve(p string) (file, redirect string) {
	rel := strings.TrimPrefix(p, "/")
	if p == "/" {
		if h.exists("index.html") {
			return "index.html", ""
		}
		return "", ""
	}
	switch h.target {
	case "plain":
		return h.resolvePlain(rel)
	case "netlify":
		return h.resolveNetlify(p, rel)
	case "github-pages":
		return h.resolveGitHubPages(rel)
	}
	return h.resolveCloudflare(p, rel)
}

func (h *previewHandler) resolvePlain(rel string) (file, redirect string) {
	if !strings.HasSuffix(rel, ".html") && !strings.HasSuffix(rel, "/") && h.exists(rel) {
		return rel, ""
	}
	t := strings.TrimSuffix(rel, "/")
	for _, c := range []string{rel, t + ".html", t + "/index.html"} {
		if h.exists(c) {
			return c, ""
		}
	}
	return "", ""
}

// resolveCloudflare follows html_handling: drop-trailing-slash for Never,
// force-trailing-slash for Always.
func (h *previewHandler) resolveCloudflare(p, rel string) (file, redirect string) {
	if !strings.HasSuffix(rel, ".html") && !strings.HasSuffix(rel, "/") && h.exists(rel) {
		return rel, ""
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

// resolveNetlify follows Pretty URLs: x.html answers /x and /x.html moves
// there; a directory index answers /x/ and /x moves there.
func (h *previewHandler) resolveNetlify(p, rel string) (file, redirect string) {
	if strings.HasSuffix(p, "/") {
		stem := strings.TrimSuffix(rel, "/")
		switch {
		case h.exists(stem + "/index.html"):
			return stem + "/index.html", ""
		case h.exists(stem + ".html"):
			return "", "/" + stem
		}
		return "", ""
	}
	if strings.HasSuffix(rel, ".html") {
		if !h.exists(rel) {
			return "", ""
		}
		if path.Base(rel) == "index.html" {
			if dir := path.Dir(rel); dir != "." {
				return "", "/" + dir + "/"
			}
			return "", "/"
		}
		return "", "/" + strings.TrimSuffix(rel, ".html")
	}
	switch {
	case h.exists(rel):
		return rel, ""
	case h.exists(rel + ".html"):
		return rel + ".html", ""
	case h.exists(rel + "/index.html"):
		return "", "/" + rel + "/"
	}
	return "", ""
}

// resolveGitHubPages serves a file, x.html for /x, and a directory index for
// /x/ (with a redirect from /x). /x/ does not reach x.html.
func (h *previewHandler) resolveGitHubPages(rel string) (file, redirect string) {
	if strings.HasSuffix(rel, "/") {
		if c := rel + "index.html"; h.exists(c) {
			return c, ""
		}
		return "", ""
	}
	switch {
	case h.exists(rel):
		return rel, ""
	case h.exists(rel + ".html"):
		return rel + ".html", ""
	case h.exists(rel + "/index.html"):
		return "", "/" + rel + "/"
	}
	return "", ""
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
	if h.target == "github-pages" {
		dir = "."
	}
	for {
		c := path.Join(dir, "404.html")
		if h.exists(c) {
			h.serve(w, r, c, http.StatusNotFound, nil)
			return
		}
		if dir == "." || dir == "/" {
			break
		}
		dir = path.Dir(dir)
	}
	http.NotFound(w, r)
}

// serve writes file with status. extra headers are set after the file's own
// and the _headers rules.
func (h *previewHandler) serve(w http.ResponseWriter, r *http.Request, file string, status int, extra http.Header) {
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
	for name, vals := range extra {
		w.Header()[name] = vals
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(data)))
	w.WriteHeader(status)
	if r.Method != http.MethodHead {
		_, _ = w.Write(data)
	}
}
