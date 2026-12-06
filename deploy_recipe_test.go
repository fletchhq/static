package static_test

import (
	"os"
	"strings"
	"testing"
)

// TestSplitDeployRecipe keeps the CI recipe in the order that makes it
// safe: backend, verify, static site, verify through the site.
func TestSplitDeployRecipe(t *testing.T) {
	b, err := os.ReadFile("deploy/github-actions/split-deploy.yml")
	if err != nil {
		t.Fatal(err)
	}
	recipe := string(b)
	last := -1
	for _, step := range []string{
		"FLETCH_BUILD_ID: ${{ github.sha }}",
		"run: ship deploy production",
		"run: go run . export --target cloudflare --out dist --verify-backend --require-build-match",
		"uses: cloudflare/wrangler-action@v3",
		"run: go run . verify-backend --dir dist --site-check --require-build-match",
	} {
		i := strings.Index(recipe, step)
		if i < 0 {
			t.Fatalf("recipe lacks %q", step)
		}
		if i < last {
			t.Fatalf("%q is out of order", step)
		}
		last = i
	}
	if strings.Contains(recipe, "\t") {
		t.Fatal("YAML must not contain tabs")
	}
}
