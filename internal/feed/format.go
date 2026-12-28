package feed

import "encoding/xml"

// The structure of the document. Tags contain namespace prefixes as they are
// written, because encoding/xml would otherwise repeat the namespace on every
// element. To add an element of another namespace, declare its prefix in rss
// and in prologue, and keep the previous prologue in prologues.
// A nil pointer or an empty optional string leaves an element out.

const (
	atomNamespace    = "http://www.w3.org/2005/Atom"
	contentNamespace = "http://purl.org/rss/1.0/modules/content/"
	itunesNamespace  = "http://www.itunes.com/dtds/podcast-1.0.dtd"
	podcastNamespace = "https://podcastindex.org/namespace/1.0"
)

type rss struct {
	XMLName xml.Name `xml:"rss"`
	Version string   `xml:"version,attr"`
	Atom    string   `xml:"xmlns:atom,attr"`
	Content string   `xml:"xmlns:content,attr"`
	ITunes  string   `xml:"xmlns:itunes,attr"`
	Podcast string   `xml:"xmlns:podcast,attr"`
	Channel channel  `xml:"channel"`
}

type channel struct {
	Title              string           `xml:"title"`
	Link               string           `xml:"link"`
	Description        cdata            `xml:"description"`
	Language           string           `xml:"language"`
	Copyright          string           `xml:"copyright,omitempty"`
	AtomLinks          []atomLink       `xml:"atom:link"`
	Image              *image           `xml:"image"`
	Author             string           `xml:"itunes:author,omitempty"`
	Owner              *owner           `xml:"itunes:owner"`
	Artwork            *href            `xml:"itunes:image"`
	Type               string           `xml:"itunes:type"`
	Categories         []itunesCategory `xml:"itunes:category"`
	StandardCategories []string         `xml:"category"` // the names in Categories, each once
	Explicit           *bool            `xml:"itunes:explicit"`
	Block              string           `xml:"itunes:block,omitempty"`
	ShowGUID           string           `xml:"podcast:guid,omitempty"`
	Medium             string           `xml:"podcast:medium,omitempty"`
	Locked             *locked          `xml:"podcast:locked"`
	UpdateFrequency    string           `xml:"podcast:updateFrequency,omitempty"`
	Persons            []person         `xml:"podcast:person"`
	License            *license         `xml:"podcast:license"`
	Funding            []funding        `xml:"podcast:funding"`
	Txt                []txt            `xml:"podcast:txt"`
	Trailers           []trailer        `xml:"podcast:trailer"`
	Items              []item           `xml:"item"`
}

type item struct {
	Title       string    `xml:"title"`
	Link        string    `xml:"link"`
	GUID        *guid     `xml:"guid"`
	PubDate     string    `xml:"pubDate"`
	Description *cdata    `xml:"description"`
	Content     *cdata    `xml:"content:encoded"`
	Enclosure   enclosure `xml:"enclosure"`
	EpisodeType string    `xml:"itunes:episodeType"`
	Season      *int      `xml:"itunes:season"`
	Episode     *int      `xml:"itunes:episode"`
	Duration    *int      `xml:"itunes:duration"` // seconds
	Explicit    *bool     `xml:"itunes:explicit"`
	Artwork     *href     `xml:"itunes:image"`

	PodcastSeason  *seasonNumber   `xml:"podcast:season"`
	PodcastEpisode *episodeNumber  `xml:"podcast:episode"`
	Persons        []person        `xml:"podcast:person"`
	License        *license        `xml:"podcast:license"`
	Funding        []funding       `xml:"podcast:funding"`
	Txt            []txt           `xml:"podcast:txt"`
	Discussion     *socialInteract `xml:"podcast:socialInteract"`
	Chapters       *chaptersFile   `xml:"podcast:chapters"`
	Transcripts    []transcript    `xml:"podcast:transcript"`
}

type cdata struct {
	Text string `xml:",cdata"`
}

type atomLink struct {
	Rel  string `xml:"rel,attr"`
	Href string `xml:"href,attr"`
	Type string `xml:"type,attr,omitempty"`
}

type image struct {
	URL   string `xml:"url"`
	Title string `xml:"title"`
	Link  string `xml:"link"`
}

type owner struct {
	Name  string `xml:"itunes:name"`
	Email string `xml:"itunes:email,omitempty"`
}

type href struct {
	Href string `xml:"href,attr"`
}

type itunesCategory struct {
	Text          string           `xml:"text,attr"`
	Subcategories []itunesCategory `xml:"itunes:category"`
}

type guid struct {
	Value       string `xml:",chardata"`
	IsPermaLink *bool  `xml:"isPermaLink,attr"`
}

type enclosure struct {
	URL    string `xml:"url,attr"`
	Length int64  `xml:"length,attr"`
	Type   string `xml:"type,attr"`
}

type locked struct {
	Value string `xml:",chardata"`
	Owner string `xml:"owner,attr,omitempty"`
}

type person struct {
	Name  string `xml:",chardata"`
	Role  string `xml:"role,attr"`
	Group string `xml:"group,attr,omitempty"`
	Img   string `xml:"img,attr,omitempty"`
	Href  string `xml:"href,attr,omitempty"`
}

type license struct {
	Identifier string `xml:",chardata"`
	URL        string `xml:"url,attr,omitempty"`
}

type funding struct {
	Text string `xml:",chardata"`
	URL  string `xml:"url,attr"`
}

type txt struct {
	Value   string `xml:",chardata"`
	Purpose string `xml:"purpose,attr,omitempty"`
}

type trailer struct {
	Title   string `xml:",chardata"`
	URL     string `xml:"url,attr"`
	PubDate string `xml:"pubdate,attr"`
	Length  int64  `xml:"length,attr"`
	Type    string `xml:"type,attr"`
	Season  *int   `xml:"season,attr"`
}

type seasonNumber struct {
	Number int    `xml:",chardata"`
	Name   string `xml:"name,attr,omitempty"`
}

type episodeNumber struct {
	Number  int    `xml:",chardata"`
	Display string `xml:"display,attr,omitempty"`
}

type socialInteract struct {
	Protocol string `xml:"protocol,attr"`
	URI      string `xml:"uri,attr"`
}

type chaptersFile struct {
	URL  string `xml:"url,attr"`
	Type string `xml:"type,attr"`
}

type transcript struct {
	URL      string `xml:"url,attr"`
	Type     string `xml:"type,attr"`
	Language string `xml:"language,attr"`
	Rel      string `xml:"rel,attr,omitempty"`
}
