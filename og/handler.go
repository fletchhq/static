package og

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"time"
)

// DefaultCacheDir is where Handler keeps rendered cards.
const DefaultCacheDir = ".fletch/cache/static/og"

// ErrNotFound makes Handler answer 404, for a request naming no card.
var ErrNotFound = errors.New("og: card not found")

// HandlerOption configures Handler.
type HandlerOption func(*handler)

// CacheDir sets the directory for cached PNGs. "" turns the cache off.
// Default DefaultCacheDir.
func CacheDir(dir string) HandlerOption { return func(h *handler) { h.dir = dir } }

type handler struct {
	card func(*http.Request) (Node, error)
	dir  string
}

// Handler serves the card fn builds for each request as image/png, with an
// ETag. Rendered PNGs are cached on disk by a hash of the card's content, so
// an unchanged card is not rendered again. fn returning an error wrapping
// ErrNotFound answers 404; any other error answers 500.
//
// A static export writes the response to a file named after the URL, so the
// URL must end in .png:
//
//	r.Handle("GET", "/og/{slug...}", og.Handler(func(r *http.Request) (og.Node, error) {
//		slug, ok := strings.CutSuffix(r.PathValue("slug"), ".png")
//		...
//	}))
func Handler(fn func(*http.Request) (Node, error), opts ...HandlerOption) http.Handler {
	h := &handler{card: fn, dir: DefaultCacheDir}
	for _, o := range opts {
		o(h)
	}
	return h
}

func (h *handler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	n, err := h.card(r)
	switch {
	case errors.Is(err, ErrNotFound):
		http.NotFound(w, r)
		return
	case err != nil:
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	k := key(n)
	data, err := h.png(k, n)
	if err != nil {
		http.Error(w, err.Error(), http.StatusInternalServerError)
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("ETag", `"`+k[:32]+`"`)
	http.ServeContent(w, r, "", time.Time{}, bytes.NewReader(data))
}

// png returns the cached PNG for key k, rendering and caching n on a miss.
// A cache that cannot be written is skipped.
func (h *handler) png(k string, n Node) ([]byte, error) {
	if h.dir == "" {
		return PNG(n)
	}
	file := filepath.Join(h.dir, k+".png")
	if data, err := os.ReadFile(file); err == nil {
		return data, nil
	}
	data, err := PNG(n)
	if err != nil {
		return nil, err
	}
	if os.MkdirAll(h.dir, 0o755) == nil {
		suffix := make([]byte, 6)
		rand.Read(suffix)
		tmp := file + ".tmp-" + hex.EncodeToString(suffix)
		if os.WriteFile(tmp, data, 0o644) != nil || os.Rename(tmp, file) != nil {
			os.Remove(tmp)
		}
	}
	return data, nil
}
