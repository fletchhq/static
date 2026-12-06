// Package feed renders RSS 2.0, Atom 1.0 and JSON Feed 1.1 documents and
// serves them as http handlers. Output is deterministic: no clock is read.
package feed

import (
	"context"
	"net/http"
	"time"
)

// Author is a person credited on a feed or an item.
type Author struct {
	Name  string
	Email string
	URL   string
}

func (a Author) zero() bool { return a == Author{} }

// Item is one entry of a feed.
type Item struct {
	ID          string
	Title       string
	URL         string
	Summary     string
	ContentHTML string
	Author      Author
	Published   time.Time
	Updated     time.Time
	Tags        []string
}

// Feed is the channel-level data plus its items.
type Feed struct {
	Title       string
	Description string
	SiteURL     string
	FeedURL     string
	Language    string
	Copyright   string
	Author      Author
	Updated     time.Time
	Items       []Item
}

// Builder produces the feed for one request.
type Builder func(ctx context.Context) (Feed, error)

// RSS serves fn as RSS 2.0.
func RSS(fn Builder) http.HandlerFunc {
	return serve(fn, "application/rss+xml; charset=utf-8", RenderRSS)
}

// Atom serves fn as Atom 1.0.
func Atom(fn Builder) http.HandlerFunc {
	return serve(fn, "application/atom+xml; charset=utf-8", RenderAtom)
}

// JSON serves fn as JSON Feed 1.1.
func JSON(fn Builder) http.HandlerFunc {
	return serve(fn, "application/feed+json; charset=utf-8", RenderJSON)
}

func serve(fn Builder, ctype string, render func(Feed) ([]byte, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		f, err := fn(r.Context())
		var body []byte
		if err == nil {
			body, err = render(f)
		}
		if err != nil {
			http.Error(w, http.StatusText(http.StatusInternalServerError), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", ctype)
		w.WriteHeader(http.StatusOK)
		if r.Method != http.MethodHead {
			_, _ = w.Write(body)
		}
	}
}

// updated is Feed.Updated, or the newest item time, or zero.
func (f Feed) updated() time.Time {
	if !f.Updated.IsZero() {
		return f.Updated
	}
	var m time.Time
	for _, it := range f.Items {
		if it.Updated.After(m) {
			m = it.Updated
		}
		if it.Published.After(m) {
			m = it.Published
		}
	}
	return m
}

func (it Item) id() string {
	if it.ID != "" {
		return it.ID
	}
	return it.URL
}

func (it Item) updatedOrPublished() time.Time {
	if !it.Updated.IsZero() {
		return it.Updated
	}
	return it.Published
}
