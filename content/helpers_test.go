package content_test

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/static/content"
)

// writeTree writes files (slash paths to contents) under a new temp dir and
// returns it.
func writeTree(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	for name, body := range files {
		p := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return dir
}

type page struct {
	content.Base `yaml:",inline"`
}

func load[T any](t *testing.T, files map[string]string, opts ...content.Option) *content.Collection[T] {
	t.Helper()
	c, err := content.New[T]("test", content.Dir(writeTree(t, files)), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// loadErr loads files and returns the diagnostics, failing when the load
// succeeds. Files are named relative to the collection dir.
func loadErr[T any](t *testing.T, files map[string]string, opts ...content.Option) []ax.Diagnostic {
	t.Helper()
	dir := writeTree(t, files)
	_, err := content.New[T]("test", content.Dir(dir), opts...)
	var le *content.LoadError
	if !errors.As(err, &le) {
		t.Fatalf("New: got %v, want a *LoadError", err)
	}
	for i := range le.Diagnostics {
		le.Diagnostics[i].File = strings.TrimPrefix(le.Diagnostics[i].File, filepath.ToSlash(dir)+"/")
	}
	return le.Diagnostics
}

func body[T any](t *testing.T, e *content.Entry[T]) string {
	t.Helper()
	var b bytes.Buffer
	if err := e.Body().Render(context.Background(), &b); err != nil {
		t.Fatal(err)
	}
	return b.String()
}

func get[T any](t *testing.T, c *content.Collection[T], id string) *content.Entry[T] {
	t.Helper()
	e, ok := c.Get(id)
	if !ok {
		t.Fatalf("Get(%q): not found", id)
	}
	return e
}

func diagLines(ds []ax.Diagnostic) string {
	var b strings.Builder
	for _, d := range ds {
		fmt.Fprintf(&b, "%s:%d:%d: %s %s\n", d.File, d.Line, d.Col, d.Code, d.Message)
	}
	return b.String()
}
