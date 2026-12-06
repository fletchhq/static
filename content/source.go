package content

import (
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
)

// Source is where a collection's files come from.
type Source struct {
	fsys fs.FS
	// dir is the directory as given, used to name files in diagnostics and
	// to run git.
	dir  string
	disk bool
	err  error
}

// Embed reads dir inside fsys, usually an embed.FS. It never reloads.
func Embed(fsys fs.FS, dir string) Source {
	sub, err := fs.Sub(fsys, dir)
	if err != nil {
		return Source{err: fmt.Errorf("content: Embed(%q): %w", dir, err)}
	}
	return Source{fsys: sub, dir: path.Clean(dir)}
}

// Dir reads dir on disk. Get and All notice changed files and reload.
func Dir(dir string) Source {
	return Source{fsys: os.DirFS(dir), dir: filepath.Clean(dir), disk: true}
}

// Auto reads dir from disk when FLETCH_DEV=1 and dir exists, so edits show
// up without a rebuild, and from fsys otherwise.
func Auto(fsys fs.FS, dir string) Source {
	if os.Getenv("FLETCH_DEV") == "1" {
		if st, err := os.Stat(dir); err == nil && st.IsDir() {
			return Dir(dir)
		}
	}
	return Embed(fsys, dir)
}

func (s Source) file(rel string) string {
	if s.disk {
		return filepath.ToSlash(filepath.Join(s.dir, filepath.FromSlash(rel)))
	}
	return path.Join(s.dir, rel)
}
