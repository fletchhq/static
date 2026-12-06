package static

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"net/http"
	"net/http/httputil"
	"net/url"
	"regexp"
)

// previewProxy forwards the paths a split export's host proxies to the
// backend, as the host's generated rules would: HTTP, SSE (unbuffered) and
// WebSocket upgrades.
type previewProxy struct {
	globs   []*regexp.Regexp
	backend *url.URL
	rp      *httputil.ReverseProxy
}

func (p *previewProxy) match(path string) bool {
	for _, re := range p.globs {
		if re.MatchString(path) {
			return true
		}
	}
	return false
}

// ReadManifest reads /_fletch/static.json from an export's site root.
func ReadManifest(fsys fs.FS) (*Manifest, error) {
	b, err := fs.ReadFile(fsys, ManifestFile)
	if err != nil {
		return nil, err
	}
	var m Manifest
	if err := json.Unmarshal(b, &m); err != nil {
		return nil, fmt.Errorf("static: %s: %w", ManifestFile, err)
	}
	return &m, nil
}

func newPreviewProxy(fsys fs.FS, backend string, base string) (*previewProxy, error) {
	m, err := ReadManifest(fsys)
	if err != nil || len(m.Proxy) == 0 {
		return nil, nil
	}
	u, err := url.Parse(cmpOr(backend, m.Backend))
	if err != nil || u.Host == "" {
		return nil, fmt.Errorf("static: preview backend %q is not an absolute URL", cmpOr(backend, m.Backend))
	}
	p := &previewProxy{backend: u}
	for _, g := range m.Proxy {
		p.globs = append(p.globs, regexp.MustCompile(globRegexp(withBase(base, g))))
	}
	p.rp = &httputil.ReverseProxy{
		Rewrite: func(pr *httputil.ProxyRequest) {
			pr.SetURL(u)
			pr.Out.Host = u.Host
			pr.SetXForwarded()
		},
		FlushInterval: -1,
	}
	return p, nil
}

func (p *previewProxy) ServeHTTP(w http.ResponseWriter, r *http.Request) { p.rp.ServeHTTP(w, r) }
