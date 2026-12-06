package content

import (
	"encoding/json"
	"os"
	"testing"
)

// TestSluggerMatchesGithubSlugger checks slugs against outputs of
// github-slugger 2.0.0 itself (testdata/slugger.json): single slugs with
// Unicode, punctuation, emoji, and case edge cases, and a sequence through
// one slugger that exercises the -1/-2 repeat suffixes.
func TestSluggerMatchesGithubSlugger(t *testing.T) {
	b, err := os.ReadFile("testdata/slugger.json")
	if err != nil {
		t.Fatal(err)
	}
	var cases struct {
		Slug     [][2]string `json:"slug"`
		Sequence [][2]string `json:"sequence"`
	}
	if err := json.Unmarshal(b, &cases); err != nil {
		t.Fatal(err)
	}
	for _, c := range cases.Slug {
		if got := slugify(c[0]); got != c[1] {
			t.Errorf("slugify(%q) = %q, want %q", c[0], got, c[1])
		}
	}
	s := newSlugger()
	for _, c := range cases.Sequence {
		if got := s.slug(c[0]); got != c[1] {
			t.Errorf("slug(%q) in sequence = %q, want %q", c[0], got, c[1])
		}
	}
}
