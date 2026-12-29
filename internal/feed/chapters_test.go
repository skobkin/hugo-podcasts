package feed

import (
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

const (
	chaptersURL = "https://media.example.org/a.chapters.json"
	subsURL     = "https://media.example.org/a.de.srt"
	jsonURL     = "https://media.example.org/a.en.json"
)

// tracked is minimal with a chapters file and two transcripts.
func tracked() Input {
	in := minimal()
	in.Inventory.Assets = append(in.Inventory.Assets,
		asset("chapters", chaptersURL, "application/json+chapters"),
		asset("subs", subsURL, "application/x-subrip"),
		asset("json", jsonURL, "application/json"))
	e := &in.Catalog.Shows[0].Episodes[0]
	e.Chapters = "chapters"
	e.Transcripts = []content.Transcript{
		{Asset: "subs", Language: "de", Format: "srt", Rel: "captions"},
		{Asset: "json", Language: "en-GB", Format: "json"},
	}
	return in
}

// The feed of an episode without chapters and transcripts has not changed.
func TestWithoutTracksSameBytes(t *testing.T) {
	t.Parallel()
	const want = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:podcast="https://podcastindex.org/namespace/1.0">
  <channel>
    <title>Show</title>
    <link>https://site.example.org/radio/@show/</link>
    <description><![CDATA[<p>About</p>]]></description>
    <language>en-GB</language>
    <atom:link rel="self" href="https://site.example.org/radio/@show/feed.xml" type="application/rss+xml"></atom:link>
    <itunes:type>episodic</itunes:type>
    <item>
      <title>Episode a</title>
      <link>https://site.example.org/radio/@show/episodes/a/</link>
      <pubDate>Tue, 05 Mar 2024 07:08:09 +0000</pubDate>
      <description><![CDATA[<p>Notes</p>]]></description>
      <content:encoded><![CDATA[<p>Notes</p>]]></content:encoded>
      <enclosure url="https://media.example.org/a.mp3" length="1234" type="audio/mpeg"></enclosure>
      <itunes:episodeType>full</itunes:episodeType>
    </item>
  </channel>
</rss>
`
	in := minimal()
	for _, mode := range []string{"", "off", "manual", "auto"} {
		in.Catalog.Shows[0].Episodes[0].InlineChapters = mode
		if got := string(build(t, in)); got != want {
			t.Errorf("%q: got:\n%s", mode, got)
		}
	}
}

func TestTrackTags(t *testing.T) {
	t.Parallel()
	in := tracked()
	channel := channelOf(t, in)
	equalLines(t, podcastLines(channel, ""), nil)
	equalLines(t, podcastLines(channel.one(t, "item"), ""), []string{
		`podcast:chapters url="` + chaptersURL + `" type="application/json+chapters"`,
		`podcast:transcript url="` + subsURL + `" type="application/x-subrip" language="de" rel="captions"`,
		`podcast:transcript url="` + jsonURL + `" type="application/json" language="en-GB"`,
	})
}

// The tags follow the other elements of the namespace.
func TestTrackTagsOrder(t *testing.T) {
	t.Parallel()
	in := tracked()
	in.Catalog.Shows[0].Episodes[0].Discussion = &content.Discussion{Protocol: "activitypub", RootURI: "https://social.example.org/1"}
	equalLines(t, podcastLines(itemOf(t, in), ""), []string{
		`podcast:socialInteract protocol="activitypub" uri="https://social.example.org/1"`,
		`podcast:chapters url="` + chaptersURL + `" type="application/json+chapters"`,
		`podcast:transcript url="` + subsURL + `" type="application/x-subrip" language="de" rel="captions"`,
		`podcast:transcript url="` + jsonURL + `" type="application/json" language="en-GB"`,
	})
}

func TestTrackAddresses(t *testing.T) {
	t.Parallel()
	const (
		public = "http://site.example.org/radio/media/private.srt"
		legacy = "https://old.example.net/dl.php?file=a%2Bb.srt&v=2"
		plain  = "http://old.example.net/private.srt"
	)
	warnings := []string{
		`episode "a" of show "s": podcast.chapters: does not use https, which the podcast namespace requires, so podcast:chapters leaves it out`,
		`episode "a" of show "s": podcast.transcripts[1]: does not use https, which the podcast namespace requires, so podcast:transcript leaves it out`,
	}
	for name, tc := range map[string]struct {
		mode, effective string
		serving         bool
		want            string // "" means that the tags are left out
	}{
		"legacy":         {inventory.Local, legacy, false, legacy},
		"s3":             {inventory.S3, legacy, false, legacy},
		"http":           {inventory.Local, plain, false, ""},
		"serving local":  {inventory.Local, legacy, true, public},
		"serving, on s3": {inventory.S3, plain, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			in := tracked()
			in.Serving = tc.serving
			for _, ref := range []string{"old-chapters", "old-subs"} {
				in.Inventory.Assets = append(in.Inventory.Assets, inventory.Asset{
					Ref: ref, Mode: tc.mode, PublicURL: public, LegacyURL: tc.effective, EffectiveURL: tc.effective,
					MIMEType: "text/vtt",
				})
			}
			e := &in.Catalog.Shows[0].Episodes[0]
			e.Chapters = "old-chapters"
			e.Transcripts[1].Asset = "old-subs"
			feeds, got, err := buildChecked(t, in)
			if err != nil {
				t.Fatal(err)
			}
			_, channel := parse(t, feeds["s"])
			want := []string{`podcast:transcript url="` + subsURL + `" type="application/x-subrip" language="de" rel="captions"`}
			if tc.want != "" {
				equalLines(t, got, nil)
				want = []string{
					`podcast:chapters url="` + tc.want + `" type="text/vtt"`,
					want[0],
					`podcast:transcript url="` + tc.want + `" type="text/vtt" language="en-GB"`,
				}
			} else {
				equalLines(t, got, warnings)
			}
			equalLines(t, podcastLines(channel.one(t, "item"), ""), want)
		})
	}
}

// bodies returns description and content:encoded of the only item, which must
// be equal.
func bodies(t *testing.T, in Input) string {
	t.Helper()
	item := itemOf(t, in)
	description, encoded := item.one(t, "description").Text, item.one(t, "content:encoded").Text
	if description != encoded {
		t.Errorf("description = %q, content:encoded = %q", description, encoded)
	}
	return description
}

func TestInlineChapters(t *testing.T) {
	t.Parallel()
	chapters := []tracks.Chapter{
		{Start: 0, Title: "Intro"},
		{Start: 59.999, Title: "Floor"},
		{Start: 100, Title: "Hidden", Hidden: true},
		{Start: 211.3},
		{Start: 211.9, Title: " \u200b\t "},
		{Start: 3600, Title: "  <b>Bold</b> &\r\n\t ]]> \"q\"  "},
		{Start: 360000.5, Title: "Late"},
	}
	const list = "<p>00:00:00 Intro<br>\n" +
		"00:00:59 Floor<br>\n" +
		"00:03:31 #3<br>\n" +
		"00:03:31 #4<br>\n" +
		"01:00:00 &lt;b&gt;Bold&lt;/b&gt; &amp; ]]&gt; &#34;q&#34;<br>\n" +
		"100:00:00 Late</p>"
	hidden := []tracks.Chapter{{Start: 1, Title: "Hidden", Hidden: true}}
	for name, tc := range map[string]struct {
		mode, html, description string
		chapters                []tracks.Chapter
		want                    string // "" means no body
	}{
		"auto":                {"auto", "<p>Notes</p>", "", chapters, "<p>Notes</p>\n" + list},
		"auto, empty":         {"auto", "", "", chapters, list},
		"auto, description":   {"auto", "", "A <plain> one", chapters, "A &lt;plain&gt; one\n" + list},
		"auto, only hidden":   {"auto", "<p>Notes</p>", "", hidden, "<p>Notes</p>"},
		"auto, hidden, empty": {"auto", "", "", hidden, ""},
		"auto, no chapters":   {"auto", "<p>Notes</p>", "", nil, "<p>Notes</p>"},
		"manual":              {"manual", "<p>Notes</p>", "", chapters, "<p>Notes</p>"},
		"manual, empty":       {"manual", "", "", chapters, ""},
		"manual, no chapters": {"manual", "<p>Notes</p>", "", nil, "<p>Notes</p>"},
		"off":                 {"off", "<p>Notes</p>", "", chapters, "<p>Notes</p>"},
		"off, empty":          {"off", "", "", chapters, ""},
		"off, no chapters":    {"off", "<p>Notes</p>", "", nil, "<p>Notes</p>"},
	} {
		t.Run(name, func(t *testing.T) {
			in := tracked()
			in.Catalog.Shows[0].Episodes[0].InlineChapters = tc.mode
			in.Texts["en:/@show/episodes/a"] = Text{Owner: "page a", HTML: tc.html, Description: tc.description}
			in.Chapters = map[string][]tracks.Chapter{"chapters": tc.chapters}
			if tc.want == "" {
				item := itemOf(t, in)
				if len(item.all("description"))+len(item.all("content:encoded")) != 0 {
					t.Errorf("got a body: %q", item.outline(""))
				}
				return
			}
			if got := bodies(t, in); got != tc.want {
				t.Errorf("body = %q, want %q", got, tc.want)
			}
		})
	}
}

// The list does not depend on whether the namespace allows the chapters file.
func TestInlineChaptersWithoutTag(t *testing.T) {
	t.Parallel()
	in := tracked()
	in.Inventory.Assets[1].EffectiveURL = "http://media.example.org/a.chapters.json"
	in.Catalog.Shows[0].Episodes[0].InlineChapters = "auto"
	in.Chapters = map[string][]tracks.Chapter{"chapters": {{Start: 5, Title: "One"}}}
	if got, want := bodies(t, in), "<p>Notes</p>\n<p>00:00:05 One</p>"; got != want {
		t.Errorf("body = %q, want %q", got, want)
	}
	if got := itemOf(t, in).all("podcast:chapters"); len(got) != 0 {
		t.Errorf("podcast:chapters = %v", got)
	}
}
