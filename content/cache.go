package content

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
)

// hlCache holds one file's highlighted code blocks. It is stored at
// <dir>/<sha256 of file bytes and renderer config>.json, so an edit or a
// config change misses and stale files are never read. The cache is best
// effort: read and write errors fall back to highlighting.
type hlCache struct {
	path    string
	entries map[string]string
	dirty   bool
}

func openHLCache(dir, cfgHash string, file []byte) *hlCache {
	c := &hlCache{entries: map[string]string{}}
	if dir == "" {
		return c
	}
	h := sha256.New()
	h.Write(file)
	h.Write([]byte(cfgHash))
	c.path = filepath.Join(dir, hex.EncodeToString(h.Sum(nil))+".json")
	if b, err := os.ReadFile(c.path); err == nil {
		_ = json.Unmarshal(b, &c.entries)
	}
	return c
}

func (c *hlCache) highlight(h Highlighter, lang, code string) (string, bool) {
	sum := sha256.Sum256([]byte(lang + "\x00" + code))
	key := hex.EncodeToString(sum[:16])
	if v, ok := c.entries[key]; ok {
		return v, true
	}
	out, ok := h.Highlight(lang, code)
	if ok {
		c.entries[key] = out
		c.dirty = true
	}
	return out, ok
}

func (c *hlCache) save() {
	if c.path == "" || !c.dirty {
		return
	}
	b, err := json.Marshal(c.entries)
	if err != nil {
		return
	}
	if err := os.MkdirAll(filepath.Dir(c.path), 0o755); err != nil {
		return
	}
	tmp, err := os.CreateTemp(filepath.Dir(c.path), ".hl-*")
	if err != nil {
		return
	}
	_, werr := tmp.Write(b)
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(tmp.Name())
		return
	}
	if err := os.Rename(tmp.Name(), c.path); err != nil {
		os.Remove(tmp.Name())
	}
}
