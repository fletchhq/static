package content_test

import (
	"fmt"
	"html"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/fletchhq/static/content"
)

func TestCalloutsMatchCalloutsMJS(t *testing.T) {
	c := load[page](t, map[string]string{"a.md": `---
title: A
---
> [!NOTE]
> The only optional module that needs CGO is ` + "`images/vips`" + `.

> [!WARNING: Heads up] Migrations run **inside** a transaction.
> Second line.

> [!DIAGNOSTIC]

> A plain quote.
`})
	want := `<aside class="callout callout-note"><div class="callout-label">Note</div>
<p>The only optional module that needs CGO is <code>images/vips</code>.</p>
</aside>
<aside class="callout callout-warning"><div class="callout-label">Heads up</div>
<p>Migrations run <strong>inside</strong> a transaction.
Second line.</p>
</aside>
<aside class="callout callout-diagnostic"><div class="callout-label">Diagnostic</div>
</aside>
<blockquote>
<p>A plain quote.</p>
</blockquote>
`
	if got := body(t, get(t, c, "a")); got != want {
		t.Errorf("body:\n%s\nwant:\n%s", got, want)
	}
}

func TestCodeTabsMatchCodeTabsMJS(t *testing.T) {
	c := load[page](t, map[string]string{"a.md": "---\ntitle: A\n---\n" +
		"```go tab=\"Go\"\nx := 1\n```\n\n```crest tab=\"Crest\"\n<p>{x}</p>\n```\n\nBetween.\n\n```sh tab=\"Shell\"\nls\n```\n\n```sh\nplain\n```\n"})
	want := `<div class="code-tabs" data-tabs="Go|Crest"><pre data-language="go"><code class="language-go">x := 1
</code></pre>
<pre data-language="crest"><code class="language-crest">&lt;p&gt;{x}&lt;/p&gt;
</code></pre>
</div>
<p>Between.</p>
<div class="code-tabs" data-tabs="Shell"><pre data-language="sh"><code class="language-sh">ls
</code></pre>
</div>
<pre data-language="sh"><code class="language-sh">plain
</code></pre>
`
	if got := body(t, get(t, c, "a")); got != want {
		t.Errorf("body:\n%s\nwant:\n%s", got, want)
	}
}

func TestGFMFootnotesDefinitionLists(t *testing.T) {
	c := load[page](t, map[string]string{"a.md": `---
title: A
---
| Left | Right |
| :--- | ----: |
| a | b |

- [x] done
- [ ] todo

~~gone~~ https://fletch.page "quotes" -- dashes

Term
: Definition

Note[^1].

[^1]: The footnote.
`})
	got := body(t, get(t, c, "a"))
	for _, want := range []string{
		`<th align="left">Left</th>`, `<td align="right">b</td>`,
		`<li><input checked="" disabled="" type="checkbox"> done</li>`,
		`<del>gone</del>`, `<a href="https://fletch.page">https://fletch.page</a>`,
		`&quot;quotes&quot; -- dashes`,
		"<dl>\n<dt>Term</dt>\n<dd>Definition</dd>\n</dl>",
		`<sup id="fnref:1"><a href="#fn:1" class="footnote-ref" role="doc-noteref">1</a></sup>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("body lacks %s:\n%s", want, got)
		}
	}
	if strings.Contains(got, "style=") {
		t.Errorf("body has a style attribute, which a hash CSP blocks:\n%s", got)
	}
}

func TestHeadingsTOCAndText(t *testing.T) {
	c := load[page](t, map[string]string{"a.md": "---\ntitle: A\n---\n" +
		"# Top\n\n## `fletch db` CLI &amp; *more*\n\n### Options\n\n## Options\n\nSome words here.\n\n```go\nfunc main() {}\n```\n"})
	e := get(t, c, "a")
	want := []content.Heading{
		{Level: 1, Text: "Top", ID: "top"},
		{Level: 2, Text: "fletch db CLI & more", ID: "fletch-db-cli--more"},
		{Level: 3, Text: "Options", ID: "options"},
		{Level: 2, Text: "Options", ID: "options-1"},
	}
	if fmt.Sprint(e.Headings) != fmt.Sprint(want) {
		t.Errorf("Headings = %v, want %v", e.Headings, want)
	}
	if got := e.TOC(2, 2); len(got) != 2 || got[1].ID != "options-1" {
		t.Errorf("TOC(2, 2) = %v", got)
	}
	if !strings.Contains(body(t, e), `<h2 id="fletch-db-cli--more"><code>fletch db</code> CLI &amp; <em>more</em></h2>`) {
		t.Errorf("heading markup:\n%s", body(t, e))
	}
	if want := "Top\nfletch db CLI & more\nOptions\nOptions\nSome words here.\nfunc main() {}"; e.Text() != want {
		t.Errorf("Text() = %q, want %q", e.Text(), want)
	}
	if e.Words != 14 {
		t.Errorf("Words = %d, want 14", e.Words)
	}
}

func TestRelativeMarkdownLinks(t *testing.T) {
	files := map[string]string{
		"web/routing.md": "---\ntitle: R\n---\nSee [Nock](../data/nock.md#schema) and [self](routing.md).\n",
		"data/nock.md":   "---\ntitle: N\n---\n# Nock\n",
	}
	resolve := func(from, rel string) (string, error) {
		id, frag, _ := content.LinkTarget(from, rel)
		if frag != "" {
			frag = "#" + frag
		}
		return "/docs/" + id + frag, nil
	}
	c := load[page](t, files, content.WithLinkResolver(resolve))
	if got, want := body(t, get(t, c, "web/routing")), `<a href="/docs/data/nock#schema">Nock</a> and <a href="/docs/web/routing">self</a>`; !strings.Contains(got, want) {
		t.Errorf("body:\n%s\nwant it to contain %s", got, want)
	}

	files["web/broken.md"] = "---\ntitle: B\n---\nIntro.\n\nGo to [the queue](../jobs/quiver.md).\n"
	ds := loadErr[page](t, files, content.WithLinkResolver(resolve))
	if got, want := diagLines(ds), "web/broken.md:6:7: STATIC_LINK link to jobs/quiver.md: no entry \"jobs/quiver\" in collection \"test\"\n"; got != want {
		t.Errorf("diagnostics:\n%s\nwant:\n%s", got, want)
	}
}

func TestLinkTarget(t *testing.T) {
	for _, tc := range []struct{ from, rel, id, frag string }{
		{"web/routing", "../data/nock.md#schema", "data/nock", "schema"},
		{"index", "guide.md", "guide", ""},
		{"a/b/c", "../../x.markdown?q=1", "x", ""},
	} {
		id, frag, ok := content.LinkTarget(tc.from, tc.rel)
		if !ok || id != tc.id || frag != tc.frag {
			t.Errorf("LinkTarget(%q, %q) = %q, %q, %t", tc.from, tc.rel, id, frag, ok)
		}
	}
	for _, rel := range []string{"/docs/x.md", "#top", "https://x.dev/a.md", "image.png", ""} {
		if _, _, ok := content.LinkTarget("a", rel); ok {
			t.Errorf("LinkTarget(%q) is ok, want not a Markdown link", rel)
		}
	}
}

func TestClassesUseRichtextElementNames(t *testing.T) {
	c := load[page](t, map[string]string{"a.md": "---\ntitle: A\n---\n## H\n\nP *e* **s** `c` [a](https://x.dev)\n\n- [ ] t\n\n| h |\n| - |\n| d |\n\n```go\nx\n```\n"},
		content.WithClasses(map[content.Element]string{
			content.H2: "text-2xl", content.P: "my-4", content.Em: "italic", content.Strong: "font-bold",
			content.Code: "kbd", content.A: "link", content.UL: "list", content.TaskList: "tasks",
			content.LI: "item", content.TaskItem: "task", content.TaskCheckbox: "box",
			content.Table: "tbl", content.THead: "th-group", content.TBody: "tb", content.TR: "row",
			content.TH: "hcell", content.TD: "cell", content.Pre: "pre", content.PreCode: "  block  code ",
		}))
	got := body(t, get(t, c, "a"))
	for _, want := range []string{
		`<h2 id="h" class="text-2xl">`, `<p class="my-4">`, `<em class="italic">`, `<strong class="font-bold">`,
		`<code class="kbd">c</code>`, `<a href="https://x.dev" class="link">`, `<ul class="list tasks">`,
		`<li class="item task"><input disabled="" type="checkbox" class="box">`,
		`<table class="tbl">`, `<thead class="th-group">`, `<tbody class="tb">`, `<tr class="row">`,
		`<th class="hcell">`, `<td class="cell">`,
		`<pre class="pre" data-language="go"><code class="language-go block code">`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("body lacks %s:\n%s", want, got)
		}
	}
}

func TestUntrustedDropsRawHTML(t *testing.T) {
	files := map[string]string{"a.md": "---\ntitle: A\n---\n<div onclick=\"x()\">raw</div>\n\nText <b>bold</b> [x](javascript:alert(1))\n"}
	if got := body(t, get(t, load[page](t, files), "a")); !strings.Contains(got, `<div onclick="x()">raw</div>`) {
		t.Errorf("trusted body lost raw HTML:\n%s", got)
	}
	got := body(t, get(t, load[page](t, files, content.Untrusted()), "a"))
	if strings.Contains(got, "onclick") || strings.Contains(got, "<b>") || strings.Contains(got, "javascript:") {
		t.Errorf("untrusted body kept raw HTML or a javascript: URL:\n%s", got)
	}
}

type fakeHighlighter struct{ calls atomic.Int32 }

func (h *fakeHighlighter) Highlight(lang, code string) (string, bool) {
	if lang != "go" {
		return "", false
	}
	h.calls.Add(1)
	return `<span class="hl-k">` + html.EscapeString(code) + `</span>`, true
}

func (h *fakeHighlighter) Key() string { return "fake/1" }

func TestHighlighterAndCache(t *testing.T) {
	files := map[string]string{"a.md": "---\ntitle: A\n---\n```go\nfunc x()\n```\n\n```zz\n<raw>\n```\n"}
	h := &fakeHighlighter{}
	cache := t.TempDir()
	got := body(t, get(t, load[page](t, files, content.WithHighlighter(h), content.WithCacheDir(cache)), "a"))
	for _, want := range []string{
		`<pre data-language="go"><code class="language-go"><span class="hl-k">func x()` + "\n</span></code></pre>",
		`<code class="language-zz">&lt;raw&gt;`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("body lacks %s:\n%s", want, got)
		}
	}
	if n := h.calls.Load(); n != 1 {
		t.Fatalf("first load highlighted %d blocks, want 1", n)
	}
	cached, _ := filepath.Glob(filepath.Join(cache, "*.json"))
	if len(cached) != 1 {
		t.Fatalf("cache dir holds %v, want one file", cached)
	}

	again := body(t, get(t, load[page](t, files, content.WithHighlighter(h), content.WithCacheDir(cache)), "a"))
	if n := h.calls.Load(); n != 1 || again != got {
		t.Errorf("second load: %d highlight calls (want 1 from the first load), same output %t", n, again == got)
	}
	files["a.md"] += "\n```go\nfunc y()\n```\n"
	load[page](t, files, content.WithHighlighter(h), content.WithCacheDir(cache))
	if n := h.calls.Load(); n != 3 {
		t.Errorf("edited file: %d highlight calls in total, want 3 (a changed file misses the cache)", n)
	}
	if err := os.RemoveAll(cache); err != nil {
		t.Fatal(err)
	}
}
