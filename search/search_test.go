package search

import (
	"encoding/json"
	"maps"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"
)

func firstRuneHex(s string) string {
	r, _ := utf8.DecodeRuneInString(s)
	return strconv.FormatInt(int64(r), 16)
}

func itoa(i int) string { return strconv.Itoa(i) }

func page(p, body string) Page {
	return Page{Path: p, HTML: []byte("<!doctype html><html><head><title>" + p + " | Site</title></head><body>" + body + "</body></html>")}
}

func urls(rs []Result) []string {
	var out []string
	for _, r := range rs {
		out = append(out, r.URL)
	}
	return out
}

func TestPagefindAttributes(t *testing.T) {
	ix := Build([]Page{
		{Path: "/guide", HTML: []byte(`<!doctype html><html><head><title>Guide | Site</title>
<meta property="og:image" content="/og/guide.png" data-pagefind-default-meta="image[content]">
</head><body>
<nav>navword</nav>
<main data-pagefind-body>
  <nav>navword</nav>
  <h1>Install Guide</h1>
  <p>Run the <code>fletch</code> installer.</p>
  <aside data-pagefind-ignore><p>ignoredword</p><span data-pagefind-meta="section">Setup</span></aside>
  <div data-pagefind-ignore="all"><h1>Hidden</h1><span data-pagefind-meta="lost">x</span></div>
  <img src="/hero.png" alt="Hero" title="Picture caption" data-pagefind-index-attrs="title">
  <form><label>formword</label></form>
  <script>scriptword()</script>
  <footer>footerword</footer>
</main>
<p>outsideword</p>
<a href="/" title="Home" data-pagefind-meta="link[title], date:2026-01-02, kept, too"></a>
</body></html>`)},
		page("/other", "<p>no body attribute here installer</p>"),
	})
	if ix.Len() != 1 {
		t.Fatalf("indexed %d pages, want 1: a page without data-pagefind-body is skipped once any page has it", ix.Len())
	}
	d := ix.docs[0]
	if d.title != "Install Guide" {
		t.Errorf("title = %q, want the first h1", d.title)
	}
	wantMeta := map[string]string{
		"image": "/hero.png", "image_alt": "Hero", "section": "Setup", "link": "Home", "date": "2026-01-02, kept, too",
	}
	if !maps.Equal(d.meta, wantMeta) {
		t.Errorf("meta = %v, want %v", d.meta, wantMeta)
	}
	if want := "Install Guide Run the fletch installer. Picture caption"; d.text != want {
		t.Errorf("text = %q, want %q", d.text, want)
	}
	for _, w := range []string{"navword", "ignoredword", "hidden", "formword", "scriptword", "footerword", "outsideword"} {
		if _, ok := ix.terms[w]; ok {
			t.Errorf("%q was indexed", w)
		}
	}
	if _, ok := ix.terms["setup"]; !ok {
		t.Error("meta values are searchable, but \"setup\" is not indexed")
	}
}

func TestAutomaticImageAndTitleFallback(t *testing.T) {
	ix := Build([]Page{
		page("/a", `<h1>Alpha</h1><img src="/a.png" alt="A pic">`),
		page("/b", `<p>No heading</p>`),
	})
	a, b := ix.docs[0], ix.docs[1]
	if a.meta["image"] != "/a.png" || a.meta["image_alt"] != "A pic" {
		t.Errorf("automatic image meta = %v", a.meta)
	}
	if b.title != "/b | Site" {
		t.Errorf("title without an h1 = %q, want the <title>", b.title)
	}
}

func TestBM25Ranking(t *testing.T) {
	ix := Build([]Page{
		page("/once", "<p>quiver runs jobs. "+strings.Repeat("filler words here. ", 20)+"</p>"),
		page("/many", "<p>quiver quiver quiver runs jobs. "+strings.Repeat("filler words here. ", 20)+"</p>"),
		page("/none", "<p>nothing relevant</p>"),
	})
	if got := urls(ix.Search("quiver", 0)); !slices.Equal(got, []string{"/many", "/once"}) {
		t.Errorf("Search(quiver) = %v, want the page with more occurrences first", got)
	}
}

func TestBM25LengthNormalization(t *testing.T) {
	ix := Build([]Page{
		page("/long", "<p>nock "+strings.Repeat("padding text goes on. ", 60)+"</p>"),
		page("/short", "<p>nock is short</p>"),
	})
	if got := urls(ix.Search("nock", 0)); !slices.Equal(got, []string{"/short", "/long"}) {
		t.Errorf("Search(nock) = %v, want the shorter page first at equal frequency", got)
	}
}

func TestTitleAndHeadingBoost(t *testing.T) {
	body := strings.Repeat("some body text. ", 10)
	ix := Build([]Page{
		page("/a-body", "<h1>Other</h1><p>router "+body+"</p>"),
		page("/b-heading", "<h1>Other</h1><h2>router</h2><p>"+body+"</p>"),
		page("/c-title", "<h1>Router</h1><p>"+body+body+"</p>"),
	})
	got := urls(ix.Search("router", 0))
	if want := []string{"/c-title", "/b-heading", "/a-body"}; !slices.Equal(got, want) {
		t.Errorf("Search(router) = %v, want %v (title > heading > body)", got, want)
	}
}

func TestPrefixMatching(t *testing.T) {
	ix := Build([]Page{
		page("/exact", "<p>route table</p>"),
		page("/prefix", "<p>routing table</p>"),
		page("/neither", "<p>table only</p>"),
	})
	if got := urls(ix.Search("rout", 0)); !slices.Equal(got, []string{"/exact", "/prefix"}) {
		t.Errorf("Search(rout) = %v, want both prefix matches", got)
	}
	if got := urls(ix.Search("route", 0)); !slices.Equal(got, []string{"/exact"}) {
		t.Errorf("Search(route) = %v", got)
	}
	ix = Build([]Page{page("/a", "<p>routes</p>"), page("/b", "<p>route</p>")})
	if got := urls(ix.Search("route", 0)); !slices.Equal(got, []string{"/b", "/a"}) {
		t.Errorf("Search(route) = %v, want the exact match above the prefix match", got)
	}
	if got := ix.Search("r", 0); len(got) != 0 {
		t.Errorf("a one-letter query matched by prefix: %v", urls(got))
	}
}

// canonicalCorpus mirrors fletch.page's docs: "quiver" and "nock" appear on
// most pages (low IDF), the canonical pages use them heavily and in the title,
// and other pages carry rare compounds such as quiverpg and nockrepo.
func canonicalCorpus() []Page {
	filler := strings.Repeat("The framework wires modules, handlers and views together. ", 40)
	pages := []Page{
		page("/docs/data/quiver", "<main data-pagefind-body><h1>Quiver: Jobs &amp; Schedules</h1><p>"+
			strings.Repeat("Quiver runs background jobs. ", 150)+filler+filler+"quivertest quiverobserver</p></main>"),
		page("/docs/data/nock", "<main data-pagefind-body><h1>Nock Database Toolkit</h1><p>"+
			strings.Repeat("Nock builds typed queries. ", 125)+filler+filler+"</p></main>"),
		page("/docs/ecosystem/sight", "<main data-pagefind-body><h1>Sight</h1><p>"+
			strings.Repeat("quiversight ", 14)+strings.Repeat("nockrepo ", 4)+"nockstate nockstate quiver quiver nock nock "+filler+"</p></main>"),
		page("/docs/tooling/multi-node", "<main data-pagefind-body><h1>Multi-node</h1><p>"+
			"quiverpg quiverpg quiversqs quiversqs nockpg nockpg nockpg nockpg quiver nock "+filler+"</p></main>"),
		page("/docs/tooling/observability", "<main data-pagefind-body><h1>Observability</h1><p>"+
			"quiverobserver quiverobserver nockpg quiver nock "+filler+"</p></main>"),
	}
	for i := range 18 {
		pages = append(pages, page("/docs/misc/p"+itoa(i), "<main data-pagefind-body><h1>Topic "+itoa(i)+"</h1><p>"+
			"See quiver and nock. "+filler+"</p></main>"))
	}
	return pages
}

func TestCanonicalPageBeatsRarePrefixVariants(t *testing.T) {
	ix := Build(canonicalCorpus())
	for q, want := range map[string]string{"quiver": "/docs/data/quiver", "nock": "/docs/data/nock", "quiv": "/docs/data/quiver"} {
		rs := ix.Search(q, 3)
		if len(rs) == 0 || rs[0].URL != want {
			t.Errorf("Search(%q) top = %v, want %s first", q, urls(rs), want)
		}
	}
}

func TestEveryWordMustMatch(t *testing.T) {
	ix := Build([]Page{page("/a", "<p>crest templates</p>"), page("/b", "<p>crest only</p>")})
	if got := urls(ix.Search("Crest TEMPLATES", 0)); !slices.Equal(got, []string{"/a"}) {
		t.Errorf("Search = %v, want only the page with both words", got)
	}
	if got := ix.Search("  ", 0); got != nil {
		t.Errorf("empty query = %v", got)
	}
}

func TestExcerptMarksAndEscapes(t *testing.T) {
	words := strings.Repeat("lead ", 40)
	ix := Build([]Page{page("/a", "<p>"+words+"use the &lt;f:img&gt; Component for images "+words+"</p>")})
	rs := ix.Search("component imag", 1)
	if len(rs) != 1 {
		t.Fatalf("got %d results", len(rs))
	}
	ex := rs[0].Excerpt
	for _, want := range []string{"&lt;f:img&gt;", "<mark>Component</mark>", "<mark>images</mark>"} {
		if !strings.Contains(ex, want) {
			t.Errorf("excerpt %q lacks %q", ex, want)
		}
	}
	if !strings.HasPrefix(ex, "… ") || !strings.HasSuffix(ex, " …") {
		t.Errorf("excerpt %q is cut on both sides but not marked with …", ex)
	}
	if n := len(regexp.MustCompile(`[\p{L}\p{N}]+`).FindAllString(strings.NewReplacer("<mark>", "", "</mark>", "", "&lt;", " ", "&gt;", " ").Replace(ex), -1)); n != excerptWords {
		t.Errorf("excerpt has %d words, want %d", n, excerptWords)
	}
	if strings.Contains(strings.ReplaceAll(strings.ReplaceAll(ex, "<mark>", ""), "</mark>", ""), "<") {
		t.Errorf("excerpt %q has unescaped markup", ex)
	}
}

func TestIncludeExclude(t *testing.T) {
	pages := []Page{page("/", "<p>alpha</p>"), page("/docs/a", "<p>alpha</p>"), page("/docs/b", "<p>alpha</p>"), page("/blog/x", "<p>alpha</p>")}
	ix := Build(pages, Include("/", "/docs/*"), Exclude("/docs/b"))
	if got := urls(ix.Search("alpha", 0)); !slices.Equal(got, []string{"/", "/docs/a"}) {
		t.Errorf("indexed %v", got)
	}
}

func TestPageURLOverridesPath(t *testing.T) {
	ix := Build([]Page{{Path: "/docs/a", URL: "/repo/docs/a", HTML: page("", "<p>alpha</p>").HTML}}, Include("/docs/*"))
	if got := urls(ix.Search("alpha", 0)); !slices.Equal(got, []string{"/repo/docs/a"}) {
		t.Errorf("Search = %v", got)
	}
}

func TestSingleIndexByDefault(t *testing.T) {
	files, err := Build([]Page{page("/a", "<p>alpha</p>")}).Files()
	if err != nil {
		t.Fatal(err)
	}
	var paths []string
	for _, f := range files {
		paths = append(paths, f.Path)
	}
	if !slices.Equal(paths, []string{"_search/client.js", "_search/index.json"}) {
		t.Errorf("files = %v", paths)
	}
	var ix jsonIndex
	if err := json.Unmarshal(files[1].Data, &ix); err != nil {
		t.Fatal(err)
	}
	if ix.V != formatVersion || len(ix.D) != 1 || ix.D[0].X == nil || ix.T["alpha"] == nil || ix.S != nil {
		t.Errorf("index.json = %s", files[1].Data)
	}
}

func TestShardsAboveThreshold(t *testing.T) {
	var pages []Page
	for _, w := range []string{"alpha", "bravo", "charlie", "delta", "echo", "ünïcode"} {
		pages = append(pages, page("/"+w, "<p>"+strings.Repeat(w+" common text ", 30)+"</p>"))
	}
	single, err := Build(pages).Files()
	if err != nil {
		t.Fatal(err)
	}
	limit := len(single[1].Data) / 3
	files, err := Build(pages, ShardSize(limit)).Files()
	if err != nil {
		t.Fatal(err)
	}
	byPath := map[string][]byte{}
	for _, f := range files {
		byPath[f.Path] = f.Data
	}
	var ix jsonIndex
	if err := json.Unmarshal(byPath["_search/index.json"], &ix); err != nil {
		t.Fatal(err)
	}
	if ix.T != nil || len(ix.S) == 0 || ix.Texts < 2 {
		t.Fatalf("sharded index.json = %s", byPath["_search/index.json"])
	}
	if !slices.Contains(ix.S, "fc") {
		t.Errorf("shard keys %v lack fc, the code point of ü", ix.S)
	}
	terms := map[string][]int{}
	for _, k := range ix.S {
		var shard map[string][]int
		if err := json.Unmarshal(byPath["_search/t-"+k+".json"], &shard); err != nil {
			t.Fatalf("t-%s.json: %v", k, err)
		}
		for term, ps := range shard {
			if firstRuneHex(term) != k {
				t.Errorf("term %q is in shard %s", term, k)
			}
			terms[term] = ps
		}
	}
	var whole jsonIndex
	if err := json.Unmarshal(single[1].Data, &whole); err != nil {
		t.Fatal(err)
	}
	if !maps.EqualFunc(terms, whole.T, slices.Equal) {
		t.Error("the shards do not hold the same terms as the single index")
	}
	for i, d := range ix.D {
		if d.X != nil {
			t.Errorf("doc %d keeps its text in index.json", i)
		}
		var chunk map[string]string
		if err := json.Unmarshal(byPath["_search/x-"+itoa(d.C)+".json"], &chunk); err != nil {
			t.Fatalf("x-%d.json: %v", d.C, err)
		}
		if chunk[itoa(i)] != *whole.D[i].X {
			t.Errorf("doc %d text missing from chunk %d", i, d.C)
		}
	}
	if len(byPath["_search/index.json"]) > limit {
		t.Errorf("sharded index.json is %d bytes, over the %d limit", len(byPath["_search/index.json"]), limit)
	}
}

func TestClientIsSmallAndCSPSafe(t *testing.T) {
	js := string(Client())
	if len(js) > 7*1024 {
		t.Errorf("client.js is %d bytes", len(js))
	}
	for _, bad := range []string{"eval(", "new Function", "innerHTML", "outerHTML", "insertAdjacentHTML", "document.write", ".style", "setAttribute(\"on", "setTimeout(\"", "javascript:"} {
		if strings.Contains(js, bad) {
			t.Errorf("client.js uses %s", bad)
		}
	}
}
