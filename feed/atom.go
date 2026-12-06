package feed

import (
	"encoding/xml"
	"time"
)

type atomDoc struct {
	XMLName  xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	Lang     string      `xml:"xml:lang,attr,omitempty"`
	Title    string      `xml:"title"`
	Subtitle string      `xml:"subtitle,omitempty"`
	ID       string      `xml:"id"`
	Updated  string      `xml:"updated,omitempty"`
	Links    []atomLink  `xml:"link"`
	Author   *atomPerson `xml:"author"`
	Rights   string      `xml:"rights,omitempty"`
	Entries  []atomEntry `xml:"entry"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr,omitempty"`
	Type string `xml:"type,attr,omitempty"`
	Href string `xml:"href,attr"`
}

type atomPerson struct {
	Name  string `xml:"name"`
	Email string `xml:"email,omitempty"`
	URI   string `xml:"uri,omitempty"`
}

type atomText struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

type atomCat struct {
	Term string `xml:"term,attr"`
}

type atomEntry struct {
	Title      string      `xml:"title"`
	ID         string      `xml:"id"`
	Links      []atomLink  `xml:"link"`
	Updated    string      `xml:"updated,omitempty"`
	Published  string      `xml:"published,omitempty"`
	Author     *atomPerson `xml:"author"`
	Summary    *atomText   `xml:"summary"`
	Content    *atomText   `xml:"content"`
	Categories []atomCat   `xml:"category"`
}

func atomAuthor(a Author) *atomPerson {
	if a.zero() {
		return nil
	}
	return &atomPerson{Name: a.Name, Email: a.Email, URI: a.URL}
}

// RenderAtom renders f as Atom 1.0.
func RenderAtom(f Feed) ([]byte, error) {
	id := f.FeedURL
	if id == "" {
		id = f.SiteURL
	}
	d := atomDoc{
		Lang: f.Language, Title: f.Title, Subtitle: f.Description, ID: id,
		Author: atomAuthor(f.Author), Rights: f.Copyright,
	}
	if t := f.updated(); !t.IsZero() {
		d.Updated = t.Format(time.RFC3339)
	}
	if f.FeedURL != "" {
		d.Links = append(d.Links, atomLink{Rel: "self", Type: "application/atom+xml", Href: f.FeedURL})
	}
	if f.SiteURL != "" {
		d.Links = append(d.Links, atomLink{Rel: "alternate", Type: "text/html", Href: f.SiteURL})
	}
	for _, it := range f.Items {
		e := atomEntry{Title: it.Title, ID: it.id(), Author: atomAuthor(it.Author)}
		if it.URL != "" {
			e.Links = append(e.Links, atomLink{Rel: "alternate", Type: "text/html", Href: it.URL})
		}
		if t := it.updatedOrPublished(); !t.IsZero() {
			e.Updated = t.Format(time.RFC3339)
		}
		if !it.Published.IsZero() {
			e.Published = it.Published.Format(time.RFC3339)
		}
		if it.Summary != "" {
			e.Summary = &atomText{Type: "text", Body: it.Summary}
		}
		if it.ContentHTML != "" {
			e.Content = &atomText{Type: "html", Body: it.ContentHTML}
		}
		for _, tg := range it.Tags {
			e.Categories = append(e.Categories, atomCat{Term: tg})
		}
		d.Entries = append(d.Entries, e)
	}
	out, err := xml.MarshalIndent(d, "", "  ")
	if err != nil {
		return nil, err
	}
	return append([]byte(xmlHeader), append(out, '\n')...), nil
}
