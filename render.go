package static

import (
	"bytes"
	"context"
	"crypto/tls"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"sync"
	"time"
)

// recorder is a buffered ResponseWriter. It implements http.Flusher so a
// streaming handler runs, and ignores writes after the render was abandoned.
type recorder struct {
	mu     sync.Mutex
	header http.Header
	status int
	body   bytes.Buffer
	done   bool
}

func newRecorder() *recorder { return &recorder{header: http.Header{}} }

func (r *recorder) Header() http.Header { return r.header }

func (r *recorder) WriteHeader(status int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.status == 0 && !r.done {
		r.status = status
	}
}

func (r *recorder) Write(b []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.done {
		return 0, http.ErrHandlerTimeout
	}
	if r.status == 0 {
		r.status = http.StatusOK
	}
	if r.body.Len() == 0 && len(b) > 0 {
		// net/http sniffs a missing Content-Type on the first write; a nil
		// value means the handler asked for none.
		if _, set := r.header["Content-Type"]; !set {
			r.header.Set("Content-Type", http.DetectContentType(b))
		}
	}
	return r.body.Write(b)
}

func (r *recorder) Flush() {}

// response is one captured render.
type response struct {
	status int
	header http.Header
	body   []byte
	meta   pageMeta
	err    error
}

// fetch renders the decoded URL path p through the app's handler.
func (e *exporter) fetch(ctx context.Context, p, accept string) response {
	ctx, cancel := context.WithTimeout(ctx, e.timeout)
	defer cancel()

	st := &renderState{base: e.base, drafts: e.opts.Drafts}
	u := *e.site
	u.Path = p
	u.RawPath = ""
	req := httptest.NewRequest(http.MethodGet, u.String(), nil)
	req = req.WithContext(withRenderState(ctx, st))
	req.Host = e.reqHost
	if e.site.Scheme == "https" {
		req.TLS = &tls.ConnectionState{HandshakeComplete: true, ServerName: e.site.Hostname()}
	}
	req.RemoteAddr = "127.0.0.1:0"
	req.Header.Set("Accept", accept)
	req.Header.Set("Accept-Encoding", "identity")

	rec := newRecorder()
	done := make(chan any, 1)
	go func() {
		defer func() { done <- recover() }()
		e.handler.ServeHTTP(rec, req)
	}()

	var res response
	finished := true
	select {
	case pv := <-done:
		if pv != nil {
			res.err = fmt.Errorf("handler panicked: %v", pv)
		}
	case <-ctx.Done():
		res.err = fmt.Errorf("render did not finish within %s (a streaming route?)", e.timeout)
		// The handler may still touch its header map; give a well-behaved
		// one the chance to see the cancellation and return.
		select {
		case <-done:
		case <-time.After(2 * time.Second):
			finished = false
		}
	}
	rec.mu.Lock()
	rec.done = true
	res.status = rec.status
	if res.status == 0 {
		res.status = http.StatusOK
	}
	res.header = http.Header{}
	if finished {
		res.header = rec.header.Clone()
	}
	res.body = bytes.Clone(rec.body.Bytes())
	rec.mu.Unlock()
	st.mu.Lock()
	res.meta = st.meta
	st.mu.Unlock()
	return res
}

// renderAll fetches every path with up to e.workers renders at once.
func (e *exporter) renderAll(ctx context.Context, paths []string, accept func(string) string) map[string]response {
	out := make(map[string]response, len(paths))
	var mu sync.Mutex
	jobs := make(chan string)
	var wg sync.WaitGroup
	for range min(e.workers, max(len(paths), 1)) {
		wg.Go(func() {
			for p := range jobs {
				res := e.fetch(ctx, p, accept(p))
				mu.Lock()
				out[p] = res
				mu.Unlock()
			}
		})
	}
	for _, p := range paths {
		jobs <- p
	}
	close(jobs)
	wg.Wait()
	return out
}

func acceptFor(p string) string {
	if hasExt(p) {
		return "*/*"
	}
	return "text/html"
}

// sameOrigin resolves ref against the page URL and returns the decoded path
// and fragment when it points at the site itself.
func (e *exporter) sameOrigin(pageURL *url.URL, ref string) (p, frag string, ok bool) {
	u, err := pageURL.Parse(ref)
	if err != nil {
		return "", "", false
	}
	if u.Scheme != "http" && u.Scheme != "https" {
		return "", "", false
	}
	if u.Host != e.site.Host && u.Host != e.reqHost {
		return "", "", false
	}
	return u.Path, u.Fragment, true
}

func isRedirect(status int) bool {
	switch status {
	case http.StatusMovedPermanently, http.StatusFound, http.StatusSeeOther,
		http.StatusTemporaryRedirect, http.StatusPermanentRedirect:
		return true
	}
	return false
}

// redirectFrom turns a 3xx response into a rule, with a same-origin Location
// made root-relative.
func (e *exporter) redirectFrom(p string, res response) (RedirectRule, bool) {
	loc := res.header.Get("Location")
	if !isRedirect(res.status) || loc == "" {
		return RedirectRule{}, false
	}
	base := *e.site
	base.Path = p
	if u, err := base.Parse(loc); err == nil && (u.Host == e.site.Host || u.Host == e.reqHost) {
		loc = u.EscapedPath()
		if u.RawQuery != "" {
			loc += "?" + u.RawQuery
		}
		if u.Fragment != "" {
			loc += "#" + u.EscapedFragment()
		}
	}
	return RedirectRule{From: p, To: loc, Status: res.status}, true
}

func since(t time.Time) time.Duration { return time.Since(t).Round(time.Microsecond) }
