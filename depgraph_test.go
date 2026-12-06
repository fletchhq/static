package static_test

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const (
	self       = "github.com/fletchhq/static"
	fletchRoot = "github.com/fletchhq/fletch"
)

// allowedRoot are the only modules the root module's packages may depend on
// besides the standard library (RFC D1).
var allowedRoot = []string{
	self,
	fletchRoot + "/router",
	fletchRoot + "/cli",
	fletchRoot + "/ax",
	"golang.org/x/net",
	"github.com/andybalholm/brotli",
}

// forbiddenRoot must never reach the root module: the fletch meta-module,
// the content modules, and the heavy dependencies that belong to them and og.
var forbiddenRoot = []string{fletchRoot, "github.com/alecthomas/chroma", "golang.org/x/image", "github.com/yuin/goldmark",
	self + "/content", self + "/og"}

// forbiddenContent must never reach the content module, so a collection that
// does not highlight carries no Chroma and no image code.
var forbiddenContent = []string{self + "/content/highlight", "github.com/alecthomas/chroma", "golang.org/x/image", self + "/og"}

// allowedOG are the only modules the og card renderer may depend on besides
// the standard library: x/image and x/text, which its font parser imports.
var allowedOG = []string{self + "/og", "golang.org/x/image", "golang.org/x/text"}

func goOut(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("go", args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOWORK=off", "CGO_ENABLED=0")
	out, err := cmd.Output()
	if err != nil {
		stderr := ""
		if ee, ok := err.(*exec.ExitError); ok {
			stderr = string(ee.Stderr)
		}
		t.Fatalf("go %s: %v\n%s", strings.Join(args, " "), err, stderr)
	}
	return string(out)
}

// deps lists the non-test dependencies of pattern as importPath|standard|module.
func deps(t *testing.T, dir, pattern string) [][3]string {
	t.Helper()
	out := goOut(t, dir, "list", "-deps", "-f", "{{.ImportPath}}|{{.Standard}}|{{with .Module}}{{.Path}}{{end}}", pattern)
	var rows [][3]string
	for line := range strings.Lines(out) {
		f := strings.Split(strings.TrimSpace(line), "|")
		if len(f) == 3 {
			rows = append(rows, [3]string{f[0], f[1], f[2]})
		}
	}
	if len(rows) == 0 {
		t.Fatalf("go list -deps %s listed nothing", pattern)
	}
	return rows
}

func under(path, prefix string) bool { return path == prefix || strings.HasPrefix(path, prefix+"/") }

func TestRootModuleDependencies(t *testing.T) {
	for _, r := range deps(t, ".", "./...") {
		if r[1] == "true" {
			continue
		}
		ok := false
		for _, a := range allowedRoot {
			ok = ok || under(r[0], a)
		}
		if !ok {
			t.Errorf("root module depends on %s (module %q), outside the allowed set", r[0], r[2])
		}
		if r[0] == fletchRoot {
			t.Errorf("root module imports the %s meta-module; take static.App instead", fletchRoot)
		}
		for _, f := range forbiddenRoot[1:] {
			if under(r[0], f) {
				t.Errorf("root module depends on %s", r[0])
			}
		}
	}
}

func TestOGModuleDependencies(t *testing.T) {
	for _, r := range deps(t, "og", "./...") {
		if r[1] == "true" {
			continue
		}
		ok := false
		for _, a := range allowedOG {
			ok = ok || under(r[0], a)
		}
		if !ok {
			t.Errorf("og depends on %s (module %q), outside the allowed set", r[0], r[2])
		}
	}
}

// TestContentNeverImportsRoot keeps the content modules free of the exporter,
// so a collection's Params plugs into static.Paths without a cycle. It runs
// once those modules exist.
func TestContentNeverImportsRoot(t *testing.T) {
	for _, mod := range []string{"content", "content/highlight", "og"} {
		if _, err := os.Stat(filepath.Join(mod, "go.mod")); err != nil {
			continue
		}
		for _, r := range deps(t, mod, "./...") {
			if r[0] == self || under(r[0], self+"/statictest") {
				t.Errorf("%s depends on %s", mod, r[0])
			}
		}
	}
}

func TestContentModuleDependencies(t *testing.T) {
	for _, r := range deps(t, "content", "./...") {
		for _, f := range forbiddenContent {
			if under(r[0], f) {
				t.Errorf("content depends on %s", r[0])
			}
		}
	}
}

func TestGoModHasNoRootRequireOrReplace(t *testing.T) {
	b, err := os.ReadFile("go.mod")
	if err != nil {
		t.Fatal(err)
	}
	if regexp.MustCompile(`(?m)^\s*` + regexp.QuoteMeta(fletchRoot) + `\s+v`).Match(b) {
		t.Errorf("go.mod requires the %s meta-module", fletchRoot)
	}
	if regexp.MustCompile(`(?m)^replace\b`).Match(b) {
		t.Error("go.mod has a replace directive")
	}
}

// TestNoNode is the no-Node guard: nothing in the repository installs or
// runs Node or npm.
func TestNoNode(t *testing.T) {
	nodeFiles := map[string]bool{"package.json": true, "package-lock.json": true, "pnpm-lock.yaml": true,
		"yarn.lock": true, "bun.lockb": true, ".npmrc": true, ".nvmrc": true, "node_modules": true}
	execNode := regexp.MustCompile(`exec\.Command(Context)?\([^)]*"(node|npm|npx|pnpm|yarn|bun)"`)
	err := filepath.WalkDir(".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == ".git" || d.Name() == "testdata") {
			return filepath.SkipDir
		}
		if nodeFiles[d.Name()] {
			t.Errorf("%s: Node tooling in the repository", p)
		}
		if !d.IsDir() && strings.HasSuffix(p, ".go") {
			b, err := os.ReadFile(p)
			if err != nil {
				return err
			}
			if execNode.Match(b) {
				t.Errorf("%s runs a Node tool", p)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
