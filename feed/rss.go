package feed

import (
	"encoding/xml"
	"time"
)

const xmlHeader = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"

type rssDoc struct {
	XML     xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Content string     `xml:"xmlns:content,attr"`
	AtomNS  string     `xml:"xmlns:atom,attr"`
	Channel rssChannel `xml:"channel"`
}

type rssChannel struct {
	Title         string     `xml:"title"`
	Link          string     `xml:"link,omitempty"`
	Description   string     `xml:"description"`
	Language      string     `xml:"language,omitempty"`
	Copyright     string     `xml:"copyright,omitempty"`
	ManagingEd    string     `xml:"managingEditor,omitempty"`
	LastBuildDate string     `xml:"lastBuildDate,omitempty"`
	Self          *rssSelf   `xml:"atom:link"`
	Items         []rssEntry `xml:"item"`
}

type rssSelf struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr"`
	Type string `xml:"type,attr"`
}

type rssEntry struct {
	Title       string    `xml:"title,omitempty"`
	Link        string    `xml:"link,omitempty"`
	GUID        *rssGUID  `xml:"guid"`
	Description string    `xml:"description,omitempty"`
	Content     *rssCDATA `xml:"content:encoded"`
	Author      string    `xml:"author,omitempty"`
	Categories  []string  `xml:"category"`
	PubDate     string    `xml:"pubDate,omitempty"`
}

type rssCDATA struct {
	Body string `xml:",cdata"`
}

type rssGUID struct {
	Permalink bool   `xml:"isPermaLink,attr"`
	Value     string `xml:",chardata"`
}

func rssPerson(a Author) string {
	switch {
	case a.Email != "" && a.Name != "":
		return a.Email + " (" + a.Name + ")"
	case a.Email != "":
		return a.Email
	}
	return ""
}

// RenderRSS renders f as RSS 2.0.
func RenderRSS(f Feed) ([]byte, error) {
	ch := rssChannel{
		Title: f.Title, Link: f.SiteURL, Description: f.Description,
		Language: f.Language, Copyright: f.Copyright, ManagingEd: rssPerson(f.Author),
	}
	if t := f.updated(); !t.IsZero() {
		ch.LastBuildDate = t.Format(time.RFC1123Z)
	}
	if f.FeedURL != "" {
		ch.Self = &rssSelf{Href: f.FeedURL, Rel: "self", Type: "application/rss+xml"}
	}
	for _, it := range f.Items {
		e := rssEntry{
			Title: it.Title, Link: it.URL, Description: it.Summary,
			Author: rssPerson(it.Author), Categories: it.Tags,
		}
		if id := it.id(); id != "" {
			e.GUID = &rssGUID{Permalink: id == it.URL, Value: id}
		}
		if it.ContentHTML != "" {
			e.Content = &rssCDATA{Body: it.ContentHTML}
		}
		if !it.Published.IsZero() {
			e.PubDate = it.Published.Format(time.RFC1123Z)
		}
		ch.Items = append(ch.Items, e)
	}
	out, err := xml.MarshalIndent(rssDoc{
		Version: "2.0",
		Content: "http://purl.org/rss/1.0/modules/content/",
		AtomNS:  "http://www.w3.org/2005/Atom",
		Channel: ch,
	}, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xmlHeader), append(out, '\n')...), nil
}
