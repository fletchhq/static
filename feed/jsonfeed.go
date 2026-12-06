package feed

import (
	"bytes"
	"encoding/json"
	"time"
)

type jsonAuthor struct {
	Name   string `json:"name,omitempty"`
	URL    string `json:"url,omitempty"`
	Avatar string `json:"avatar,omitempty"`
}

type jsonItem struct {
	ID            string       `json:"id"`
	URL           string       `json:"url,omitempty"`
	Title         string       `json:"title,omitempty"`
	ContentHTML   string       `json:"content_html,omitempty"`
	Summary       string       `json:"summary,omitempty"`
	DatePublished string       `json:"date_published,omitempty"`
	DateModified  string       `json:"date_modified,omitempty"`
	Authors       []jsonAuthor `json:"authors,omitempty"`
	Tags          []string     `json:"tags,omitempty"`
}

type jsonDoc struct {
	Version     string       `json:"version"`
	Title       string       `json:"title"`
	HomePageURL string       `json:"home_page_url,omitempty"`
	FeedURL     string       `json:"feed_url,omitempty"`
	Description string       `json:"description,omitempty"`
	Language    string       `json:"language,omitempty"`
	Authors     []jsonAuthor `json:"authors,omitempty"`
	Items       []jsonItem   `json:"items"`
}

func jsonAuthors(a Author) []jsonAuthor {
	if a.Name == "" && a.URL == "" {
		return nil
	}
	return []jsonAuthor{{Name: a.Name, URL: a.URL}}
}

// RenderJSON renders f as JSON Feed 1.1.
func RenderJSON(f Feed) ([]byte, error) {
	d := jsonDoc{
		Version: "https://jsonfeed.org/version/1.1", Title: f.Title,
		HomePageURL: f.SiteURL, FeedURL: f.FeedURL, Description: f.Description,
		Language: f.Language, Authors: jsonAuthors(f.Author), Items: []jsonItem{},
	}
	for _, it := range f.Items {
		j := jsonItem{
			ID: it.id(), URL: it.URL, Title: it.Title, ContentHTML: it.ContentHTML,
			Summary: it.Summary, Authors: jsonAuthors(it.Author), Tags: it.Tags,
		}
		if j.ContentHTML == "" && j.Summary == "" {
			j.Summary = it.Title
		}
		if !it.Published.IsZero() {
			j.DatePublished = it.Published.Format(time.RFC3339)
		}
		if !it.Updated.IsZero() {
			j.DateModified = it.Updated.Format(time.RFC3339)
		}
		d.Items = append(d.Items, j)
	}
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(d); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}
