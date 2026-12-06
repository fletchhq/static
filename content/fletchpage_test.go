package content_test

import (
	"encoding/json"
	"os"
	"slices"
	"testing"

	"github.com/fletchhq/static/content"
)

// DocMeta mirrors the docs schema of fletch-website's content.config.ts at
// 752e312, the commit testdata/fletchpage was copied from.
type DocMeta struct {
	Title       string   `yaml:"title" validate:"required"`
	Description string   `yaml:"description" validate:"required"`
	SEOTitle    string   `yaml:"seoTitle"`
	OGTitle     string   `yaml:"ogTitle"`
	OGSubtitle  string   `yaml:"ogSubtitle"`
	OGImageAlt  string   `yaml:"ogImageAlt"`
	Badge       string   `yaml:"badge" validate:"omitempty,oneof=crest live nock quiver pubsub ax"`
	Package     string   `yaml:"package"`
	Packages    []string `yaml:"packages"`
	Offline     string   `yaml:"offline"`
}

func loadFletchPage(t *testing.T, opts ...content.Option) *content.Collection[DocMeta] {
	t.Helper()
	docs, err := content.New[DocMeta]("docs", content.Dir("testdata/fletchpage/docs"), opts...)
	if err != nil {
		t.Fatal(err)
	}
	return docs
}

func TestFletchPageDocsLoad(t *testing.T) {
	docs := loadFletchPage(t)
	if got := len(docs.All()); got != 37 {
		t.Fatalf("loaded %d docs, want 37", got)
	}
	e, ok := docs.Get("data/nock")
	if !ok {
		t.Fatal(`Get("data/nock") found nothing`)
	}
	if e.Meta.Badge != "nock" || e.Meta.Title == "" || e.Words < 500 {
		t.Errorf("data/nock: badge %q, title %q, %d words", e.Meta.Badge, e.Meta.Title, e.Words)
	}
}

// TestHeadingIDParity is the M2 anchor gate: for every fletch.page doc, the
// heading IDs equal the ones Astro (github-slugger) wrote into dist/ at
// 752e312, in order.
func TestHeadingIDParity(t *testing.T) {
	b, err := os.ReadFile("testdata/fletchpage/astro-heading-ids.json")
	if err != nil {
		t.Fatal(err)
	}
	var want map[string][]struct {
		Level int    `json:"level"`
		ID    string `json:"id"`
	}
	if err := json.Unmarshal(b, &want); err != nil {
		t.Fatal(err)
	}
	docs := loadFletchPage(t)
	if len(want) != len(docs.All()) {
		t.Fatalf("golden has %d docs, collection %d", len(want), len(docs.All()))
	}
	total, diff := 0, 0
	for id, hs := range want {
		e, ok := docs.Get(id)
		if !ok {
			t.Errorf("%s: not in the collection", id)
			continue
		}
		var w, g []string
		for _, h := range hs {
			w = append(w, h.ID)
		}
		for _, h := range e.Headings {
			g = append(g, h.ID)
		}
		total += len(w)
		if !slices.Equal(g, w) {
			diff++
			t.Errorf("%s: heading IDs differ\n got: %q\nwant: %q", id, g, w)
		}
	}
	t.Logf("%d docs, %d heading IDs, %d docs differ", len(want), total, diff)
}
