// Package feed extracts bounded, displayable entries from public feeds.
package feed

import (
	"encoding/xml"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"
)

const MaxBytes = 2 << 20

const (
	atomNS = "http://www.w3.org/2005/Atom"
	rdfNS  = "http://www.w3.org/1999/02/22-rdf-syntax-ns#"
)

// Entry contains presentation text rather than markup supplied by the publisher.
type Entry struct {
	Title, Summary, Link string
}

type parsedEntry struct {
	title, description, content string
	link                        string
	published                   time.Time
}

type document struct {
	XMLName xml.Name
	Base    string `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
	Channel *struct {
		Base  string    `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
		Items []rssItem `xml:"item"`
	} `xml:"channel"`
	RSS1 []rssItem  `xml:"item"`
	Atom []atomItem `xml:"entry"`
}

type rssItem struct {
	Base        string  `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
	Title       string  `xml:"title"`
	Description string  `xml:"description"`
	Content     string  `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	Link        rssLink `xml:"link"`
	Published   string  `xml:"pubDate"`
	Date        string  `xml:"http://purl.org/dc/elements/1.1/ date"`
	GUID        rssGUID `xml:"guid"`
}

type rssLink struct {
	Base  string `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
	Value string `xml:",chardata"`
}

type rssGUID struct {
	Permalink string `xml:"isPermaLink,attr"`
	Value     string `xml:",chardata"`
}

type atomItem struct {
	Base      string     `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
	Title     atomText   `xml:"title"`
	Summary   atomText   `xml:"summary"`
	Content   atomText   `xml:"content"`
	Links     []atomLink `xml:"link"`
	Published string     `xml:"published"`
	Updated   string     `xml:"updated"`
}

type atomLink struct {
	Base string `xml:"http://www.w3.org/XML/1998/namespace base,attr"`
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
}

type atomText string

func (text *atomText) UnmarshalXML(d *xml.Decoder, start xml.StartElement) error {
	for _, attr := range start.Attr {
		if attr.Name.Space == "" && attr.Name.Local == "type" {
			switch attr.Value {
			case "xhtml":
				var field struct {
					Markup string `xml:",innerxml"`
				}
				err := d.DecodeElement(&field, &start)
				*text = atomText(field.Markup)
				return err
			case "text", "html", "text/plain", "text/html":
			default:
				return d.Skip()
			}
		}
	}
	var value string
	err := d.DecodeElement(&value, &start)
	*text = atomText(value)
	return err
}

// Latest reads RSS 1.0, RSS 2.0, or Atom. Dated entries are ordered newest first;
// ties and undated entries retain publisher order. It never requests article URLs.
func Latest(data []byte, base *url.URL, limit int) ([]Entry, error) {
	if len(data) > MaxBytes {
		return nil, errors.New("订阅源超过大小限制")
	}
	var doc document
	if err := xml.Unmarshal(data, &doc); err != nil {
		return nil, err
	}
	base = withBase(base, doc.Base)
	var parsed []parsedEntry
	switch {
	case doc.XMLName.Local == "rss" && doc.Channel != nil:
		parsed = parseRSS(doc.Channel.Items, withBase(base, doc.Channel.Base))
	case doc.XMLName == (xml.Name{Space: rdfNS, Local: "RDF"}):
		parsed = parseRSS(doc.RSS1, base)
	case doc.XMLName.Local == "feed" && (doc.XMLName.Space == atomNS || doc.XMLName.Space == ""):
		parsed = parseAtom(doc.Atom, base)
	default:
		return nil, errors.New("不支持的 RSS 或 Atom 格式")
	}
	slices.SortStableFunc(parsed, func(a, b parsedEntry) int { return b.published.Compare(a.published) })
	entries := make([]Entry, 0, min(max(limit, 0), len(parsed)))
	for _, item := range parsed {
		if len(entries) >= limit {
			break
		}
		title := PlainText(item.title, 100)
		if title == "" || item.link != "" && slices.ContainsFunc(entries, func(entry Entry) bool { return item.link == entry.Link }) {
			continue
		}
		summary := PlainText(item.description, 140)
		if summary == "" {
			summary = PlainText(item.content, 140)
		}
		entries = append(entries, Entry{Title: title, Summary: summary, Link: item.link})
	}
	return entries, nil
}

func parseRSS(items []rssItem, base *url.URL) []parsedEntry {
	parsed := make([]parsedEntry, 0, len(items))
	for _, item := range items {
		itemBase := withBase(base, item.Base)
		link := itemLink(item.Link.Value, withBase(itemBase, item.Link.Base))
		if link == "" && !strings.EqualFold(item.GUID.Permalink, "false") {
			link = itemLink(item.GUID.Value, nil)
		}
		parsed = append(parsed, parsedEntry{item.Title, item.Description, item.Content, link, parseDate(item.Published, item.Date)})
	}
	return parsed
}

func parseAtom(items []atomItem, base *url.URL) []parsedEntry {
	parsed := make([]parsedEntry, 0, len(items))
	for _, item := range items {
		itemBase := withBase(base, item.Base)
		link := ""
		for _, candidate := range item.Links {
			if candidate.Rel != "" && candidate.Rel != "alternate" {
				continue
			}
			link = itemLink(candidate.Href, withBase(itemBase, candidate.Base))
			if link != "" {
				break
			}
		}
		parsed = append(parsed, parsedEntry{string(item.Title), string(item.Summary), string(item.Content), link, parseDate(item.Published, item.Updated)})
	}
	return parsed
}

func parseDate(values ...string) time.Time {
	for _, raw := range values {
		raw = strings.TrimSpace(raw)
		if raw == "" {
			continue
		}
		for _, layout := range [...]string{time.RFC3339, time.RFC1123Z, time.RFC1123, time.RFC822Z, time.RFC822, "Mon, 2 Jan 2006 15:04:05 -0700", time.DateOnly} {
			if date, err := time.Parse(layout, raw); err == nil {
				return date
			}
		}
	}
	return time.Time{}
}
