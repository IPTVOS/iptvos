package statuspage

import (
	"encoding/xml"
	"time"
)

// Item is one entry of the feeds: an incident or a maintenance, with its
// latest text.
type Item struct {
	ID        string // stable: "incident-12", "maintenance-3"
	Title     string
	Text      string
	Link      string // absolute
	Published time.Time
	Updated   time.Time
}

// Feed is the status page's feed (title: "<panel name> status").
type Feed struct {
	Title   string
	Link    string // the status page, absolute
	Self    string // the feed's own address
	Updated time.Time
	Items   []Item
}

type atomLink struct {
	Href string `xml:"href,attr"`
	Rel  string `xml:"rel,attr,omitempty"`
	Type string `xml:"type,attr,omitempty"`
}

type atomText struct {
	Type string `xml:"type,attr"`
	Body string `xml:",chardata"`
}

type atomEntry struct {
	ID        string   `xml:"id"`
	Title     string   `xml:"title"`
	Link      atomLink `xml:"link"`
	Published string   `xml:"published"`
	Updated   string   `xml:"updated"`
	Content   atomText `xml:"content"`
}

type atomFeed struct {
	XMLName xml.Name    `xml:"http://www.w3.org/2005/Atom feed"`
	ID      string      `xml:"id"`
	Title   string      `xml:"title"`
	Updated string      `xml:"updated"`
	Links   []atomLink  `xml:"link"`
	Entries []atomEntry `xml:"entry"`
}

// Atom renders the feed as Atom 1.0 (plain text content, escaped).
func (f Feed) Atom() ([]byte, error) {
	out := atomFeed{ID: f.Link, Title: f.Title, Updated: f.Updated.UTC().Format(time.RFC3339),
		Links: []atomLink{{Href: f.Link}, {Href: f.Self, Rel: "self", Type: "application/atom+xml"}}}
	for _, it := range f.Items {
		out.Entries = append(out.Entries, atomEntry{ID: f.Link + "#" + it.ID, Title: it.Title, Link: atomLink{Href: it.Link},
			Published: it.Published.UTC().Format(time.RFC3339), Updated: it.Updated.UTC().Format(time.RFC3339),
			Content: atomText{Type: "text", Body: it.Text}})
	}
	b, err := xml.MarshalIndent(out, "", "  ")
	return append([]byte(xml.Header), b...), err
}

type rssGUID struct {
	Perma string `xml:"isPermaLink,attr"`
	ID    string `xml:",chardata"`
}

type rssItem struct {
	Title   string  `xml:"title"`
	Link    string  `xml:"link"`
	GUID    rssGUID `xml:"guid"`
	PubDate string  `xml:"pubDate"`
	Desc    string  `xml:"description"`
}

type rssChannel struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	Description string    `xml:"description"`
	LastBuild   string    `xml:"lastBuildDate"`
	Items       []rssItem `xml:"item"`
}

type rssFeed struct {
	XMLName xml.Name   `xml:"rss"`
	Version string     `xml:"version,attr"`
	Channel rssChannel `xml:"channel"`
}

// RSS renders the feed as RSS 2.0.
func (f Feed) RSS() ([]byte, error) {
	out := rssFeed{Version: "2.0", Channel: rssChannel{Title: f.Title, Link: f.Link, Description: f.Title, LastBuild: f.Updated.UTC().Format(time.RFC1123Z)}}
	for _, it := range f.Items {
		out.Channel.Items = append(out.Channel.Items, rssItem{Title: it.Title, Link: it.Link, GUID: rssGUID{Perma: "false", ID: f.Link + "#" + it.ID},
			PubDate: it.Updated.UTC().Format(time.RFC1123Z), Desc: it.Text})
	}
	b, err := xml.MarshalIndent(out, "", "  ")
	return append([]byte(xml.Header), b...), err
}
