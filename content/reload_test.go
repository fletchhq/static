package content_test

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/fletchhq/static/content"
)

func version(n int) string {
	return fmt.Sprintf("---\ntitle: v%d\n---\n# Version %d\n\nbody v%d\n", n, n, n)
}

// TestHotReload rewrites files while readers call Get and All, under -race.
// Every entry a reader sees must be whole (its title and body from the same
// version), a bad edit must keep the last good snapshot and report the
// error, and adds and deletes must show up.
func TestHotReload(t *testing.T) {
	dir := writeTree(t, map[string]string{"a.md": version(0), "b.md": version(0)})
	c, err := content.New[page]("docs", content.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	write := func(name, body string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	waitFor := func(what string, ok func() bool) {
		t.Helper()
		deadline := time.Now().Add(5 * time.Second)
		for !ok() {
			if time.Now().After(deadline) {
				t.Fatalf("timed out waiting for %s", what)
			}
			time.Sleep(20 * time.Millisecond)
		}
	}

	var stop atomic.Bool
	var torn atomic.Value
	var wg sync.WaitGroup
	for range 4 {
		wg.Go(func() {
			for !stop.Load() {
				for _, e := range c.All() {
					n := strings.TrimPrefix(e.Meta.Title, "v")
					if got := body(t, e); !strings.Contains(got, "body v"+n+"</p>") || e.Headings[0].ID != "version-"+n {
						torn.Store(fmt.Sprintf("%s: title %s with body %q", e.ID, e.Meta.Title, got))
					}
				}
				c.Get("a")
			}
		})
	}

	for n := 1; n <= 3; n++ {
		write("a.md", version(n))
		want := fmt.Sprintf("v%d", n)
		waitFor("a.md "+want, func() bool { e, _ := c.Get("a"); return e.Meta.Title == want })
	}

	write("a.md", "---\ntitle: v4\nnope: 1\n---\nbroken\n")
	waitFor("the bad edit to be reported", func() bool { c.All(); return c.LastError() != nil })
	var le *content.LoadError
	if err := c.LastError(); !errors.As(err, &le) || len(le.Diagnostics) != 1 || le.Diagnostics[0].Line != 3 ||
		!strings.HasSuffix(le.Diagnostics[0].File, "/a.md") {
		t.Errorf("LastError() = %v, want a.md:3 unknown key", err)
	}
	if e, _ := c.Get("a"); e.Meta.Title != "v3" {
		t.Errorf("after a bad edit Get(a) has title %s, want the last good v3", e.Meta.Title)
	}

	write("a.md", version(5))
	write("c.md", version(1))
	if err := os.Remove(filepath.Join(dir, "b.md")); err != nil {
		t.Fatal(err)
	}
	waitFor("the fix, the new file, and the delete", func() bool {
		e, _ := c.Get("a")
		_, hasB := c.Get("b")
		_, hasC := c.Get("c")
		return e.Meta.Title == "v5" && !hasB && hasC
	})
	if err := c.LastError(); err != nil {
		t.Errorf("LastError() = %v after the fix, want nil", err)
	}

	stop.Store(true)
	wg.Wait()
	if v := torn.Load(); v != nil {
		t.Errorf("a reader saw a torn entry: %s", v)
	}
}

func TestReloadAfterDeletingEveryFile(t *testing.T) {
	dir := writeTree(t, map[string]string{"a.md": version(1)})
	c, err := content.New[page]("docs", content.Dir(dir))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(dir, "a.md")); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(2 * time.Second)
	for len(c.All()) != 0 {
		if time.Now().After(deadline) {
			t.Fatal("the collection still lists a.md after it was deleted")
		}
		time.Sleep(20 * time.Millisecond)
	}
}
