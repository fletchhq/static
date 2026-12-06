package content_test

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"
	"time"

	"github.com/fletchhq/static/content"
)

var blog = map[string]string{
	"first.md":  "---\ntitle: First\ndate: 2026-01-01\ntags: [go, web]\naliases: [/old/first]\n---\nOne.\n",
	"second.md": "---\ntitle: Second\ndate: 2026-03-01\ntags: [go]\nslug: second-post\n---\nTwo.\n",
	"pinned.md": "---\ntitle: Pinned\nweight: -1\ndate: 2025-01-01\n---\nPinned.\n",
	"same.md":   "---\ntitle: Same day\ndate: 2026-03-01\n---\nSame.\n",
	"draft.md":  "---\ntitle: Draft\ndraft: true\n---\nWIP.\n",
}

func ids[T any](es []*content.Entry[T]) string {
	var s []string
	for _, e := range es {
		s = append(s, e.ID)
	}
	return strings.Join(s, " ")
}

func TestCollectionQueries(t *testing.T) {
	t.Setenv("FLETCH_DEV", "")
	c := load[page](t, blog)
	if got, want := ids(c.All()), "pinned same second first"; got != want {
		t.Errorf("All() = %s, want %s (weight, then date newest first, then ID)", got, want)
	}
	if got := ids(c.Where(func(e *content.Entry[page]) bool { return e.Meta.Date.Year() == 2026 })); got != "same second first" {
		t.Errorf("Where = %s", got)
	}
	tax := c.Taxonomy("tags")
	if len(tax) != 2 || ids(tax["go"]) != "second first" || ids(tax["web"]) != "first" {
		t.Errorf("Taxonomy(tags) = %v", tax)
	}
	if len(c.Taxonomy("Tags")) != 2 || len(c.Taxonomy("nope")) != 0 {
		t.Error("Taxonomy by Go name or unknown field is wrong")
	}
	params, err := c.Params("slug")(context.Background())
	if err != nil || fmt.Sprint(params) != "[map[slug:pinned] map[slug:same] map[slug:second-post] map[slug:first]]" {
		t.Errorf("Params = %v, %v", params, err)
	}
	if got := c.Redirects(); len(got) != 1 || got[0] != (content.Redirect{From: "/old/first", ID: "first", Slug: "first"}) {
		t.Errorf("Redirects() = %v", got)
	}
	if _, ok := c.Get("draft"); ok {
		t.Error("a draft loaded without IncludeDrafts or FLETCH_DEV")
	}
}

func TestDrafts(t *testing.T) {
	t.Setenv("FLETCH_DEV", "1")
	if _, ok := load[page](t, blog).Get("draft"); !ok {
		t.Error("FLETCH_DEV=1 did not include drafts")
	}
	if _, ok := load[page](t, blog, content.IncludeDrafts(false)).Get("draft"); ok {
		t.Error("IncludeDrafts(false) did not win over FLETCH_DEV=1")
	}
	t.Setenv("FLETCH_DEV", "")
	if _, ok := load[page](t, blog, content.IncludeDrafts(true)).Get("draft"); !ok {
		t.Error("IncludeDrafts(true) did not include drafts")
	}
	ds := loadErr[page](t, map[string]string{
		"pub.md":   "---\ntitle: P\n---\n[wip](wip.md)\n",
		"wip.md":   "---\ntitle: W\ndraft: true\n---\n",
		"other.md": "---\ntitle: O\nslug: pub\n---\n",
	})
	if len(ds) != 2 {
		t.Fatalf("diagnostics:\n%s\nwant a duplicate slug and a link to a draft", diagLines(ds))
	}
	if d := ds[0]; d.File != "pub.md" || d.Code != content.CodeCollection || !strings.HasPrefix(d.Message, `slug "pub" is also used by `) ||
		!strings.HasSuffix(d.Message, "/other.md") {
		t.Errorf("duplicate slug: %s", diagLines(ds[:1]))
	}
	if got, want := diagLines(ds[1:]), "pub.md:4:1: STATIC_LINK link to wip.md: no entry \"wip\" in collection \"test\"\n"; got != want {
		t.Errorf("link to a draft: %s, want %s", got, want)
	}
}

func TestPaginate(t *testing.T) {
	c := load[page](t, blog)
	pages := content.Paginate(c.All(), 3)
	if len(pages) != 2 || ids(pages[0].Items) != "pinned same second" || ids(pages[1].Items) != "first" {
		t.Fatalf("pages = %+v", pages)
	}
	if p := pages[0]; p.Number != 1 || p.Total != 2 || p.Prev != 0 || p.Next != 2 {
		t.Errorf("page 1 = %+v", p)
	}
	if p := pages[1]; p.Number != 2 || p.Prev != 1 || p.Next != 0 {
		t.Errorf("page 2 = %+v", p)
	}
	if empty := content.Paginate[page](nil, 10); len(empty) != 1 || len(empty[0].Items) != 0 || empty[0].Total != 1 {
		t.Errorf("Paginate(nil) = %+v, want one empty page", empty)
	}
	if all := content.Paginate(c.All(), 0); len(all) != 1 || len(all[0].Items) != 4 {
		t.Errorf("Paginate(per 0) = %+v", all)
	}
}

func TestEntryReadingTime(t *testing.T) {
	c := load[page](t, map[string]string{"a.md": "---\ntitle: A\n---\n" + strings.Repeat("word ", 401) + "\n"})
	e := get(t, c, "a")
	if e.ReadingTime(200) != 3*time.Minute || e.ReadingTime(0) != 3*time.Minute || e.ReadingTime(1000) != time.Minute {
		t.Errorf("ReadingTime: %v %v %v for %d words", e.ReadingTime(200), e.ReadingTime(0), e.ReadingTime(1000), e.Words)
	}
}

func TestCheckFailsLoad(t *testing.T) {
	ds := loadErr[page](t, blog, content.Check(func(c *content.Collection[page]) error {
		if len(c.All()) != 3 {
			return fmt.Errorf("nav lists 3 pages, collection has %d", len(c.All()))
		}
		return nil
	}))
	if len(ds) != 1 || ds[0].Code != content.CodeCollection || !strings.Contains(ds[0].Message, "nav lists 3 pages, collection has 4") {
		t.Errorf("diagnostics = %s", diagLines(ds))
	}
}

func TestEmbedAndAuto(t *testing.T) {
	fsys := fstest.MapFS{
		"content/blog/a.md": {Data: []byte("---\ntitle: Embedded\n---\n")},
	}
	c, err := content.New[page]("blog", content.Embed(fsys, "content/blog"))
	if err != nil {
		t.Fatal(err)
	}
	if e := get(t, c, "a"); e.File != "content/blog/a.md" || e.Meta.Title != "Embedded" {
		t.Errorf("entry %s %q", e.File, e.Meta.Title)
	}

	dir := t.TempDir()
	t.Chdir(dir)
	if err := os.MkdirAll("content/blog", 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile("content/blog/a.md", []byte("---\ntitle: Disk\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	t.Setenv("FLETCH_DEV", "1")
	c, err = content.New[page]("blog", content.Auto(fsys, "content/blog"))
	if err != nil || get(t, c, "a").Meta.Title != "Disk" {
		t.Fatalf("Auto with FLETCH_DEV=1 did not read disk: %v", err)
	}
	t.Setenv("FLETCH_DEV", "")
	c, err = content.New[page]("blog", content.Auto(fsys, "content/blog"))
	if err != nil || get(t, c, "a").Meta.Title != "Embedded" {
		t.Fatalf("Auto without FLETCH_DEV did not read the embed: %v", err)
	}
	if _, err := content.New[page]("blog", content.Embed(fsys, "../bad")); err == nil {
		t.Error("Embed with an invalid dir loaded")
	}
}

func TestGitDates(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	dir := writeTree(t, map[string]string{
		"docs/a.md": "---\ntitle: A\n---\n",
		"docs/b.md": "---\ntitle: B\nupdated: 2020-05-05\n---\n",
		"docs/c.md": "---\ntitle: C\n---\n",
	})
	git := func(date string, args ...string) {
		t.Helper()
		cmd := exec.Command("git", args...)
		cmd.Dir = dir
		cmd.Env = append(os.Environ(), "GIT_AUTHOR_DATE="+date+"T12:00:00Z", "GIT_COMMITTER_DATE="+date+"T12:00:00Z",
			"GIT_AUTHOR_NAME=t", "GIT_AUTHOR_EMAIL=t@example.com", "GIT_COMMITTER_NAME=t", "GIT_COMMITTER_EMAIL=t@example.com",
			"GIT_CONFIG_GLOBAL=/dev/null", "GIT_CONFIG_SYSTEM=/dev/null")
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, out)
		}
	}
	git("2026-01-01", "init", "-q")
	git("2026-01-01", "add", ".")
	git("2026-01-01", "commit", "-q", "-m", "one")
	if err := os.WriteFile(filepath.Join(dir, "docs", "a.md"), []byte("---\ntitle: A2\n---\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	git("2026-02-03", "commit", "-q", "-am", "two")

	c, err := content.New[page]("docs", content.Dir(filepath.Join(dir, "docs")), content.GitDates())
	if err != nil {
		t.Fatal(err)
	}
	for id, want := range map[string]string{"a": "2026-02-03", "b": "2020-05-05", "c": "2026-01-01"} {
		if got := get(t, c, id).Updated.Format(time.DateOnly); got != want {
			t.Errorf("%s: Updated = %s, want %s", id, got, want)
		}
	}

	plain, err := content.New[page]("docs", content.Dir(writeTree(t, map[string]string{"a.md": "---\ntitle: A\n---\n"})), content.GitDates())
	if err != nil {
		t.Fatal(err)
	}
	if u := get(t, plain, "a").Updated; !u.IsZero() {
		t.Errorf("outside a repository Updated = %v, want zero", u)
	}
}

func TestLoadErrorIsReturnedAsIs(t *testing.T) {
	_, err := content.New[page]("x", content.Dir(filepath.Join(t.TempDir(), "missing")))
	var le *content.LoadError
	if err == nil || errors.As(err, &le) {
		t.Errorf("missing dir: %v, want a plain error", err)
	}
}
