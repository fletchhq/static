package main

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/fletchhq/fletch/ax"
	"github.com/fletchhq/fletch/cli"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/statictest"
)

// treeSum hashes every path and file under dir in sorted order.
func treeSum(t *testing.T, dir string) string {
	t.Helper()
	h := sha256.New()
	err := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, _ := filepath.Rel(dir, p)
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		fmt.Fprintf(h, "%s %x\n", filepath.ToSlash(rel), sum)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return hex.EncodeToString(h.Sum(nil))
}

func TestExportIsByteIdentical(t *testing.T) {
	var sums []string
	for range 2 {
		out := filepath.Join(t.TempDir(), "dist")
		rep, err := static.New(newApp(), siteOptions()...).Export(context.Background(), static.ExportOptions{Out: out, Verify: true})
		if err != nil {
			t.Fatalf("export: %v\n%+v", err, rep.Diagnostics)
		}
		for _, d := range rep.Diagnostics {
			if d.Severity != ax.SeverityInfo {
				t.Errorf("%s %s: %s", d.Code, d.Path, d.Message)
			}
		}
		sums = append(sums, treeSum(t, out))
	}
	if sums[0] != sums[1] {
		t.Fatalf("two exports differ: %s vs %s", sums[0], sums[1])
	}
	t.Logf("tree sha256 %s", sums[0])
}

func TestBrochureExport(t *testing.T) {
	res := statictest.Export(t, newApp(), siteOptions()...).OK()

	for _, f := range []string{"index.html", "services.html", "work.html", "about.html", "contact.html",
		"404.html", "site.css", "favicon.svg", "sitemap.xml", "robots.txt", "_headers", "_redirects"} {
		if !res.HasFile(f) {
			t.Errorf("missing %s", f)
		}
	}
	alpine := 0
	for _, f := range res.Report.Files {
		if strings.HasPrefix(f.Path, "_fletch/alpine/") {
			alpine++
		}
	}
	if alpine != 2 {
		t.Errorf("exported %d Alpine scripts, want the plugin and the CSP build", alpine)
	}
	if res.HasFile("not-found.html") {
		t.Error("the 404 source page was exported as a page")
	}

	for _, f := range []string{"index.html", "contact.html", "404.html"} {
		if body := res.File(f); strings.Contains(body, "nonce") {
			t.Errorf("%s still has a nonce", f)
		}
	}
	if res.Report.CSP != static.CSPGlobal {
		t.Errorf("CSP strategy = %s, want global: every page shares the layout", res.Report.CSP)
	}
	csp := res.Header("/contact", "Content-Security-Policy")
	if !strings.Contains(csp, "script-src 'self' 'sha256-") || !strings.Contains(csp, "form-action 'self' https://formspree.io") {
		t.Errorf("CSP = %s", csp)
	}
	if !strings.Contains(res.File("contact.html"), `action="https://formspree.io/f/xbrochure"`) || res.HasDiagnostic(static.CodeCSRF, "") {
		t.Error("the Formspree form must export without S002")
	}
	if r := res.Get("/missing"); r.StatusCode != 404 {
		t.Errorf("/missing = %d", r.StatusCode)
	} else if b, _ := io.ReadAll(r.Body); !bytes.Contains(b, []byte("Page not found")) {
		t.Errorf("404 body = %s", b)
	}
	if loc, status, ok := res.Redirect("/home"); !ok || loc != "/" || status != 301 {
		t.Errorf("/home -> %q %d", loc, status)
	}
	if got := res.Header("/", "Strict-Transport-Security"); got == "" {
		t.Error("HSTS missing from the export")
	}
}

func TestCommandsAreOnTheApp(t *testing.T) {
	public, err := filepath.Abs("public")
	if err != nil {
		t.Fatal(err)
	}
	t.Chdir(t.TempDir())
	t.Setenv("NO_COLOR", "1")
	app := newApp()
	app.Command(static.New(app, append(siteOptions(), static.Public(public))...).Commands()...)
	var out bytes.Buffer
	r := cli.Runner{Stdout: &out, Stderr: &out}
	r.Add(app.Commands()...)
	if err := r.Run(context.Background(), []string{"export", "--out", "dist"}); err != nil {
		t.Fatalf("export: %v\n%s", err, out.String())
	}
	if !strings.Contains(out.String(), "exported 5 pages") {
		t.Errorf("output:\n%s", out.String())
	}
	if _, err := os.Stat("dist/contact.html"); err != nil {
		t.Error(err)
	}
}
