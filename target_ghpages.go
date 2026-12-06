package static

import (
	"context"
	"fmt"
	"html"
	"net"
	"os"
	"path"
	"path/filepath"
	"strings"

	"github.com/fletchhq/fletch/ax"
)

// GitHubPages returns the target for GitHub Pages: .nojekyll, 404.html, a
// CNAME file for a custom domain, and HTML stub pages for redirects, because
// the host has no redirect or header rules. Page policies go into <meta>.
func GitHubPages() Target { return ghPagesTarget{} }

type ghPagesTarget struct{}

func (ghPagesTarget) Name() string { return "github-pages" }

func (ghPagesTarget) Limits() Limits { return Limits{RedirectPages: true} }

func (ghPagesTarget) Write(_ context.Context, s *Built, out *os.Root) error {
	if err := writeFiles(out, s.Files); err != nil {
		return err
	}
	for _, name := range sortedKeys(s.HostFiles) {
		if err := out.WriteFile(name, s.HostFiles[name], 0o644); err != nil {
			return err
		}
	}
	if err := out.WriteFile(".nojekyll", nil, 0o644); err != nil {
		return err
	}
	if _, ok := s.File("CNAME"); !ok && s.CNAME != "" {
		return out.WriteFile("CNAME", []byte(s.CNAME+"\n"), 0o644)
	}
	return nil
}

// ghCNAME is the custom domain to write: the explicit one, or the host of
// the site URL unless it is a github.io, localhost or loopback address.
func ghCNAME(explicit string, site string, hasURL bool) string {
	if explicit != "" {
		return explicit
	}
	if !hasURL {
		return ""
	}
	host := hostOnly(site)
	switch {
	case host == "", host == "localhost", strings.HasSuffix(host, ".localhost"), strings.HasSuffix(host, ".github.io"), host == "github.io":
		return ""
	}
	if ip := net.ParseIP(host); ip != nil {
		return ""
	}
	return host
}

func hostOnly(u string) string {
	u = strings.TrimPrefix(strings.TrimPrefix(u, "https://"), "http://")
	u, _, _ = strings.Cut(u, "/")
	if h, _, err := net.SplitHostPort(u); err == nil {
		u = h
	}
	return strings.ToLower(strings.Trim(u, "[]"))
}

func validCNAME(s string) bool {
	return s != "" && !strings.ContainsAny(s, "/: \t\n") && strings.Contains(s, ".")
}

// addRedirectStubs turns the redirects into HTML pages that refresh to the
// target. A rule with a splat or placeholder, or one on a non-HTML file, has
// no stub and is S012.
func (e *exporter) addRedirectStubs(b *Built) {
	fail := func(from, msg string) {
		e.diags.add(diagSpec{code: CodeHostLimit, severity: ax.SeverityError, path: from, message: msg,
			hint: "List each URL as its own redirect, or move the redirect into the app's links"})
	}
	for _, r := range b.Redirects {
		switch {
		case dynamicRule(r.From):
			fail(r.From, fmt.Sprintf("redirect %s -> %s uses a splat or placeholder; %s serves static files and cannot redirect a pattern", r.From, r.To, e.target.Name()))
			continue
		case hasExt(r.From) && !strings.HasSuffix(r.From, ".html"):
			fail(r.From, fmt.Sprintf("redirect %s: a stub page would be served as %s, which browsers do not follow", r.From, path.Ext(r.From)))
			continue
		}
		body := redirectStub(e.site.String(), withBase(b.Base, r.To))
		for _, p := range stubPaths(r.From, b.Slash) {
			b.Files = append(b.Files, File{Path: p, URL: r.From, ContentType: "text/html; charset=utf-8", Kind: "redirect", Data: body})
		}
	}
}

// stubPaths are the files that answer a redirect's source: the flat or
// directory form for the slash policy, and for Never also the directory
// index, so /old/ works too.
func stubPaths(from string, slash SlashPolicy) []string {
	if hasExt(from) {
		return []string{strings.TrimPrefix(from, "/")}
	}
	main := outputFile(from, true, slash)
	if slash == Always || from == "/" {
		return []string{main}
	}
	return []string{main, strings.Trim(from, "/") + "/index.html"}
}

func redirectStub(site, to string) []byte {
	canonical := to
	if strings.HasPrefix(to, "/") && !strings.HasPrefix(to, "//") && hostOnly(site) != "localhost" {
		canonical = site + to
	}
	return []byte(fmt.Sprintf(`<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<title>Redirecting</title>
<meta http-equiv="refresh" content="0;url=%[1]s">
<link rel="canonical" href="%[2]s">
<meta name="robots" content="noindex">
</head>
<body>
<p>Redirecting to <a href="%[1]s">%[1]s</a>.</p>
</body>
</html>
`, html.EscapeString(to), html.EscapeString(canonical)))
}

// PagesWorkflow is the GitHub Actions workflow that exports the site with
// Go alone and deploys it to GitHub Pages.
func PagesWorkflow(outDir string) string {
	return fmt.Sprintf(`name: Deploy to GitHub Pages

on:
  push:
    branches: [main]
  workflow_dispatch:

permissions:
  contents: read
  pages: write
  id-token: write

concurrency:
  group: pages
  cancel-in-progress: false

jobs:
  deploy:
    runs-on: ubuntu-latest
    environment:
      name: github-pages
      url: ${{ steps.deployment.outputs.page_url }}
    steps:
      - uses: actions/checkout@v7
      - uses: actions/setup-go@v7
        with:
          go-version-file: go.mod
      - id: pages
        uses: actions/configure-pages@v6
      - name: Export
        env:
          CGO_ENABLED: "0"
        run: go run . export --target github-pages --out %s --url "${{ steps.pages.outputs.base_url }}"
      - uses: actions/upload-pages-artifact@v5
        with:
          path: %s
      - id: deployment
        uses: actions/deploy-pages@v5
`, outDir, outDir)
}

// WritePagesWorkflow creates projectDir/.github/workflows/pages.yml. It
// never overwrites a file: created is false when one exists.
func WritePagesWorkflow(projectDir, outDir string) (file string, created bool, err error) {
	dir := filepath.Join(projectDir, ".github", "workflows")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", false, err
	}
	return createFile(filepath.Join(dir, "pages.yml"), PagesWorkflow(filepath.ToSlash(filepath.Clean(outDir))))
}
