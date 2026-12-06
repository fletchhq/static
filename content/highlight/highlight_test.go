package highlight_test

import (
	"bytes"
	"context"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/alecthomas/chroma/v2"
	"github.com/alecthomas/chroma/v2/lexers"
	"github.com/fletchhq/static/content"
	"github.com/fletchhq/static/content/highlight"
)

const corpus = "../testdata/fletchpage/docs"

var fence = regexp.MustCompile("(?ms)^```([a-z]+)[^\n]*\n(.*?)^```")

type block struct{ lang, code string }

// corpusBlocks returns every fenced block with a language in the fletch.page
// docs.
func corpusBlocks(t testing.TB) []block {
	t.Helper()
	var out []block
	err := filepath.WalkDir(corpus, func(p string, d os.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(p, ".md") {
			return err
		}
		b, err := os.ReadFile(p)
		if err != nil {
			return err
		}
		for _, m := range fence.FindAllStringSubmatch(string(b), -1) {
			out = append(out, block{m[1], m[2]})
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func TestCrestLexerOnEveryDocsBlock(t *testing.T) {
	l := lexers.Get("crest")
	if l == nil || l.Config().Name != "Crest" || lexers.Match("board.crest") == nil {
		t.Fatal("the Crest lexer is not registered for the crest alias and *.crest")
	}
	n := 0
	for _, b := range corpusBlocks(t) {
		if b.lang != "crest" {
			continue
		}
		n++
		it, err := l.Tokenise(nil, b.code)
		if err != nil {
			t.Fatal(err)
		}
		var text strings.Builder
		for tok := it(); tok != chroma.EOF; tok = it() {
			if tok.Type == chroma.Error {
				t.Errorf("error token %q in:\n%s", tok.Value, b.code)
			}
			text.WriteString(tok.Value)
		}
		if text.String() != b.code {
			t.Errorf("tokens do not rebuild the source:\n%s", b.code)
		}
	}
	if n < 20 {
		t.Errorf("found %d crest blocks in the docs, want at least 20", n)
	}
}

func TestCrestRoles(t *testing.T) {
	src := `{type Board}
<layouts.App title={b.Heading}>
<slot:head><meta name="d" /></slot:head>
{if len(b.Tasks) == 0}<p class:done={t.Done} :class="x">Hi &amp; {t.Title}</p>{else if ok}x{else}y{/if}
{for _, t := range b.Tasks key t.ID}<f:img src="a.png" {...attrs} alt?={alt} />{/for}
<!-- note -->
<script>let a = 1;</script>
</layouts.App>`
	got, ok := highlight.New().Highlight("crest", src)
	if !ok {
		t.Fatal("crest not highlighted")
	}
	for _, want := range []string{
		`<span class="hl-keyword">type </span>Board`,
		`<span class="hl-type">layouts.App </span>`,
		`<span class="hl-attr">title</span><span class="hl-punct">={</span>b<span class="hl-punct">.</span>Heading`,
		`<span class="hl-keyword">slot:head</span>`,
		`<span class="hl-string">&quot;d&quot; </span>`,
		`<span class="hl-keyword">if </span><span class="hl-func">len</span>`,
		`<span class="hl-keyword">class:</span><span class="hl-attr">done</span>`,
		`<span class="hl-attr">:class</span>`,
		`<span class="hl-attr">&amp;amp; </span>`,
		`<span class="hl-keyword">else if </span>ok`,
		`<span class="hl-keyword">/if</span>`,
		`<span class="hl-keyword">key </span>t`,
		`<span class="hl-func">f:img </span>`,
		`<span class="hl-punct">{...</span>attrs`,
		`<span class="hl-attr">alt?</span>`,
		`<span class="hl-comment">&lt;!-- note --&gt;`,
		`<span class="hl-keyword">let </span>a`,
		`<span class="hl-keyword">/for</span>`,
	} {
		if !strings.Contains(got, want) {
			t.Errorf("output lacks %s\n%s", want, got)
		}
	}
}

func TestHighlight(t *testing.T) {
	h := highlight.New()
	if _, ok := h.Highlight("no-such-language", "x"); ok {
		t.Error("an unknown language was highlighted")
	}
	got, ok := h.Highlight("go", "// c\nfunc main() { var s string = \"<b>\" }\n")
	want := `<span class="hl-comment">// c
</span><span class="hl-keyword">func </span><span class="hl-func">main</span><span class="hl-punct">() { </span><span class="hl-keyword">var </span>s <span class="hl-type">string </span><span class="hl-punct">= </span><span class="hl-string">&quot;&lt;b&gt;&quot; </span><span class="hl-punct">}
</span>`
	if !ok || got != want {
		t.Errorf("Highlight(go):\n%s\nwant:\n%s", got, want)
	}
	if k := h.Key(); !strings.HasPrefix(k, "fletch-highlight/2 chroma/v2.") {
		t.Errorf("Key() = %q, want the Chroma version in it", k)
	}
}

// TestShellRoles follows fletch.page's Shiki output: a command is hl-func,
// its arguments and flags hl-attr.
func TestShellRoles(t *testing.T) {
	cases := map[string]string{
		"fletch new shop\n": `<span class="hl-func">fletch </span><span class="hl-attr">new shop
</span>`,
		"go mod tidy":                       `<span class="hl-func">go </span><span class="hl-attr">mod tidy</span>`,
		"fletch dev":                        `<span class="hl-func">fletch </span><span class="hl-attr">dev</span>`,
		"cd shop":                           `<span class="hl-func">cd </span><span class="hl-attr">shop</span>`,
		"fletch export --target cloudflare": `<span class="hl-func">fletch </span><span class="hl-attr">export --target cloudflare</span>`,
		"# set up\ngo test ./...": `<span class="hl-comment"># set up
</span><span class="hl-func">go </span><span class="hl-attr">test ./...</span>`,
		`echo "hi there" | grep -c hi`: `<span class="hl-func">echo </span><span class="hl-string">&quot;hi there&quot; </span>` +
			`<span class="hl-punct">| </span><span class="hl-func">grep </span><span class="hl-attr">-c hi</span>`,
		"cd shop && fletch dev; go version": `<span class="hl-func">cd </span><span class="hl-attr">shop </span><span class="hl-keyword">&amp;&amp; </span>` +
			`<span class="hl-func">fletch </span><span class="hl-attr">dev</span><span class="hl-punct">; </span><span class="hl-func">go </span><span class="hl-attr">version</span>`,
		"sudo fletch dns setup # once": `<span class="hl-func">sudo fletch </span><span class="hl-attr">dns setup </span><span class="hl-comment"># once</span>`,
		`ROUNDS=1 SERVERS="a b" ./run.sh -v`: `ROUNDS<span class="hl-keyword">=</span><span class="hl-attr">1 </span>SERVERS<span class="hl-keyword">=</span>` +
			`<span class="hl-string">&quot;a b&quot; </span><span class="hl-func">./run.sh </span><span class="hl-attr">-v</span>`,
		`export KEY="$(openssl rand -hex 32)"`: `<span class="hl-func">export </span>KEY<span class="hl-keyword">=</span><span class="hl-string">&quot;</span>` +
			`<span class="hl-keyword">$(</span><span class="hl-func">openssl </span><span class="hl-attr">rand -hex 32</span><span class="hl-keyword">)</span><span class="hl-string">&quot;</span>`,
		"ls \\\n  -la": `<span class="hl-func">ls </span><span class="hl-string">\
  </span><span class="hl-attr">-la</span>`,
	}
	for _, lang := range []string{"sh", "bash", "shell", "zsh"} {
		for src, want := range cases {
			if got, ok := highlight.New().Highlight(lang, src); !ok || got != want {
				t.Errorf("Highlight(%s, %q):\n%s\nwant:\n%s", lang, src, got, want)
			}
		}
	}
}

// TestShellTokensRebuildSource checks the shell pass keeps every byte of
// every sh and bash block in the docs.
func TestShellTokensRebuildSource(t *testing.T) {
	tags := regexp.MustCompile(`<[^>]+>`)
	unescape := strings.NewReplacer("&amp;", "&", "&lt;", "<", "&gt;", ">", "&quot;", `"`)
	n := 0
	for _, b := range corpusBlocks(t) {
		if b.lang != "sh" && b.lang != "bash" {
			continue
		}
		n++
		out, ok := highlight.New().Highlight(b.lang, b.code)
		if got := unescape.Replace(tags.ReplaceAllString(out, "")); !ok || got != b.code {
			t.Errorf("highlighted text differs from the source:\n%q\nwant:\n%q", got, b.code)
		}
	}
	if n < 20 {
		t.Errorf("found %d shell blocks in the docs, want at least 20", n)
	}
}

// TestCSSUsesShikiPalette pins the stylesheet to the nine roles and the
// background of fletch-website/src/lib/shiki-themes.mjs.
func TestCSSUsesShikiPalette(t *testing.T) {
	css := highlight.CSS(highlight.Fletch)
	for _, want := range []string{
		"--hl-fg: light-dark(#2A2E35, #E9EAEE);",
		"--hl-bg: light-dark(#F3F1EB, #181C23);",
		"--hl-comment: light-dark(#5E646E, #8C929C);",
		"--hl-keyword: light-dark(#A8431E, #F2A186);",
		"--hl-tag: light-dark(#A8431E, #F0A07A);",
		"--hl-attr: light-dark(#8A5300, #F5B544);",
		"--hl-string: light-dark(#166534, #86EFAC);",
		"--hl-func: light-dark(#2F4BA8, #9DB0F5);",
		"--hl-type: light-dark(#1F6572, #67C7D4);",
		"--hl-punct: light-dark(#5A6069, #A1A7B3);",
		`:root[data-theme="light"] { color-scheme: light; }`,
		`:root[data-theme="dark"] { color-scheme: dark; }`,
		"pre[data-language] { color: var(--hl-fg); background: var(--hl-bg); }",
		".hl-comment { color: var(--hl-comment); font-style: italic; }",
		".hl-punct { color: var(--hl-punct); }",
	} {
		if !strings.Contains(css, want) {
			t.Errorf("CSS lacks %s\n%s", want, css)
		}
	}
	// Every class Highlight can emit has a rule.
	emitted := map[string]bool{}
	for _, b := range corpusBlocks(t) {
		out, _ := highlight.New().Highlight(b.lang, b.code)
		for _, m := range regexp.MustCompile(`class="(hl-[a-z]+)"`).FindAllStringSubmatch(out, -1) {
			emitted[m[1]] = true
		}
	}
	for c := range emitted {
		if !strings.Contains(css, "."+c+" {") {
			t.Errorf("Highlight emits %s but CSS has no rule for it", c)
		}
	}
}

// TestFletchPageWithHighlighter loads the whole fletch.page corpus with the
// highlighter, and the main languages of the docs come out highlighted.
func TestFletchPageWithHighlighter(t *testing.T) {
	type meta struct {
		Title       string   `yaml:"title" validate:"required"`
		Description string   `yaml:"description"`
		SEOTitle    string   `yaml:"seoTitle"`
		OGTitle     string   `yaml:"ogTitle"`
		OGSubtitle  string   `yaml:"ogSubtitle"`
		OGImageAlt  string   `yaml:"ogImageAlt"`
		Badge       string   `yaml:"badge"`
		Package     string   `yaml:"package"`
		Packages    []string `yaml:"packages"`
		Offline     string   `yaml:"offline"`
	}
	docs, err := content.New[meta]("docs", content.Dir(corpus), content.WithHighlighter(highlight.New()))
	if err != nil {
		t.Fatal(err)
	}
	var langs []string
	for _, e := range docs.All() {
		var b bytes.Buffer
		if err := e.Body().Render(context.Background(), &b); err != nil {
			t.Fatal(err)
		}
		for _, m := range regexp.MustCompile(`<pre data-language="([a-z]+)"><code class="language-[a-z]+"><span class="hl-`).FindAllStringSubmatch(b.String(), -1) {
			if !slices.Contains(langs, m[1]) {
				langs = append(langs, m[1])
			}
		}
	}
	for _, want := range []string{"go", "crest", "sh", "html", "yaml"} {
		if !slices.Contains(langs, want) {
			t.Errorf("no highlighted %s block; highlighted languages: %v", want, langs)
		}
	}
}

// BenchmarkHighlightCorpus highlights every fenced block of the fletch.page
// docs and reports the median and p95 time per block.
func BenchmarkHighlightCorpus(b *testing.B) {
	blocks := corpusBlocks(b)
	h := highlight.New()
	per := make([]time.Duration, 0, len(blocks)*b.N)
	b.ResetTimer()
	for b.Loop() {
		for _, bl := range blocks {
			start := time.Now()
			h.Highlight(bl.lang, bl.code)
			per = append(per, time.Since(start))
		}
	}
	b.StopTimer()
	slices.Sort(per)
	b.ReportMetric(float64(per[len(per)/2].Nanoseconds()), "median-ns/block")
	b.ReportMetric(float64(per[len(per)*95/100].Nanoseconds()), "p95-ns/block")
	b.ReportMetric(float64(len(blocks)), "blocks")
}
