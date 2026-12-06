package feed_test

import (
	"context"
	"encoding/json"
	"encoding/xml"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/fletchhq/fletch/router"
	"github.com/fletchhq/static"
	"github.com/fletchhq/static/feed"
	"github.com/fletchhq/static/statictest"
)

const nasty = `<b>"Tom" & 'Jerry'</b>`

func sample() feed.Feed {
	pub := time.Date(2026, 3, 1, 9, 30, 0, 0, time.UTC)
	upd := time.Date(2026, 3, 2, 10, 0, 0, 0, time.FixedZone("MST", -7*3600))
	return feed.Feed{
		Title: "Blog " + nasty, Description: "Notes", SiteURL: "https://example.com/blog",
		FeedURL: "https://example.com/blog/feed.xml", Language: "en", Copyright: "(c) Me",
		Author: feed.Author{Name: "Me", Email: "me@example.com", URL: "https://example.com"},
		Items: []feed.Item{{
			ID: "tag:example.com,2026:1", Title: "Hello " + nasty, URL: "https://example.com/blog/hello?a=1&b=2",
			Summary: "S " + nasty, ContentHTML: "<p>" + nasty + " ]]> end</p>",
			Author:    feed.Author{Name: "Me", Email: "me@example.com"},
			Published: pub, Updated: upd, Tags: []string{"go", "a&b"},
		}},
	}
}

func TestRSS(t *testing.T) {
	b, err := feed.RenderRSS(sample())
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	if !strings.HasPrefix(s, `<?xml version="1.0" encoding="UTF-8"?>`+"\n") {
		t.Fatalf("header: %q", s[:60])
	}
	var d struct {
		Channel struct {
			Title         string `xml:"title"`
			LastBuildDate string `xml:"lastBuildDate"`
			Item          []struct {
				Title   string   `xml:"title"`
				Link    string   `xml:"link"`
				PubDate string   `xml:"pubDate"`
				Desc    string   `xml:"description"`
				Content string   `xml:"encoded"`
				Cats    []string `xml:"category"`
			} `xml:"item"`
		} `xml:"channel"`
	}
	if err := xml.Unmarshal(b, &d); err != nil {
		t.Fatalf("parse: %v\n%s", err, s)
	}
	it := d.Channel.Item[0]
	if d.Channel.Title != "Blog "+nasty || it.Title != "Hello "+nasty || it.Desc != "S "+nasty {
		t.Errorf("escaping round trip failed: %+v", d)
	}
	if it.Link != "https://example.com/blog/hello?a=1&b=2" {
		t.Errorf("link %q", it.Link)
	}
	if it.Content != "<p>"+nasty+" ]]> end</p>" {
		t.Errorf("content %q", it.Content)
	}
	if it.PubDate != "Sun, 01 Mar 2026 09:30:00 +0000" {
		t.Errorf("pubDate %q", it.PubDate)
	}
	if d.Channel.LastBuildDate != "Mon, 02 Mar 2026 10:00:00 -0700" {
		t.Errorf("lastBuildDate %q", d.Channel.LastBuildDate)
	}
	if strings.Join(it.Cats, ",") != "go,a&b" {
		t.Errorf("cats %v", it.Cats)
	}
}

func TestAtom(t *testing.T) {
	b, err := feed.RenderAtom(sample())
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(b), `<?xml version="1.0" encoding="UTF-8"?>`) {
		t.Fatal("missing declaration")
	}
	var d struct {
		XMLName xml.Name `xml:"http://www.w3.org/2005/Atom feed"`
		Title   string   `xml:"title"`
		Updated string   `xml:"updated"`
		Links   []struct {
			Rel  string `xml:"rel,attr"`
			Href string `xml:"href,attr"`
		} `xml:"link"`
		Entry []struct {
			Title     string `xml:"title"`
			Updated   string `xml:"updated"`
			Published string `xml:"published"`
			Content   string `xml:"content"`
		} `xml:"entry"`
	}
	if err := xml.Unmarshal(b, &d); err != nil {
		t.Fatalf("parse: %v\n%s", err, b)
	}
	rels := map[string]string{}
	for _, l := range d.Links {
		rels[l.Rel] = l.Href
	}
	if rels["self"] != "https://example.com/blog/feed.xml" || rels["alternate"] != "https://example.com/blog" {
		t.Errorf("links %v", rels)
	}
	e := d.Entry[0]
	if d.Title != "Blog "+nasty || e.Title != "Hello "+nasty || e.Content != "<p>"+nasty+" ]]> end</p>" {
		t.Errorf("escaping: %+v", d)
	}
	if e.Published != "2026-03-01T09:30:00Z" || e.Updated != "2026-03-02T10:00:00-07:00" || d.Updated != e.Updated {
		t.Errorf("times: %q %q %q", e.Published, e.Updated, d.Updated)
	}
}

func TestJSONFeed(t *testing.T) {
	b, err := feed.RenderJSON(sample())
	if err != nil {
		t.Fatal(err)
	}
	var d struct {
		Version string `json:"version"`
		Title   string `json:"title"`
		Items   []struct {
			ID          string   `json:"id"`
			Title       string   `json:"title"`
			ContentHTML string   `json:"content_html"`
			Published   string   `json:"date_published"`
			Modified    string   `json:"date_modified"`
			Tags        []string `json:"tags"`
		} `json:"items"`
	}
	if err := json.Unmarshal(b, &d); err != nil {
		t.Fatalf("parse: %v", err)
	}
	it := d.Items[0]
	if d.Version != "https://jsonfeed.org/version/1.1" || d.Title != "Blog "+nasty || it.Title != "Hello "+nasty {
		t.Errorf("doc: %+v", d)
	}
	if it.Published != "2026-03-01T09:30:00Z" || it.Modified != "2026-03-02T10:00:00-07:00" {
		t.Errorf("times %q %q", it.Published, it.Modified)
	}
	if it.ContentHTML != "<p>"+nasty+" ]]> end</p>" || strings.Join(it.Tags, ",") != "go,a&b" {
		t.Errorf("item %+v", it)
	}
}

func TestEmptyFeed(t *testing.T) {
	f := feed.Feed{Title: "Empty"}
	rss, err := feed.RenderRSS(f)
	if err != nil || strings.Contains(string(rss), "lastBuildDate") || strings.Contains(string(rss), "<item>") {
		t.Errorf("rss: %v\n%s", err, rss)
	}
	atom, err := feed.RenderAtom(f)
	if err != nil || strings.Contains(string(atom), "<updated>") {
		t.Errorf("atom: %v\n%s", err, atom)
	}
	js, err := feed.RenderJSON(f)
	if err != nil || !strings.Contains(string(js), `"items": []`) {
		t.Errorf("json: %v\n%s", err, js)
	}
}

func TestDeterministic(t *testing.T) {
	for name, r := range map[string]func(feed.Feed) ([]byte, error){
		"rss": feed.RenderRSS, "atom": feed.RenderAtom, "json": feed.RenderJSON,
	} {
		a, _ := r(sample())
		b, _ := r(sample())
		if string(a) != string(b) {
			t.Errorf("%s differs between renders", name)
		}
	}
}

func TestHandlers(t *testing.T) {
	cases := []struct {
		name  string
		h     func(feed.Builder) http.HandlerFunc
		ctype string
	}{
		{"rss", feed.RSS, "application/rss+xml; charset=utf-8"},
		{"atom", feed.Atom, "application/atom+xml; charset=utf-8"},
		{"json", feed.JSON, "application/feed+json; charset=utf-8"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ok := httptest.NewRecorder()
			c.h(func(context.Context) (feed.Feed, error) { return sample(), nil })(ok, httptest.NewRequest("GET", "/f", nil))
			if ok.Code != 200 || ok.Header().Get("Content-Type") != c.ctype || ok.Body.Len() == 0 {
				t.Errorf("ok: %d %q", ok.Code, ok.Header().Get("Content-Type"))
			}
			bad := httptest.NewRecorder()
			c.h(func(context.Context) (feed.Feed, error) { return feed.Feed{Title: "partial"}, errors.New("boom") })(bad, httptest.NewRequest("GET", "/f", nil))
			if bad.Code != 500 || strings.Contains(bad.Body.String(), "partial") || strings.Contains(bad.Body.String(), "boom") {
				t.Errorf("error: %d %q", bad.Code, bad.Body.String())
			}
			if bad.Header().Get("Content-Type") == c.ctype {
				t.Errorf("error response kept feed content type")
			}
		})
	}
}

type app struct{ r *router.Router }

func (a app) Handler() http.Handler  { return a.r }
func (a app) Router() *router.Router { return a.r }

func TestExportDiscoversFeeds(t *testing.T) {
	r := router.New()
	r.Handle(http.MethodGet, "/", http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Home</title></head><body><h1>Home</h1></body></html>`))
	}))
	page := func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		_, _ = w.Write([]byte(`<!doctype html><html lang="en"><head><meta charset="utf-8"><title>Blog</title></head><body><h1>Blog</h1></body></html>`))
	}
	r.Handle(http.MethodGet, "/blog", http.HandlerFunc(page))
	r.Handle(http.MethodGet, "/blog/hello", http.HandlerFunc(page))
	build := func(context.Context) (feed.Feed, error) { return sample(), nil }
	r.Handle(http.MethodGet, "/blog/feed.xml", feed.RSS(build))
	r.Handle(http.MethodGet, "/blog/atom.xml", feed.Atom(build))
	r.Handle(http.MethodGet, "/blog/feed.json", feed.JSON(build))

	res := statictest.Export(t, app{r}, static.URL("https://example.com")).OK()
	want := map[string]func(feed.Feed) ([]byte, error){
		"blog/feed.xml": feed.RenderRSS, "blog/atom.xml": feed.RenderAtom, "blog/feed.json": feed.RenderJSON,
	}
	for p, render := range want {
		if !res.HasFile(p) {
			t.Errorf("%s not exported", p)
			continue
		}
		exp, _ := render(sample())
		if got := res.File(p); got != string(exp) {
			t.Errorf("%s not verbatim", p)
		}
	}
}
