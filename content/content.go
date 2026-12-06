// Package content loads typed collections of Markdown files: frontmatter
// decoded into a struct and validated, bodies compiled once with goldmark into
// HTML and Crest component calls, and a snapshot that reloads from disk in
// development. It does not depend on the static exporter, so a collection can
// feed any Fletch app.
package content

import (
	"cmp"
	"context"
	"io"
	"reflect"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/fletchhq/fletch/crest"
)

// Base holds the common fields. Embed it in a meta struct, tagged
// `yaml:",inline"` so its keys sit at the top level, to get drafts, slugs,
// weights, dates, and aliases; or define your own fields instead.
type Base struct {
	Title       string    `yaml:"title" toml:"title" validate:"required"`
	Description string    `yaml:"description" toml:"description"`
	Date        time.Time `yaml:"date" toml:"date"`
	Updated     time.Time `yaml:"updated" toml:"updated"`
	Draft       bool      `yaml:"draft" toml:"draft"`
	Slug        string    `yaml:"slug" toml:"slug"`
	Tags        []string  `yaml:"tags" toml:"tags"`
	Weight      int       `yaml:"weight" toml:"weight"`
	// Aliases are old URL paths of the entry; Collection.Redirects lists them.
	Aliases []string `yaml:"aliases" toml:"aliases"`
}

func (b *Base) contentBase() *Base { return b }

type baser interface{ contentBase() *Base }

// Heading is one heading of an entry's body. ID is the anchor, the same one
// github-slugger (Astro) gives, deduplicated within the entry.
type Heading struct {
	Level int
	Text  string
	ID    string
}

// Entry is one file of a collection.
type Entry[T any] struct {
	// ID is the path below the collection directory without the extension,
	// such as "web/crest-templates".
	ID string
	// Slug is the frontmatter slug of a meta struct embedding Base, else ID.
	Slug string
	// File is the path diagnostics name, such as
	// "content/docs/web/crest-templates.md".
	File string
	Meta T
	// Raw is the Markdown body without the frontmatter.
	Raw      string
	Headings []Heading
	Words    int
	// Updated is the frontmatter updated date of a meta struct embedding
	// Base, else the last commit date (GitDates), else zero.
	Updated time.Time

	text string
	body []segment
}

// Body returns the compiled body. Rendering copies pre-rendered HTML and
// calls the components the body uses.
func (e *Entry[T]) Body() crest.Component {
	return crest.ComponentFunc(func(ctx context.Context, w io.Writer) error {
		return renderSegments(ctx, w, e.body)
	})
}

// TOC returns the headings whose level is between minLevel and maxLevel.
func (e *Entry[T]) TOC(minLevel, maxLevel int) []Heading {
	var out []Heading
	for _, h := range e.Headings {
		if h.Level >= minLevel && h.Level <= maxLevel {
			out = append(out, h)
		}
	}
	return out
}

// ReadingTime is Words at wpm words per minute, rounded up to a whole
// minute. A wpm of zero or less means 200.
func (e *Entry[T]) ReadingTime(wpm int) time.Duration {
	if wpm <= 0 {
		wpm = 200
	}
	return time.Duration((e.Words+wpm-1)/wpm) * time.Minute
}

// Text returns the body as plain text, for excerpts and search.
func (e *Entry[T]) Text() string { return e.text }

func (e *Entry[T]) base() *Base {
	if b, ok := any(&e.Meta).(baser); ok {
		return b.contentBase()
	}
	return nil
}

// Redirect is an alias of an entry: From is the old URL path, ID and Slug
// name the entry it now lives at.
type Redirect struct {
	From string
	ID   string
	Slug string
}

// Collection is a set of entries loaded from one directory. Reads see one
// immutable snapshot; a reload swaps in a new one atomically.
type Collection[T any] struct {
	name    string
	src     Source
	cfg     *config
	md      *markdown
	cfgHash string
	frozen  bool

	snap      atomic.Pointer[snapshot[T]]
	reloadMu  sync.Mutex
	lastCheck atomic.Int64
	lastErr   atomic.Pointer[errBox]
	// failed holds the file stamps of the last failed reload, guarded by
	// reloadMu, so an unchanged bad edit is not recompiled every check.
	failed map[string]fileStamp
}

type errBox struct{ err error }

// New loads a collection. It returns a *LoadError listing every problem in
// every file when any file fails to load, validate, or pass a Check.
func New[T any](name string, src Source, opts ...Option) (*Collection[T], error) {
	cfg := newConfig(opts)
	if src.err != nil {
		return nil, src.err
	}
	c := &Collection[T]{name: name, src: src, cfg: cfg, md: newMarkdown(cfg), cfgHash: cfg.hash()}
	if cfg.gitDates {
		cfg.dates = gitDates(src)
	}
	snap, err := c.build(nil)
	if err != nil {
		return nil, err
	}
	c.snap.Store(snap)
	c.lastCheck.Store(time.Now().UnixNano())
	return c, nil
}

// Get returns the entry with the given ID.
func (c *Collection[T]) Get(id string) (*Entry[T], bool) {
	e, ok := c.current().byID[id]
	return e, ok
}

// All returns every entry, sorted by Weight, then Date newest first, then
// ID. The slice is shared: do not modify it.
func (c *Collection[T]) All() []*Entry[T] { return c.current().all }

// Where returns the entries, in All order, for which fn is true.
func (c *Collection[T]) Where(fn func(*Entry[T]) bool) []*Entry[T] {
	var out []*Entry[T]
	for _, e := range c.All() {
		if fn(e) {
			out = append(out, e)
		}
	}
	return out
}

// Taxonomy groups entries by the values of a string or []string field of
// the meta struct. field is the field's yaml or toml key, or its Go name.
// Each group keeps All order. An unknown field gives an empty map.
func (c *Collection[T]) Taxonomy(field string) map[string][]*Entry[T] {
	out := map[string][]*Entry[T]{}
	idx := metaFieldIndex(reflect.TypeFor[T](), field)
	if idx == nil {
		return out
	}
	for _, e := range c.All() {
		v := reflect.ValueOf(&e.Meta).Elem().FieldByIndex(idx)
		switch v.Kind() {
		case reflect.String:
			if s := v.String(); s != "" {
				out[s] = append(out[s], e)
			}
		case reflect.Slice:
			if v.Type().Elem().Kind() != reflect.String {
				return out
			}
			for i := range v.Len() {
				out[v.Index(i).String()] = append(out[v.Index(i).String()], e)
			}
		default:
			return out
		}
	}
	return out
}

// Params returns a function listing one parameter set per entry, {key:
// Slug}. It is assignable to static.PathsFunc.
func (c *Collection[T]) Params(key string) func(context.Context) ([]map[string]string, error) {
	return func(context.Context) ([]map[string]string, error) {
		all := c.All()
		out := make([]map[string]string, 0, len(all))
		for _, e := range all {
			out = append(out, map[string]string{key: e.Slug})
		}
		return out, nil
	}
}

// Redirects lists the aliases of entries whose meta struct embeds Base.
func (c *Collection[T]) Redirects() []Redirect {
	var out []Redirect
	for _, e := range c.All() {
		if b := e.base(); b != nil {
			for _, a := range b.Aliases {
				out = append(out, Redirect{From: a, ID: e.ID, Slug: e.Slug})
			}
		}
	}
	return out
}

// LastError returns the error of the most recent reload, or nil when it
// succeeded. A failed reload keeps the previous snapshot.
func (c *Collection[T]) LastError() error {
	if b := c.lastErr.Load(); b != nil {
		return b.err
	}
	return nil
}

// PageOf is one page of a paginated list. Number counts from 1; Prev and
// Next are page numbers, or 0 when there is none.
type PageOf[T any] struct {
	Number int
	Total  int
	Items  []*Entry[T]
	Prev   int
	Next   int
}

// Paginate splits es into pages of per entries. It always returns at least
// one page; per of zero or less puts everything on one page.
func Paginate[T any](es []*Entry[T], per int) []PageOf[T] {
	if per <= 0 {
		per = max(len(es), 1)
	}
	total := max((len(es)+per-1)/per, 1)
	pages := make([]PageOf[T], total)
	for i := range pages {
		lo, hi := min(i*per, len(es)), min((i+1)*per, len(es))
		p := PageOf[T]{Number: i + 1, Total: total, Items: es[lo:hi:hi]}
		if i > 0 {
			p.Prev = i
		}
		if i+1 < total {
			p.Next = i + 2
		}
		pages[i] = p
	}
	return pages
}

func sortEntries[T any](es []*Entry[T]) {
	slices.SortStableFunc(es, func(a, b *Entry[T]) int {
		var wa, wb int
		var da, db time.Time
		if x := a.base(); x != nil {
			wa, da = x.Weight, x.Date
		}
		if x := b.base(); x != nil {
			wb, db = x.Weight, x.Date
		}
		if c := cmp.Compare(wa, wb); c != 0 {
			return c
		}
		if c := db.Compare(da); c != 0 {
			return c
		}
		return strings.Compare(a.ID, b.ID)
	})
}
