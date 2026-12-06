package static

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"mime"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// sortedKeys returns the keys of m in order.
func sortedKeys[V any](m map[string]V) []string {
	keys := make([]string, 0, len(m))
	for k := range m {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	return keys
}

// collectAssets copies the primary file of every asset pipeline manifest
// entry to assets/<name>. Compressed siblings are skipped: hosts compress.
func (e *exporter) collectAssets() error {
	b, err := os.ReadFile(filepath.Join(e.cfg.assetsDir, "manifest.json"))
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var m struct {
		Entries map[string]struct {
			URL         string `json:"url"`
			ContentType string `json:"content_type"`
		} `json:"entries"`
	}
	if err := json.Unmarshal(b, &m); err != nil {
		return fmt.Errorf("static: %s: %w", filepath.Join(e.cfg.assetsDir, "manifest.json"), err)
	}
	seen := map[string]bool{}
	for _, name := range sortedKeys(m.Entries) {
		ent := m.Entries[name]
		rel, ok := strings.CutPrefix(ent.URL, "/assets/")
		if !ok {
			e.notes = append(e.notes, "asset "+name+" has URL "+ent.URL+" outside /assets/ (a CDN prefix?); not copied")
			continue
		}
		if seen[rel] || strings.HasSuffix(rel, ".br") || strings.HasSuffix(rel, ".gz") {
			continue
		}
		seen[rel] = true
		data, err := os.ReadFile(filepath.Join(e.cfg.assetsDir, filepath.FromSlash(rel)))
		if err != nil {
			return fmt.Errorf("static: asset %s: %w", name, err)
		}
		f := File{Path: "assets/" + rel, URL: ent.URL, ContentType: ent.ContentType, Kind: "asset", Data: data}
		e.extra = append(e.extra, f)
		if strings.HasSuffix(rel, ".css") {
			base := e.pageURL(ent.URL, false)
			for _, ref := range cssRefs(string(data)) {
				e.addLink(base, ent.URL, ref)
			}
		}
	}
	return nil
}

// hostFileNames are public/ files a target merges with its generated rules.
var hostFileNames = map[string]bool{"_redirects": true, "_headers": true}

// collectPublic copies public/ verbatim, except the asset build directory,
// hidden files and .DS_Store.
func (e *exporter) collectPublic() error {
	dir := e.cfg.publicDir
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return nil
	}
	skip := ""
	if rel, err := filepath.Rel(dir, e.cfg.assetsDir); err == nil && !strings.HasPrefix(rel, "..") {
		skip = filepath.ToSlash(rel)
	}
	err := fs.WalkDir(os.DirFS(dir), ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if p == "." {
			return nil
		}
		if strings.HasPrefix(d.Name(), ".") || (d.IsDir() && p == skip) {
			if d.IsDir() {
				return fs.SkipDir
			}
			return nil
		}
		if d.IsDir() {
			return nil
		}
		data, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(p)))
		if err != nil {
			return err
		}
		if hostFileNames[p] {
			e.hostFiles[p] = data
			return nil
		}
		f := File{Path: p, URL: "/" + p, ContentType: mime.TypeByExtension(path.Ext(p)), Kind: "public", Data: data}
		e.extra = append(e.extra, f)
		if strings.HasSuffix(p, ".css") || strings.HasSuffix(p, ".html") {
			base := e.pageURL(f.URL, false)
			refs := cssRefs(string(data))
			if strings.HasSuffix(p, ".html") {
				refs = scanHTML(data).refs
			}
			for _, ref := range refs {
				e.addLink(base, f.URL, ref)
			}
		}
		return nil
	})
	slices.SortFunc(e.extra, func(a, b File) int { return cmp.Compare(a.Path, b.Path) })
	return err
}

func (e *exporter) hasExtra(p string) bool {
	for _, f := range e.extra {
		if f.Path == p {
			return true
		}
	}
	return false
}
