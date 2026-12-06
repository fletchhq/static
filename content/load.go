package content

import (
	"errors"
	"io/fs"
	"maps"
	"path"
	"slices"
	"strings"
	"time"

	"github.com/fletchhq/fletch/ax"
)

// reloadEvery is how often Get and All look for changed files on disk.
const reloadEvery = 250 * time.Millisecond

type fileStamp struct{ mod, size int64 }

// fileResult is one file compiled on its own. Snapshots share results of
// unchanged files across reloads.
type fileResult[T any] struct {
	stamp fileStamp
	entry *Entry[T]
	draft bool
	links []linkRef
	diags []ax.Diagnostic
}

type snapshot[T any] struct {
	all   []*Entry[T]
	byID  map[string]*Entry[T]
	files map[string]*fileResult[T]
}

func (c *Collection[T]) current() *snapshot[T] {
	if c.src.disk && !c.frozen {
		c.maybeReload()
	}
	return c.snap.Load()
}

// maybeReload rebuilds the snapshot when files changed, at most every
// reloadEvery. Readers that find a reload running use the current snapshot
// instead of waiting.
func (c *Collection[T]) maybeReload() {
	if time.Now().UnixNano()-c.lastCheck.Load() < int64(reloadEvery) || !c.reloadMu.TryLock() {
		return
	}
	defer c.reloadMu.Unlock()
	now := time.Now().UnixNano()
	if now-c.lastCheck.Load() < int64(reloadEvery) {
		return
	}
	c.lastCheck.Store(now)
	stamps, err := c.listFiles()
	if err != nil {
		c.lastErr.Store(&errBox{err})
		return
	}
	prev := c.snap.Load()
	if sameStamps(stamps, prev.files) || (c.failed != nil && maps.Equal(stamps, c.failed)) {
		return
	}
	snap, err := c.buildFrom(stamps, prev)
	if err != nil {
		c.failed = stamps
		c.lastErr.Store(&errBox{err})
		return
	}
	c.failed = nil
	c.lastErr.Store(nil)
	c.snap.Store(snap)
}

func sameStamps[T any](stamps map[string]fileStamp, files map[string]*fileResult[T]) bool {
	if len(stamps) != len(files) {
		return false
	}
	for k, s := range stamps {
		if r, ok := files[k]; !ok || r.stamp != s {
			return false
		}
	}
	return true
}

func isContentFile(name string) bool {
	return !strings.HasPrefix(path.Base(name), ".") && (strings.HasSuffix(name, ".md") || strings.HasSuffix(name, ".markdown"))
}

func (c *Collection[T]) listFiles() (map[string]fileStamp, error) {
	stamps := map[string]fileStamp{}
	err := fs.WalkDir(c.src.fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !isContentFile(p) {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			return err
		}
		stamps[p] = fileStamp{mod: info.ModTime().UnixNano(), size: info.Size()}
		return nil
	})
	return stamps, err
}

func (c *Collection[T]) build(prev *snapshot[T]) (*snapshot[T], error) {
	stamps, err := c.listFiles()
	if err != nil {
		return nil, err
	}
	return c.buildFrom(stamps, prev)
}

// buildFrom compiles changed files, reuses the rest from prev, and checks
// the whole collection: links, slugs, and Check functions.
func (c *Collection[T]) buildFrom(stamps map[string]fileStamp, prev *snapshot[T]) (*snapshot[T], error) {
	files := make(map[string]*fileResult[T], len(stamps))
	rels := slices.Sorted(maps.Keys(stamps))
	for _, rel := range rels {
		if prev != nil && c.src.disk {
			if r, ok := prev.files[rel]; ok && r.stamp == stamps[rel] {
				files[rel] = r
				continue
			}
		}
		r := c.loadFile(rel)
		r.stamp = stamps[rel]
		files[rel] = r
	}

	var ds []ax.Diagnostic
	byID := map[string]*Entry[T]{}
	slugs := map[string]*Entry[T]{}
	var all []*Entry[T]
	for _, rel := range rels {
		r := files[rel]
		ds = append(ds, r.diags...)
		e := r.entry
		if e == nil || (r.draft && !c.cfg.includeDrafts) {
			continue
		}
		if other, dup := byID[e.ID]; dup {
			ds = append(ds, diag(CodeCollection, e.File, 1, 1, "ID %q is also used by %s", e.ID, other.File))
			continue
		}
		if other, dup := slugs[e.Slug]; dup {
			ds = append(ds, diag(CodeCollection, e.File, 1, 1, "slug %q is also used by %s", e.Slug, other.File))
			continue
		}
		byID[e.ID], slugs[e.Slug] = e, e
		all = append(all, e)
	}
	for _, rel := range rels {
		r := files[rel]
		if r.entry != nil && r.draft && !c.cfg.includeDrafts {
			continue
		}
		for _, l := range r.links {
			if _, ok := byID[l.target]; !ok {
				ds = append(ds, diag(CodeLink, c.src.file(rel), l.line, l.col, "link to %s.md: no entry %q in collection %q", l.target, l.target, c.name))
			}
		}
	}
	sortEntries(all)
	snap := &snapshot[T]{all: all, byID: byID, files: files}
	if len(ds) == 0 && len(c.cfg.checks) > 0 {
		view := &Collection[T]{name: c.name, src: c.src, cfg: c.cfg, md: c.md, frozen: true}
		view.snap.Store(snap)
		for _, chk := range c.cfg.checks {
			if err := chk(view); err != nil {
				ds = append(ds, diag(CodeCollection, c.src.dir, 0, 0, "check failed: %v", err))
			}
		}
	}
	if len(ds) > 0 {
		sortDiags(ds)
		return nil, &LoadError{Collection: c.name, Diagnostics: ds}
	}
	return snap, nil
}

func (c *Collection[T]) loadFile(rel string) *fileResult[T] {
	r := &fileResult[T]{}
	file := c.src.file(rel)
	b, err := fs.ReadFile(c.src.fsys, rel)
	if err != nil {
		r.diags = append(r.diags, diag(CodeMarkdown, file, 0, 0, "%v", err))
		return r
	}
	fm, err := splitFrontmatter(b)
	if err != nil {
		r.diags = append(r.diags, diag(CodeFrontmatter, file, 1, 1, "%v: add the closing delimiter", err))
		return r
	}
	id := strings.TrimSuffix(strings.TrimSuffix(rel, ".md"), ".markdown")
	e := &Entry[T]{ID: id, Slug: id, File: file, Raw: string(fm.body)}
	r.diags = append(r.diags, decodeMeta(file, fm, &e.Meta)...)
	if base := e.base(); base != nil {
		if base.Slug != "" {
			e.Slug = base.Slug
		}
		e.Updated = base.Updated
		r.draft = base.Draft
	}
	if e.Updated.IsZero() {
		e.Updated = c.cfg.dates[rel]
	}

	nodes, merrs := splitComponents(fm.body, fm.bodyLine)
	for _, me := range merrs {
		r.diags = append(r.diags, diag(CodeComponent, file, me.line, me.col, "%s", me.msg))
	}
	st := &compileState{file: file, id: id, slugger: newSlugger(), hl: openHLCache(c.cfg.cacheDir, c.cfgHash, b)}
	e.body = c.md.compileNodes(st, nodes)
	st.hl.save()
	r.diags = append(r.diags, st.diags...)
	r.links = st.links
	e.Headings = st.heads
	e.text = tidyText(st.text.String())
	e.Words = len(strings.Fields(e.text))
	if len(r.diags) == 0 {
		r.entry = e
	}
	return r
}

// tidyText trims each line and drops empty ones.
func tidyText(s string) string {
	var out []string
	for line := range strings.Lines(s) {
		if t := strings.Join(strings.Fields(line), " "); t != "" {
			out = append(out, t)
		}
	}
	return strings.Join(out, "\n")
}
