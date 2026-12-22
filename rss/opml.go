package rss

import (
	"encoding/xml"
	"io"
)

// OPML is the format readers use to move subscription lists between each
// other. Groups map to outlines holding feeds; names to the text attribute.

type opml struct {
	XMLName xml.Name  `xml:"opml"`
	Version string    `xml:"version,attr"`
	Title   string    `xml:"head>title"`
	Body    []outline `xml:"body>outline"`
}

type outline struct {
	Text     string    `xml:"text,attr"`
	Title    string    `xml:"title,attr,omitempty"`
	Type     string    `xml:"type,attr,omitempty"`
	XMLURL   string    `xml:"xmlUrl,attr,omitempty"`
	HTMLURL  string    `xml:"htmlUrl,attr,omitempty"`
	Children []outline `xml:"outline"`
}

// Subscription is one feed read from OPML.
type Subscription struct {
	URL, Name, Group string
}

// ReadOPML lists the feeds in an OPML file. A feed nested in outlines takes
// the innermost one as its group; deeper nesting is flattened.
func ReadOPML(r io.Reader) ([]Subscription, error) {
	var doc opml
	if err := xml.NewDecoder(r).Decode(&doc); err != nil {
		return nil, err
	}
	var out []Subscription
	var walk func([]outline, string)
	walk = func(os []outline, group string) {
		for _, o := range os {
			name := o.Text
			if name == "" {
				name = o.Title
			}
			if o.XMLURL != "" {
				out = append(out, Subscription{o.XMLURL, name, group})
				continue
			}
			walk(o.Children, name)
		}
	}
	walk(doc.Body, "")
	return out, nil
}

// WriteOPML writes feeds as OPML 2.0, groups as outlines around their feeds.
// Auth headers are left out: OPML files get shared.
func WriteOPML(w io.Writer, feeds []Feed) error {
	doc := opml{Version: "2.0", Title: "rss subscriptions"}
	group := map[string]int{}
	for _, f := range feeds {
		o := outline{Text: f.Label(), Title: f.Label(), Type: "rss", XMLURL: f.URL, HTMLURL: f.Site}
		if f.Group == "" {
			doc.Body = append(doc.Body, o)
			continue
		}
		i, ok := group[f.Group]
		if !ok {
			i = len(doc.Body)
			group[f.Group] = i
			doc.Body = append(doc.Body, outline{Text: f.Group, Title: f.Group})
		}
		doc.Body[i].Children = append(doc.Body[i].Children, o)
	}
	if _, err := io.WriteString(w, xml.Header); err != nil {
		return err
	}
	enc := xml.NewEncoder(w)
	enc.Indent("", "  ")
	if err := enc.Encode(doc); err != nil {
		return err
	}
	_, err := io.WriteString(w, "\n")
	return err
}
