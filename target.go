package static

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path"
	"slices"
	"strconv"
	"strings"
)

// Target writes an export for one kind of host.
type Target interface {
	Name() string
	// Limits are the host's rule budgets and capabilities.
	Limits() Limits
	// Write writes s into out.
	Write(ctx context.Context, s *Built, out *os.Root) error
}

// Limits describe what a host can express. A zero count means no limit.
type Limits struct {
	// Headers reports whether the host sets response headers from a file.
	Headers bool `json:"headers"`
	// Redirects reports whether the host runs redirect rules from a file.
	Redirects           bool `json:"redirects"`
	MaxStaticRedirects  int  `json:"max_static_redirects,omitempty"`
	MaxDynamicRedirects int  `json:"max_dynamic_redirects,omitempty"`
	MaxRedirectLine     int  `json:"max_redirect_line,omitempty"`
	MaxHeaderRules      int  `json:"max_header_rules,omitempty"`
	MaxHeaderLine       int  `json:"max_header_line,omitempty"`
	// RedirectPages reports whether the host gets redirects as HTML stub
	// pages instead of rules.
	RedirectPages bool `json:"redirect_pages,omitempty"`
	// MaxTotalRules is a budget shared by every redirect and header rule.
	MaxTotalRules int `json:"max_total_rules,omitempty"`
}

// File is one exported file.
type File struct {
	// Path is slash-separated and relative to the output root, such as
	// "docs/intro.html".
	Path string `json:"path"`
	// URL is the URL path the file answers, such as "/docs/intro".
	URL         string `json:"url"`
	ContentType string `json:"content_type,omitempty"`
	// Kind is "page", "file", "asset", "public", "generated" or "404".
	Kind  string `json:"kind"`
	Route string `json:"route,omitempty"`
	Data  []byte `json:"-"`
}

// Header is one response header line.
type Header struct {
	Name  string `json:"name"`
	Value string `json:"value"`
}

// HeaderRule sets headers on every URL that matches Path; a * matches the
// rest of the path.
type HeaderRule struct {
	Path    string   `json:"path"`
	Headers []Header `json:"headers"`
}

// Built is a finished export, ready for a Target.
type Built struct {
	URL       string         `json:"url"`
	Base      string         `json:"base,omitempty"`
	Slash     SlashPolicy    `json:"-"`
	Files     []File         `json:"files"`
	Redirects []RedirectRule `json:"redirects"`
	Headers   []HeaderRule   `json:"headers"`
	// CNAME is the custom domain a GitHub Pages export writes to CNAME.
	CNAME string `json:"cname,omitempty"`
	// Rewrites are static.Rewrite rules: status-200 host rewrites.
	Rewrites []RedirectRule `json:"rewrites,omitempty"`
	// Split describes the backend of a split deploy, and the proxy rules
	// a target writes for it. It is nil without static.Backend.
	Split *Manifest `json:"split,omitempty"`
	// HostFiles holds public/_redirects and public/_headers, which a target
	// merges with its generated rules or copies verbatim.
	HostFiles map[string][]byte `json:"-"`
}

// File returns the file with the given output path.
func (b *Built) File(p string) (*File, bool) {
	for i := range b.Files {
		if b.Files[i].Path == p {
			return &b.Files[i], true
		}
	}
	return nil, false
}

func writeFiles(out *os.Root, files []File) error {
	for _, f := range files {
		if dir := path.Dir(f.Path); dir != "." {
			if err := out.MkdirAll(dir, 0o755); err != nil {
				return err
			}
		}
		if err := out.WriteFile(f.Path, f.Data, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// TargetNames lists the built-in targets in the order commands show them.
var TargetNames = []string{"cloudflare", "vercel", "netlify", "github-pages", "plain"}

// TargetByName returns a built-in target: "cloudflare", "vercel", "netlify",
// "github-pages" (or "gh-pages") or "plain".
func TargetByName(name string) (Target, error) {
	switch name {
	case "", "cloudflare":
		return Cloudflare(), nil
	case "vercel":
		return Vercel(), nil
	case "netlify":
		return Netlify(), nil
	case "github-pages", "gh-pages":
		return GitHubPages(), nil
	case "plain":
		return Plain(), nil
	}
	return nil, fmt.Errorf("static: unknown target %q (have %s)", name, strings.Join(TargetNames, ", "))
}

// Plain returns the target for hosts with no rule files (S3, nginx, Caddy):
// the files, 404.html, and static-manifest.json listing redirects and
// headers for a custom pipeline.
func Plain() Target { return plainTarget{} }

type plainTarget struct{}

func (plainTarget) Name() string   { return "plain" }
func (plainTarget) Limits() Limits { return Limits{} }

func (plainTarget) Write(_ context.Context, s *Built, out *os.Root) error {
	if err := writeFiles(out, s.Files); err != nil {
		return err
	}
	for _, name := range sortedKeys(s.HostFiles) {
		if err := out.WriteFile(name, s.HostFiles[name], 0o644); err != nil {
			return err
		}
	}
	type entry struct {
		Path string `json:"path"`
		URL  string `json:"url"`
		Kind string `json:"kind"`
	}
	m := struct {
		URL       string         `json:"url"`
		Base      string         `json:"base,omitempty"`
		Files     []entry        `json:"files"`
		Redirects []RedirectRule `json:"redirects"`
		Headers   []HeaderRule   `json:"headers"`
		Rewrites  []RedirectRule `json:"rewrites,omitempty"`
		Split     *Manifest      `json:"split,omitempty"`
	}{URL: s.URL, Base: s.Base, Files: []entry{}, Redirects: s.Redirects, Headers: s.Headers, Rewrites: s.Rewrites, Split: s.Split}
	for _, f := range s.Files {
		m.Files = append(m.Files, entry{f.Path, f.URL, f.Kind})
	}
	if m.Redirects == nil {
		m.Redirects = []RedirectRule{}
	}
	if m.Headers == nil {
		m.Headers = []HeaderRule{}
	}
	b, err := json.MarshalIndent(m, "", "  ")
	if err != nil {
		return err
	}
	if err := writePlainSnippets(s, out); err != nil {
		return err
	}
	return out.WriteFile("static-manifest.json", append(b, '\n'), 0o644)
}

// Cloudflare returns the target for Cloudflare Workers Static Assets and
// Pages: _redirects, _headers and 404.html.
func Cloudflare() Target { return cloudflareTarget{} }

type cloudflareTarget struct{}

func (cloudflareTarget) Name() string { return "cloudflare" }

// Limits are Cloudflare's documented _redirects and _headers budgets.
func (cloudflareTarget) Limits() Limits {
	return Limits{
		Headers:             true,
		Redirects:           true,
		MaxStaticRedirects:  2000,
		MaxDynamicRedirects: 100,
		MaxRedirectLine:     1000,
		MaxHeaderRules:      100,
		MaxHeaderLine:       2000,
	}
}

func (cloudflareTarget) Write(_ context.Context, s *Built, out *os.Root) error {
	if err := writeRuleFiles(s, out, nil); err != nil {
		return err
	}
	return writeCloudflareWorker(s, out)
}

// writeRuleFiles writes the files with _redirects and _headers, the rule
// files Cloudflare and Netlify share.
func writeRuleFiles(s *Built, out *os.Root, first []string) error {
	if err := writeFiles(out, s.Files); err != nil {
		return err
	}
	gen := cloudflareRedirects(s)
	if len(first) > 0 {
		gen = append([]byte(strings.Join(first, "\n")+"\n"), gen...)
	}
	if b := mergeHostFile(gen, s.HostFiles["_redirects"]); len(b) > 0 {
		if err := out.WriteFile("_redirects", b, 0o644); err != nil {
			return err
		}
	}
	if b := mergeHostFile(cloudflareHeaders(s), s.HostFiles["_headers"]); len(b) > 0 {
		if err := out.WriteFile("_headers", b, 0o644); err != nil {
			return err
		}
	}
	return nil
}

func mergeHostFile(generated, public []byte) []byte {
	if len(public) == 0 {
		return generated
	}
	var b bytes.Buffer
	b.Write(generated)
	if len(generated) > 0 {
		b.WriteString("\n# public/\n")
	}
	b.Write(public)
	if !bytes.HasSuffix(public, []byte("\n")) {
		b.WriteByte('\n')
	}
	return b.Bytes()
}

// cfRedirectLines are the _redirects lines for s, with both slash forms of
// each page source and Cloudflare's :splat syntax.
func cfRedirectLines(s *Built) []string {
	var lines []string
	for _, r := range append(slices.Clone(s.Redirects), s.Rewrites...) {
		from := withBase(s.Base, r.From)
		to := withBase(s.Base, r.To)
		if strings.HasSuffix(from, "/*") && strings.HasSuffix(to, "*") {
			to = strings.TrimSuffix(to, "*") + ":splat"
		}
		status := strconv.Itoa(r.Status)
		lines = append(lines, from+" "+to+" "+status)
		if alt, ok := altSlash(from); ok {
			lines = append(lines, alt+" "+to+" "+status)
		}
	}
	return lines
}

func altSlash(p string) (string, bool) {
	if p == "/" || strings.Contains(p, "*") || strings.Contains(p, ":") || hasExt(strings.TrimSuffix(p, "/")) {
		return "", false
	}
	if strings.HasSuffix(p, "/") {
		return strings.TrimSuffix(p, "/"), true
	}
	return p + "/", true
}

func cloudflareRedirects(s *Built) []byte {
	lines := cfRedirectLines(s)
	if len(lines) == 0 {
		return nil
	}
	return []byte(strings.Join(lines, "\n") + "\n")
}

func cloudflareHeaders(s *Built) []byte {
	var b strings.Builder
	for i, r := range s.Headers {
		if i > 0 {
			b.WriteByte('\n')
		}
		b.WriteString(withBase(s.Base, r.Path))
		b.WriteByte('\n')
		for _, h := range r.Headers {
			b.WriteString("  " + h.Name + ": " + h.Value + "\n")
		}
	}
	return []byte(b.String())
}

// WranglerAssets is the wrangler.jsonc assets block for an export into dir.
func WranglerAssets(dir string, slash SlashPolicy) string {
	handling := "drop-trailing-slash"
	if slash == Always {
		handling = "force-trailing-slash"
	}
	return fmt.Sprintf(`  "assets": {
    "directory": %q,
    "not_found_handling": "404-page",
    "html_handling": %q
  }`, "./"+strings.TrimPrefix(path.Clean(dir), "./"), handling)
}

// WriteWranglerConfig creates projectDir/wrangler.jsonc with the assets
// block, or with WranglerProxy when proxy lists the globs of a proxied
// split export. It never overwrites a file: created is false when one
// exists.
func WriteWranglerConfig(projectDir, name, compatDate, outDir string, slash SlashPolicy, proxy ...string) (file string, created bool, err error) {
	file = projectDir + string(os.PathSeparator) + "wrangler.jsonc"
	block := WranglerAssets(outDir, slash)
	if len(proxy) > 0 {
		block = WranglerProxy(outDir, slash, proxy)
	}
	body := fmt.Sprintf("{\n  \"name\": %q,\n  \"compatibility_date\": %q,\n%s\n}\n", name, compatDate, block)
	return createFile(file, body)
}
