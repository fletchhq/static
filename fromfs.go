package static

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"mime"
	"net/http"
	"path"
	"strings"
	"sync"
)

const manifestFile = "static-manifest.json"

// FromFS serves an export written by the plain target (fletch export
// --target plain), usually embedded in the binary:
//
//	//go:embed all:dist
//	var dist embed.FS
//	site, _ := fs.Sub(dist, "dist")
//	mux.Handle("/", static.FromFS(site))
//
// It reads static-manifest.json for clean URLs, redirects and header rules,
// answers 404 with 404.html, sends a strong ETag with 304 on a match, and
// serves Brotli or gzip from a .br/.gz sibling or compressed once in memory.
// Without a manifest it maps /x to x, x.html or x/index.html. FromFS panics
// if the manifest is not valid JSON, as the embedded export is fixed at build
// time.
func FromFS(fsys fs.FS) http.Handler {
	h := &fsHandler{fsys: fsys, urls: map[string]string{}}
	b, err := fs.ReadFile(fsys, manifestFile)
	switch {
	case err == nil:
		var m struct {
			Base  string `json:"base"`
			Files []struct {
				Path string `json:"path"`
				URL  string `json:"url"`
			} `json:"files"`
			Redirects []RedirectRule `json:"redirects"`
			Headers   []HeaderRule   `json:"headers"`
		}
		if err := json.Unmarshal(b, &m); err != nil {
			panic(fmt.Sprintf("static: FromFS: %s: %v", manifestFile, err))
		}
		h.base, h.redirects, h.headers = normalizeBase(m.Base), m.Redirects, m.Headers
		for _, f := range m.Files {
			if f.URL != "" {
				h.urls[f.URL] = f.Path
			}
		}
	case !errors.Is(err, fs.ErrNotExist):
		panic(fmt.Sprintf("static: FromFS: %s: %v", manifestFile, err))
	}
	return h
}

type fsHandler struct {
	fsys      fs.FS
	base      string
	urls      map[string]string
	redirects []RedirectRule
	headers   []HeaderRule
	entries   sync.Map // file name → *fsEntry
}

type fsEntry struct {
	once sync.Once
	snap *snapshot
	err  error
}

func (h *fsHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	p, ok := strings.CutPrefix(r.URL.Path, h.base)
	if !ok || (p != "" && p[0] != '/') {
		h.notFound(w, r)
		return
	}
	p = cmpOr(p, "/")
	if to, status, ok := h.redirect(p); ok {
		if r.URL.RawQuery != "" && !strings.Contains(to, "?") {
			to += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, to, status)
		return
	}
	file, canonical := h.resolve(p)
	switch {
	case canonical != "":
		if r.URL.RawQuery != "" {
			canonical += "?" + r.URL.RawQuery
		}
		http.Redirect(w, r, h.base+canonical, http.StatusPermanentRedirect)
	case file == "":
		h.notFound(w, r)
	default:
		h.serve(w, r, p, file, http.StatusOK)
	}
}

func (h *fsHandler) redirect(p string) (string, int, bool) {
	for _, rd := range h.redirects {
		if pre, ok := strings.CutSuffix(rd.From, "*"); ok {
			if rest, ok := strings.CutPrefix(p, pre); ok {
				to := rd.To
				if s, ok := strings.CutSuffix(to, "*"); ok {
					to = s + rest
				}
				return to, rd.Status, true
			}
			continue
		}
		if alt, _ := altSlash(rd.From); rd.From == p || alt == p {
			return rd.To, rd.Status, true
		}
	}
	return "", 0, false
}

// resolve maps a URL path to a file. With a manifest a URL in the other slash
// form returns the canonical URL to redirect to.
func (h *fsHandler) resolve(p string) (file, canonical string) {
	if len(h.urls) > 0 {
		if f, ok := h.urls[p]; ok {
			return f, ""
		}
		if alt, ok := altSlash(p); ok {
			if _, found := h.urls[alt]; found {
				return "", alt
			}
		}
	}
	rel := strings.TrimPrefix(p, "/")
	if rel == manifestFile {
		return "", ""
	}
	t := strings.TrimSuffix(rel, "/")
	for _, c := range []string{rel, t + ".html", path.Join(t, "index.html")} {
		if c != "" && h.isFile(c) {
			return c, ""
		}
	}
	return "", ""
}

func (h *fsHandler) isFile(name string) bool {
	st, err := fs.Stat(h.fsys, name)
	return err == nil && !st.IsDir()
}

func (h *fsHandler) notFound(w http.ResponseWriter, r *http.Request) {
	if h.isFile("404.html") {
		h.serve(w, r, r.URL.Path, "404.html", http.StatusNotFound)
		return
	}
	http.NotFound(w, r)
}

func (h *fsHandler) serve(w http.ResponseWriter, r *http.Request, urlPath, file string, status int) {
	v, _ := h.entries.LoadOrStore(file, &fsEntry{})
	ent := v.(*fsEntry)
	ent.once.Do(func() { ent.snap, ent.err = h.load(file) })
	if ent.err != nil {
		http.Error(w, "static: "+ent.err.Error(), http.StatusInternalServerError)
		return
	}
	s := *ent.snap
	s.status = status
	s.header = maps.Clone(ent.snap.header)
	for _, rule := range h.headers {
		if matchHeaderPath(rule.Path, urlPath) {
			for _, hd := range rule.Headers {
				s.header.Set(hd.Name, hd.Value)
			}
		}
	}
	if s.header.Get("Cache-Control") == "" {
		s.header.Set("Cache-Control", defaultCacheControl)
	}
	serveSnapshot(w, r, &s)
}

func (h *fsHandler) load(file string) (*snapshot, error) {
	body, err := fs.ReadFile(h.fsys, file)
	if err != nil {
		return nil, err
	}
	ct := mime.TypeByExtension(path.Ext(file))
	if ct == "" {
		ct = http.DetectContentType(body)
	}
	s := &snapshot{
		header: http.Header{"Content-Type": {ct}, "Vary": {"Accept-Encoding"}},
		body:   body,
		etag:   strongETag(body),
	}
	s.br, _ = fs.ReadFile(h.fsys, file+".br")
	s.gz, _ = fs.ReadFile(h.fsys, file+".gz")
	if s.br == nil && s.gz == nil && compressible(ct) {
		s.br, s.gz = compress(body)
	}
	return s, nil
}
