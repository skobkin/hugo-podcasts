package build

import (
	"encoding/xml"
	"os"
	"path/filepath"
	"testing"
)

// The structure of a feed as an app reads it, with namespaces instead of
// prefixes. It is independent of the types that write the feed.
type rssFeed struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Channel struct {
		Title       string  `xml:"title"`
		Description string  `xml:"description"`
		Language    string  `xml:"language"`
		Copyright   *string `xml:"copyright"`
		// Artwork, Atom and Categories come before Image, Link and StandardCategories, whose tags
		// have no namespace and match any.
		Artwork []rssHref `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd image"`
		Atom    []rssAtom `xml:"http://www.w3.org/2005/Atom link"`
		Link    []string  `xml:"link"`
		Image   *struct {
			URL   string `xml:"url"`
			Title string `xml:"title"`
			Link  string `xml:"link"`
		} `xml:"image"`
		Author *string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd author"`
		Owner  *struct {
			Name  string  `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd name"`
			Email *string `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd email"`
		} `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd owner"`
		Type               string        `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd type"`
		Categories         []rssCategory `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd category"`
		StandardCategories []rssText     `xml:"category"`
		Explicit           *string       `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd explicit"`
		Block              *string       `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd block"`
		Items              []rssItem     `xml:"item"`
	} `xml:"channel"`
}

type rssAtom struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
	Type string `xml:"type,attr"`
}

type rssHref struct {
	Href string `xml:"href,attr"`
}

type rssCategory struct {
	Text string        `xml:"text,attr"`
	Sub  []rssCategory `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd category"`
}

// rssText is an element with its namespace, which is empty in RSS itself.
type rssText struct {
	XMLName xml.Name
	Text    string `xml:",chardata"`
}

type rssItem struct {
	Title string `xml:"title"`
	Link  string `xml:"link"`
	GUID  *struct {
		Value       string  `xml:",chardata"`
		IsPermaLink *string `xml:"isPermaLink,attr"`
	} `xml:"guid"`
	PubDate     string  `xml:"pubDate"`
	Description *string `xml:"description"`
	Content     *string `xml:"http://purl.org/rss/1.0/modules/content/ encoded"`
	Enclosures  []struct {
		URL    string `xml:"url,attr"`
		Length string `xml:"length,attr"`
		Type   string `xml:"type,attr"`
	} `xml:"enclosure"`
	EpisodeType string    `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd episodeType"`
	Season      *string   `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd season"`
	Episode     *string   `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd episode"`
	Duration    *string   `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd duration"`
	Explicit    *string   `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd explicit"`
	Artwork     []rssHref `xml:"http://www.itunes.com/dtds/podcast-1.0.dtd image"`
}

// Paths of the feeds of exampleSite.
const (
	exampleFeed = "@example-show/feed.xml"
	fieldFeed   = "feeds/field-notes.xml"
)

func parseFeed(t *testing.T, body string) rssFeed {
	t.Helper()
	var feed rssFeed
	if err := xml.Unmarshal([]byte(body), &feed); err != nil {
		t.Fatalf("the feed is not well-formed: %v\n%s", err, body)
	}
	return feed
}

// publishedFeed reads a feed from a rendered site.
func publishedFeed(t *testing.T, public, name string) rssFeed {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(public, filepath.FromSlash(name)))
	if err != nil {
		t.Fatal(err)
	}
	return parseFeed(t, string(b))
}

// item finds the item with an identifier.
func (f *rssFeed) item(t *testing.T, guid string) rssItem {
	t.Helper()
	for _, i := range f.Channel.Items {
		if i.GUID != nil && i.GUID.Value == guid {
			return i
		}
	}
	t.Fatalf("no item has the GUID %q", guid)
	return rssItem{}
}

// TestExampleFeeds is a first look at both example sites.
func TestExampleFeeds(t *testing.T) {
	t.Parallel()
	for name, items := range map[string]map[string]int{
		"exampleSite":      {exampleFeed: 4, fieldFeed: 2},
		"exampleLocalSite": {"show/feed.xml": 2},
	} {
		public := copySite(t, name).build()
		for file, want := range items {
			if got := len(publishedFeed(t, public, file).Channel.Items); got != want {
				t.Errorf("%s: %s has %d items, want %d", name, file, got, want)
			}
		}
	}
}
