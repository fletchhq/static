package static

import (
	"context"
	"strconv"
	"strings"
	"sync"
	"time"
)

type exportKey struct{}

// renderState travels in the context of each request the exporter makes.
type renderState struct {
	base   string
	drafts bool

	mu   sync.Mutex
	meta pageMeta
}

type pageMeta struct {
	lastMod     time.Time
	noIndex     bool
	source      string
	line        int
	priority    float64
	hasPriority bool
}

func withRenderState(ctx context.Context, st *renderState) context.Context {
	return context.WithValue(ctx, exportKey{}, st)
}

func stateFrom(ctx context.Context) *renderState {
	if ctx == nil {
		return nil
	}
	st, _ := ctx.Value(exportKey{}).(*renderState)
	return st
}

// Exporting reports whether ctx belongs to a request made by an export, so a
// handler can skip side effects such as analytics counters.
func Exporting(ctx context.Context) bool { return stateFrom(ctx) != nil }

// BasePath returns the export's base path, such as "/repo", or "" outside an
// export. Code that builds URLs inside inline scripts uses it, because the
// base rewrite only reaches HTML attributes and CSS.
func BasePath(ctx context.Context) string {
	if st := stateFrom(ctx); st != nil {
		return st.base
	}
	return ""
}

// Drafts reports whether the export was asked to include drafts (--drafts).
func Drafts(ctx context.Context) bool {
	st := stateFrom(ctx)
	return st != nil && st.drafts
}

// PageOpt describes the page being rendered; see Describe.
type PageOpt func(*pageMeta)

// LastMod sets the page's sitemap lastmod.
func LastMod(t time.Time) PageOpt { return func(m *pageMeta) { m.lastMod = t } }

// NoIndex leaves the page out of the sitemap.
func NoIndex() PageOpt { return func(m *pageMeta) { m.noIndex = true } }

// Source names the file the page was rendered from, as "path" or
// "path:line", so diagnostics point at it.
func Source(file string) PageOpt {
	return func(m *pageMeta) {
		m.source, m.line = file, 0
		if i := strings.LastIndexByte(file, ':'); i > 0 {
			if n, err := strconv.Atoi(file[i+1:]); err == nil {
				m.source, m.line = file[:i], n
			}
		}
	}
}

// Priority sets the page's sitemap priority, from 0 to 1.
func Priority(p float64) PageOpt {
	return func(m *pageMeta) { m.priority, m.hasPriority = p, true }
}

// Describe records facts about the page being rendered for the sitemap and
// diagnostics. Outside an export it does nothing.
func Describe(ctx context.Context, opts ...PageOpt) {
	st := stateFrom(ctx)
	if st == nil {
		return
	}
	st.mu.Lock()
	defer st.mu.Unlock()
	for _, o := range opts {
		o(&st.meta)
	}
}
