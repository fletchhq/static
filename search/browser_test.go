package search

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"
	"time"

	"golang.org/x/net/html"
)

// chrome finds a Chrome binary for the browser test: $FLETCH_CHROME, then
// the usual install paths.
func chrome() string {
	cands := []string{os.Getenv("FLETCH_CHROME"),
		"/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
		"/Applications/Chromium.app/Contents/MacOS/Chromium"}
	for _, name := range []string{"google-chrome", "google-chrome-stable", "chromium", "chromium-browser", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			cands = append(cands, p)
		}
	}
	for _, c := range cands {
		if c == "" {
			continue
		}
		if _, err := os.Stat(c); err == nil {
			return c
		}
	}
	return ""
}

const runJS = `(function () {
  var out = { violations: [] };
  document.addEventListener("securitypolicyviolation", function (e) { out.violations.push(e.violatedDirective + " " + e.blockedURI); });
  function done() {
    var pre = document.createElement("pre");
    pre.id = "out";
    pre.textContent = JSON.stringify(out);
    document.body.appendChild(pre);
  }
  var queries = JSON.parse(document.body.getAttribute("data-queries"));
  var root = document.querySelector("[data-fletch-search]");
  root.addEventListener("fletch-search", function () {
    var ui = root.querySelectorAll(".fletch-search-result");
    out.ui = { items: ui.length, marks: root.querySelectorAll(".fletch-search-excerpt mark").length,
      first: ui.length ? ui[0].querySelector("a").getAttribute("href") : "" };
    Promise.all(queries.map(function (q) { return window.fletchSearch.search(q, 5); })).then(function (rs) {
      out.results = rs.map(function (list) { return list.map(function (r) { return { url: r.url, title: r.title, excerpt: r.excerpt }; }); });
      done();
    }, function (err) { out.error = String(err); done(); });
  });
  var input = root.querySelector("input");
  input.value = queries[0];
  input.dispatchEvent(new Event("input"));
})();
`

type browserOut struct {
	Violations []string `json:"violations"`
	Error      string   `json:"error"`
	UI         struct {
		Items int    `json:"items"`
		Marks int    `json:"marks"`
		First string `json:"first"`
	} `json:"ui"`
	Results [][]struct {
		URL, Title, Excerpt string
	} `json:"results"`
}

// TestClientMatchesGoRanking runs client.js in headless Chrome under a
// strict CSP and checks it returns the same pages, titles and excerpts as
// Index.Search, for a single-file and a sharded index.
func TestClientMatchesGoRanking(t *testing.T) {
	bin := chrome()
	if bin == "" {
		t.Skip("no Chrome found; set FLETCH_CHROME to run the browser test")
	}
	pages := []Page{
		page("/docs/router", "<main data-pagefind-body><h1>Router</h1><p>Typed routes, route groups and the router's middleware. Routing &amp; <b>handlers</b>.</p></main>"),
		page("/docs/crest", "<main data-pagefind-body><h1>Crest templates</h1><p>Crest compiles templates to Go. Use &lt;f:img&gt; for images; routes render Crest.</p></main>"),
		page("/docs/quiver", "<main data-pagefind-body><h1>Quiver</h1><h2>Routing jobs</h2><p>"+strings.Repeat("Background jobs with retries. ", 30)+"Über-fast queues.</p></main>"),
		page("/", "<main data-pagefind-body><h1>Fletch</h1><p>An all-Go framework: router, Crest, Quiver.</p></main>"),
	}
	queries := []string{"rout", "crest templates", "über", "jobs retr", "nothing-matches-this"}
	for prefix, out := range clientParity(t, bin, pages, queries) {
		if out.UI.Items == 0 || out.UI.Marks == 0 || out.UI.First != "/docs/router" {
			t.Errorf("%s: search UI rendered %+v, want results with <mark> and /docs/router first", prefix, out.UI)
		}
		if slices.ContainsFunc(out.Results[0], func(r struct{ URL, Title, Excerpt string }) bool { return r.URL == "" }) {
			t.Errorf("%s: a result has no URL", prefix)
		}
	}
}

// TestClientRanksCanonicalPageFirst checks the browser client also keeps a
// page's own name above rare prefix compounds found on other pages.
func TestClientRanksCanonicalPageFirst(t *testing.T) {
	bin := chrome()
	if bin == "" {
		t.Skip("no Chrome found; set FLETCH_CHROME to run the browser test")
	}
	queries := []string{"quiver", "nock", "quiv"}
	want := []string{"/docs/data/quiver", "/docs/data/nock", "/docs/data/quiver"}
	for prefix, out := range clientParity(t, bin, canonicalCorpus(), queries) {
		for i, q := range queries {
			if len(out.Results[i]) == 0 || out.Results[i][0].URL != want[i] {
				t.Errorf("%s %q: browser top result %v, want %s", prefix, q, out.Results[i], want[i])
			}
		}
	}
}

// clientParity serves pages as a single-file and a sharded index, runs
// queries through client.js in Chrome, and checks each result list matches
// Index.Search. It returns the browser output per index layout.
func clientParity(t *testing.T, bin string, pages []Page, queries []string) map[string]browserOut {
	t.Helper()
	single := Build(pages)
	sharded := Build(pages, ShardSize(200))
	mux := http.NewServeMux()
	for prefix, ix := range map[string]*Index{"/single/": single, "/sharded/": sharded} {
		files, err := ix.Files()
		if err != nil {
			t.Fatal(err)
		}
		if prefix == "/sharded/" && len(files) < 4 {
			t.Fatalf("ShardSize(200) gave %d files, want a sharded index", len(files))
		}
		for _, f := range files {
			mux.HandleFunc("GET "+prefix+f.Path, func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", f.ContentType)
				_, _ = w.Write(f.Data)
			})
		}
		q, _ := json.Marshal(queries)
		mux.HandleFunc("GET "+prefix+"{$}", func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Content-Type", "text/html; charset=utf-8")
			w.Header().Set("Content-Security-Policy", "default-src 'none'; script-src 'self'; connect-src 'self'")
			_, _ = w.Write([]byte(`<!doctype html><html><head><meta charset="utf-8">` +
				`<script src="_search/client.js" defer></script><script src="/run.js" defer></script></head>` +
				`<body data-queries="` + html.EscapeString(string(q)) + `"><div data-fletch-search data-limit="5">` +
				`<input type="search"><ol data-fletch-search-results hidden></ol></div></body></html>`))
		})
	}
	mux.HandleFunc("GET /run.js", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/javascript")
		_, _ = w.Write([]byte(runJS))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	outs := map[string]browserOut{}
	for _, prefix := range []string{"/single/", "/sharded/"} {
		out := runChrome(t, bin, srv.URL+prefix)
		if len(out.Violations) > 0 || out.Error != "" {
			t.Fatalf("%s: CSP violations %v, error %q", prefix, out.Violations, out.Error)
		}
		if len(out.Results) != len(queries) {
			t.Fatalf("%s: got %d result lists", prefix, len(out.Results))
		}
		for i, q := range queries {
			want := single.Search(q, 5)
			got := out.Results[i]
			if len(got) != len(want) {
				t.Errorf("%s %q: browser %d results, Go %d", prefix, q, len(got), len(want))
				continue
			}
			for j := range want {
				if got[j].URL != want[j].URL || got[j].Title != want[j].Title || got[j].Excerpt != want[j].Excerpt {
					t.Errorf("%s %q #%d:\nbrowser %+v\nGo      %s %q %q", prefix, q, j, got[j], want[j].URL, want[j].Title, want[j].Excerpt)
				}
			}
		}
		outs[prefix] = out
	}
	return outs
}

func runChrome(t *testing.T, bin, url string) browserOut {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, "--headless=new", "--disable-gpu", "--no-first-run", "--no-default-browser-check",
		"--user-data-dir="+t.TempDir(), "--virtual-time-budget=10000", "--dump-dom", url)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	dom, err := cmd.Output()
	if err != nil {
		t.Fatalf("chrome: %v\n%s", err, stderr.String())
	}
	doc, err := html.Parse(bytes.NewReader(dom))
	if err != nil {
		t.Fatal(err)
	}
	var find func(*html.Node) string
	find = func(n *html.Node) string {
		if n.Type == html.ElementNode && n.Data == "pre" {
			if id, _ := attr(n, "id"); id == "out" {
				return textOf(n)
			}
		}
		for c := n.FirstChild; c != nil; c = c.NextSibling {
			if s := find(c); s != "" {
				return s
			}
		}
		return ""
	}
	raw := find(doc)
	if raw == "" {
		t.Fatalf("the page never finished searching; DOM:\n%s", dom)
	}
	var out browserOut
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		t.Fatalf("%v: %s", err, raw)
	}
	return out
}
