package feedcheck

import (
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// The feeds and the catalog are written by hand. A fixture made with the writer
// of the module would share its mistakes.

const head = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:podcast="https://podcastindex.org/namespace/1.0">
  <channel>
    <title>Example Show</title>
    <link>https://example.org/show/</link>
    <description><![CDATA[<p>About the show</p>]]></description>
    <language>en-GB</language>
    <copyright>2024 Example Studio</copyright>
    <atom:link rel="self" href="https://example.org/show/feed.xml" type="application/rss+xml"></atom:link>
    <atom:link rel="hub" href="https://hub.example.org/"></atom:link>
    <atom:link rel="hub" href="https://hub2.example.org/"></atom:link>
    <image>
      <url>https://media.example.org/show.png</url>
      <title>Example Show</title>
      <link>https://example.org/show/</link>
    </image>
    <itunes:author>Example Studio</itunes:author>
    <itunes:owner>
      <itunes:name>Ada Example</itunes:name>
      <itunes:email>ada@example.org</itunes:email>
    </itunes:owner>
    <itunes:image href="https://media.example.org/show.png"></itunes:image>
    <itunes:type>serial</itunes:type>
    <itunes:category text="Technology"></itunes:category>
    <itunes:category text="Society &amp; Culture">
      <itunes:category text="Documentary"></itunes:category>
      <itunes:category text="Technology"></itunes:category>
    </itunes:category>
    <category>Technology</category>
    <category>Society &amp; Culture</category>
    <category>Documentary</category>
    <itunes:explicit>false</itunes:explicit>
    <podcast:guid>01234567-89ab-5cde-8f01-23456789abcd</podcast:guid>
    <podcast:medium>podcast</podcast:medium>
    <podcast:locked owner="ada@example.org">yes</podcast:locked>
    <podcast:updateFrequency>Weekly</podcast:updateFrequency>
    <podcast:person role="Host" group="Cast" img="https://example.org/ada.png" href="https://example.org/ada">Ada Example</podcast:person>
    <podcast:license url="https://example.org/terms">example-1</podcast:license>
    <podcast:funding url="https://example.org/give">Support</podcast:funding>
    <podcast:txt purpose="verify">0012</podcast:txt>
    <podcast:trailer url="https://media.example.org/t.mp3" pubdate="Wed, 01 May 2024 07:00:00 +0000" length="1" type="audio/mpeg" season="2">Soon</podcast:trailer>
`

const itemFinale = `    <item>
      <title>Finale</title>
      <link>https://example.org/show/finale/</link>
      <guid>https://example.org/show/finale/</guid>
      <pubDate>Thu, 02 May 2024 09:00:00 +0200</pubDate>
      <description><![CDATA[<p>The end</p>]]></description>
      <content:encoded><![CDATA[<p>The end</p>]]></content:encoded>
      <enclosure url="https://media.example.org/finale.mp3" length="5368709123" type="audio/mpeg"></enclosure>
      <itunes:episodeType>full</itunes:episodeType>
      <itunes:season>2</itunes:season>
      <itunes:episode>3</itunes:episode>
      <itunes:duration>1800</itunes:duration>
      <itunes:explicit>true</itunes:explicit>
      <itunes:image href="https://media.example.org/finale.png"></itunes:image>
      <podcast:season name="Second year">2</podcast:season>
      <podcast:episode display="Ch. 3">3</podcast:episode>
      <podcast:person role="Guest">Brook Sample</podcast:person>
      <podcast:license url="https://example.org/terms/2">example-2</podcast:license>
      <podcast:socialInteract protocol="activitypub" uri="https://social.example.org/1"></podcast:socialInteract>
      <podcast:chapters url="https://media.example.org/finale.json" type="application/json+chapters"></podcast:chapters>
      <podcast:transcript url="https://media.example.org/finale.srt" type="application/x-subrip" language="en" rel="captions"></podcast:transcript>
      <podcast:transcript url="https://media.example.org/finale.html" type="text/html" language="de"></podcast:transcript>
    </item>
`

const itemPilot = `    <item>
      <title>Pilot</title>
      <link>https://example.org/show/pilot/</link>
      <guid isPermaLink="false">urn:example:pilot</guid>
      <pubDate>Wed, 01 May 2024 07:00:00 +0000</pubDate>
      <description>&lt;p&gt;Start&lt;/p&gt;</description>
      <content:encoded><![CDATA[<p>Start</p>]]></content:encoded>
      <enclosure url="http://old.example.org/get?ep=1&amp;f=mp3" length="1000" type="audio/mpeg"></enclosure>
      <itunes:episodeType>trailer</itunes:episodeType>
      <itunes:explicit>false</itunes:explicit>
    </item>
`

const itemSecond = `    <item>
      <title>Second</title>
      <link>https://example.org/show/second/</link>
      <guid isPermaLink="false">https://old.example.org/?p=12</guid>
      <pubDate>Wed, 01 May 2024 09:00:00 +0200</pubDate>
      <enclosure url="https://media.example.org/second%20one.mp3" length="2000" type="audio/mpeg"></enclosure>
      <itunes:episodeType>full</itunes:episodeType>
    </item>
`

const tail = `  </channel>
</rss>
`

const valid = head + itemFinale + itemPilot + itemSecond + tail

func ref[T any](v T) *T { return &v }

func episode(id, title string, published time.Time) content.Episode {
	return content.Episode{
		ID:              id,
		PrimaryLanguage: "en",
		Pages: map[string]content.Page{
			"en": {URL: "https://example.org/show/" + id + "/", Title: title},
			"de": {URL: "https://example.org/de/" + id + "/", Title: title + " (de)"},
		},
		PublishedAt: published,
		EpisodeType: "full",
		Audio:       id,
	}
}

func asset(name, url, mimeType string, size int64) inventory.Asset {
	return inventory.Asset{Ref: name, EffectiveURL: url, MIMEType: mimeType, Size: size}
}

// fixture returns a catalog whose first show has the feed valid, and its
// inventory. The second show has an episode with the ID of one of the first.
func fixture() (*content.Catalog, *inventory.Inventory) {
	finale := episode("finale", "Finale", time.Date(2024, 5, 2, 9, 0, 0, 0, time.FixedZone("", 7200)))
	finale.GUID = &content.GUID{Value: "https://example.org/show/finale/"}
	finale.Season, finale.SeasonName = ref(2), "Second year"
	finale.Episode, finale.EpisodeDisplay = ref(3), "Ch. 3"
	finale.Duration, finale.EffectiveExplicit = ref(1800), ref(true)
	finale.Artwork, finale.Chapters = "own", "chapters"
	finale.Transcripts = []content.Transcript{
		{Asset: "srt", Language: "en", Rel: "captions"},
		{Asset: "http-vtt", Language: "fr"},
		{Asset: "html", Language: "de"},
	}

	// The two have the same instant in different zones.
	pilot := episode("pilot", "Pilot", time.Date(2024, 5, 1, 7, 0, 0, 0, time.UTC))
	pilot.GUID = &content.GUID{Value: "urn:example:pilot"}
	pilot.EpisodeType, pilot.EffectiveExplicit = "trailer", ref(false)
	pilot.Artwork, pilot.Chapters = "art", "http-chapters"
	second := episode("second", "Second", time.Date(2024, 5, 1, 9, 0, 0, 0, time.FixedZone("", 7200)))
	second.GUID = &content.GUID{Value: "https://old.example.org/?p=12", IsPermaLink: ref(false)}

	show := content.Show{
		ID:              "example-show",
		GUID:            "01234567-89ab-5cde-8f01-23456789abcd",
		PrimaryLanguage: "en",
		Pages:           map[string]content.Page{"en": {URL: "https://example.org/show/", Title: "Example Show"}},
		FeedLanguage:    "en-GB",
		Author:          "Example Studio",
		Owner:           &content.Owner{Name: "Ada Example", Email: "ada@example.org"},
		Copyright:       "2024 Example Studio",
		Explicit:        ref(false),
		ShowType:        "serial",
		Categories: []content.Category{
			{Name: "Technology"},
			{Name: "Society & Culture", Subcategories: []string{"Documentary", "Technology"}},
		},
		Artwork: "art",
		Medium:  "podcast",
		Feed: content.Feed{
			URL:  "https://example.org/show/feed.xml",
			Hubs: []string{"https://hub.example.org/", "https://hub2.example.org/"},
		},
		Episodes: []content.Episode{second, pilot, finale}, // not in the order of the feed
	}
	other := content.Show{
		ID:              "other-show",
		PrimaryLanguage: "en",
		Pages:           map[string]content.Page{"en": {URL: "https://example.org/other/", Title: "Other Show"}},
		FeedLanguage:    "en",
		ShowType:        "episodic",
		Feed:            content.Feed{URL: "https://example.org/other/feed.xml"},
		Episodes:        []content.Episode{episode("pilot", "Other pilot", pilot.PublishedAt)},
	}
	other.Episodes[0].GUID = &content.GUID{Value: "urn:example:other"}

	media := "https://media.example.org/"
	return &content.Catalog{Profile: "production", Shows: []content.Show{show, other}},
		&inventory.Inventory{Assets: []inventory.Asset{
			asset("art", media+"show.png", "image/png", 10),
			asset("own", media+"finale.png", "image/png", 10),
			asset("finale", media+"finale.mp3", "audio/mpeg", 5368709123),
			asset("pilot", "http://old.example.org/get?ep=1&f=mp3", "audio/mpeg", 1000),
			asset("second", media+"second%20one.mp3", "audio/mpeg", 2000),
			asset("chapters", media+"finale.json", "application/json+chapters", 10),
			asset("http-chapters", "http://media.example.org/pilot.json", "application/json+chapters", 10),
			asset("srt", media+"finale.srt", "application/x-subrip", 10),
			asset("http-vtt", "http://media.example.org/finale.vtt", "text/vtt", 10),
			asset("html", media+"finale.html", "text/html", 10),
		}}
}
