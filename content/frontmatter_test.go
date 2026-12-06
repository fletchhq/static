package content_test

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fletchhq/static/content"
)

// TestF11BadgeOutsideEnum reproduces RFC finding F11: fletch.page's
// ecosystem/sight.md with badge: 'v0.3.0', outside the enum, must fail with
// the exact file:line:col of the value.
func TestF11BadgeOutsideEnum(t *testing.T) {
	dir := t.TempDir()
	if err := os.CopyFS(dir, os.DirFS("testdata/fletchpage")); err != nil {
		t.Fatal(err)
	}
	sight := filepath.Join(dir, "docs", "ecosystem", "sight.md")
	b, err := os.ReadFile(sight)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.SplitAfter(string(b), "\n")
	lines = append(lines[:7], append([]string{"badge: 'v0.3.0'\n"}, lines[7:]...)...)
	if err := os.WriteFile(sight, []byte(strings.Join(lines, "")), 0o644); err != nil {
		t.Fatal(err)
	}

	t.Chdir(dir)
	_, err = content.New[DocMeta]("docs", content.Dir("docs"))
	var le *content.LoadError
	if !errors.As(err, &le) {
		t.Fatalf("New: %v, want a *LoadError", err)
	}
	want := "docs/ecosystem/sight.md:8:8: STATIC_FRONTMATTER badge: \"v0.3.0\" must be one of crest, live, nock, quiver, pubsub, ax\n"
	if got := diagLines(le.Diagnostics); got != want {
		t.Errorf("diagnostics:\n%s\nwant:\n%s", got, want)
	}
	if !strings.Contains(err.Error(), strings.TrimSuffix(want, "\n")) {
		t.Errorf("Error() does not carry the diagnostic:\n%s", err)
	}
}

type strictMeta struct {
	Title  string `yaml:"title" toml:"title" validate:"required"`
	Weight int    `yaml:"weight" toml:"weight" validate:"max=10"`
	Kind   string `yaml:"kind" toml:"kind" validate:"omitempty,oneof=guide ref"`
}

func (m strictMeta) Validate() error {
	if m.Title == "forbidden" {
		return errors.New("title may not be forbidden")
	}
	return nil
}

// TestFrontmatterCollectsEveryError checks that one load reports every
// problem of every file, each at its position.
func TestFrontmatterCollectsEveryError(t *testing.T) {
	ds := loadErr[strictMeta](t, map[string]string{
		"a.md":     "---\ntitle: A\ncolour: red\n---\nbody\n",
		"b.md":     "---\ntitle: B\nweight: heavy\n---\n",
		"c.md":     "---\nweight: 11\nkind: blog\n---\n",
		"d.md":     "---\ntitle: [unclosed\n---\n",
		"e.md":     "---\ntitle: E\n",
		"f.md":     "---\ntitle: forbidden\n---\n",
		"g.md":     "+++\ntitle = \"G\"\nshade = \"blue\"\n+++\n",
		"h.md":     "+++\ntitle = \"H\"\nkind = \"blog\"\n+++\n",
		"i.md":     "+++\ntitle = \n+++\n",
		"ok.md":    "---\ntitle: fine\n---\n# Fine\n",
		"none.md":  "no frontmatter at all\n",
		"list.md":  "---\n- a\n- b\n---\n",
		"empty.md": "---\n---\n",
	})
	want := strings.Join([]string{
		`a.md:3:1: STATIC_FRONTMATTER unknown key "colour"`,
		"b.md:3:9: STATIC_FRONTMATTER weight: cannot unmarshal !!str `heavy` into int",
		`c.md:1:1: STATIC_FRONTMATTER title is required`,
		`c.md:2:9: STATIC_FRONTMATTER weight: 11 must be at most 10`,
		`c.md:3:7: STATIC_FRONTMATTER kind: "blog" must be one of guide, ref`,
		`d.md:2:1: STATIC_FRONTMATTER did not find expected ',' or ']'`,
		`e.md:1:1: STATIC_FRONTMATTER frontmatter is not closed: add the closing delimiter`,
		`empty.md:1:1: STATIC_FRONTMATTER title is required`,
		`f.md:1:1: STATIC_FRONTMATTER title may not be forbidden`,
		`g.md:3:1: STATIC_FRONTMATTER unknown key "shade"`,
		`h.md:3:8: STATIC_FRONTMATTER kind: "blog" must be one of guide, ref`,
		`i.md:2:9: STATIC_FRONTMATTER unexpected character U+000A at start of value`,
		`list.md:2:1: STATIC_FRONTMATTER frontmatter must be a mapping of keys to values`,
		`none.md:1:1: STATIC_FRONTMATTER title is required`,
	}, "\n") + "\n"
	if got := diagLines(ds); got != want {
		t.Errorf("diagnostics:\n%s\nwant:\n%s", got, want)
	}
}
