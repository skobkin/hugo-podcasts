package feed

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

const (
	trailerURL = "https://media.example.org/teaser.mp3"
	avatarURL  = "https://media.example.org/ada.png"
)

// podcastLines keeps the elements of the podcast namespace.
func podcastLines(n node, parent string) []string {
	var out []string
	for _, line := range n.outline(parent) {
		if strings.HasPrefix(line, parent+"podcast:") {
			out = append(out, line)
		}
	}
	return out
}

func number(n int) *int { return &n }

// full has every field of the namespace, with characters that need escaping.
func full() Input {
	in := minimal()
	in.Catalog.People = map[string]content.Person{
		"ada":   {Name: "Ada <Example> & \"Co\"", URL: "https://example.org/ada?a=1&b=<2>", Avatar: "avatar"},
		"brook": {Name: "Brook Sample"},
	}
	in.Inventory.Assets = append(in.Inventory.Assets,
		asset("avatar", avatarURL, "image/png"), asset("teaser", trailerURL, "audio/mpeg"))
	credits := []content.Credit{
		{Person: "ada", Role: "Audio Editor", Group: "Audio Post-Production"},
		{Person: "brook", Role: `A <"B"> & 'C'`},
	}
	declaration := &content.LicenseTerms{Identifier: "My <Terms> & \"more\"", URL: "https://example.org/terms?a=1&b=2"}
	funding := []content.Funding{
		{URL: "https://example.org/give?a=1&b=2", Text: `Give <now> & "often"`},
		{URL: "https://example.net/join", Text: "Join"},
	}
	txt := []content.Txt{{Purpose: `a<&"b`, Value: `<v> & "w"`}, {Value: "00123"}}

	show := &in.Catalog.Shows[0]
	show.GUID = "01234567-89AB-5cde-8f01-23456789abcd"
	show.Medium = "podcast"
	show.Locked = &content.Locked{Value: "no", Owner: "feeds@example.org"}
	show.UpdateFrequency = `Sporadically <&"'>`
	show.Credits, show.Funding, show.Txt = credits, funding, txt
	show.License = &content.License{ID: "x", Declaration: declaration}
	show.Trailers = []content.Trailer{{
		Title: `Teaser <1> & "2"`, Audio: "teaser", Season: number(3),
		PublishedAt: time.Date(2024, 2, 1, 9, 0, 0, 0, time.FixedZone("", 3600)),
	}}

	e := &show.Episodes[0]
	e.GUID = &content.GUID{Value: "urn:example:a"}
	e.Season, e.SeasonName = number(2), `Second <&"'>`
	e.Episode, e.EpisodeDisplay = number(5), `5 <&"'>`
	e.Credits, e.Funding, e.Txt = credits, funding, txt
	e.License = show.License
	e.Discussion = &content.Discussion{
		Protocol: "activitypub", RootURI: "https://social.example.org/1?a=1&b=2", URL: "https://social.example.org/web",
	}
	return in
}

// creditLines and supportLines are what full has on its channel and item alike.
func creditLines(parent string) []string {
	return []string{
		parent + `podcast:person role="Audio Editor" group="Audio Post-Production" img="` + avatarURL + `" href="https://example.org/ada?a=1&b=<2>": "Ada <Example> & \"Co\""`,
		parent + `podcast:person role="A <\"B\"> & 'C'": "Brook Sample"`,
	}
}

func supportLines(parent string) []string {
	return []string{
		parent + `podcast:funding url="https://example.org/give?a=1&b=2": "Give <now> & \"often\""`,
		parent + `podcast:funding url="https://example.net/join": "Join"`,
		parent + `podcast:txt purpose="a<&\"b": "<v> & \"w\""`,
		parent + `podcast:txt: "00123"`,
	}
}

func TestNamespaceFullChannelAndItem(t *testing.T) {
	t.Parallel()
	const license = `podcast:license url="https://example.org/terms?a=1&b=2": "My <Terms> & \"more\""`
	channel := channelOf(t, full())
	equalLines(t, podcastLines(channel, ""), slices.Concat(
		[]string{
			`podcast:guid: "01234567-89AB-5cde-8f01-23456789abcd"`,
			`podcast:medium: "podcast"`,
			`podcast:locked owner="feeds@example.org": "no"`,
			`podcast:updateFrequency: "Sporadically <&\"'>"`,
		},
		creditLines(""),
		[]string{license},
		supportLines(""),
		[]string{`podcast:trailer url="` + trailerURL + `" pubdate="Thu, 01 Feb 2024 09:00:00 +0100" length="1234" type="audio/mpeg" season="3": "Teaser <1> & \"2\""`},
	))
	equalLines(t, channel.one(t, "item").outline("item/"), slices.Concat(
		[]string{
			`item/title: "Episode a"`,
			`item/link: "` + episodeURL + `"`,
			`item/guid isPermaLink="false": "urn:example:a"`,
			`item/pubDate: "Tue, 05 Mar 2024 07:08:09 +0000"`,
			`item/description: "<p>Notes</p>"`,
			`item/content:encoded: "<p>Notes</p>"`,
			`item/enclosure url="` + audioURL + `" length="1234" type="audio/mpeg"`,
			`item/itunes:episodeType: "full"`,
			`item/itunes:season: "2"`,
			`item/itunes:episode: "5"`,
			`item/podcast:season name="Second <&\"'>": "2"`,
			`item/podcast:episode display="5 <&\"'>": "5"`,
		},
		creditLines("item/"),
		// The channel names the license, so the item does not.
		supportLines("item/"),
		[]string{`item/podcast:socialInteract protocol="activitypub" uri="https://social.example.org/1?a=1&b=2"`},
	))
}

func TestNamespaceAbsent(t *testing.T) {
	t.Parallel()
	in := minimal()
	// A discussion without a protocol is for pages only.
	in.Catalog.Shows[0].Episodes[0].Discussion = &content.Discussion{RootURI: "https://social.example.org/1"}
	in.Catalog.Shows[0].License = &content.License{ID: "x", Name: "X"}
	channel := channelOf(t, in)
	got := append(podcastLines(channel, ""), podcastLines(channel.one(t, "item"), "item/")...)
	equalLines(t, got, nil)
}

func TestNamespaceNumbers(t *testing.T) {
	t.Parallel()
	in := minimal()
	e := &in.Catalog.Shows[0].Episodes[0]
	e.Season, e.Episode = number(2), number(17)
	addEpisode(&in, "b", "https://media.example.org/b.mp3")
	items := channelOf(t, in).all("item")
	numbers := func(n node) []string {
		var out []string
		for _, line := range n.outline("") {
			if strings.Contains(line, "season") || strings.Contains(line, "episode:") {
				out = append(out, line)
			}
		}
		return out
	}
	equalLines(t, numbers(items[0]), []string{
		`itunes:season: "2"`, `itunes:episode: "17"`, `podcast:season: "2"`, `podcast:episode: "17"`,
	})
	equalLines(t, numbers(items[1]), nil)
}

func TestPersonsAndNames(t *testing.T) {
	t.Parallel()
	in := minimal()
	in.Catalog.People = map[string]content.Person{
		"ada":  {Name: "Ada", Names: map[string]string{"ru": "Ада", "en": "Ada E."}},
		"ada2": {Name: "Ada", Names: map[string]string{"de": "Adele"}},
	}
	credits := []content.Credit{
		{Person: "ada2", Role: "Host"}, {Person: "ada", Role: "Host"}, {Person: "ada", Role: "Guest"},
		// The same to a reader of the feed, who assumes the group "cast".
		{Person: "ada", Role: "Host", Group: "Cast"}, {Person: "ada", Role: "host", Group: "cast"}, {Person: "ada", Role: "host"},
		// The explicit group is first.
		{Person: "ada", Role: "Narrator", Group: "CAST"}, {Person: "ada", Role: "narrator"},
		// Another group.
		{Person: "ada", Role: "Host", Group: "Writing"}, {Person: "ada", Role: "Host", Group: "writing"},
	}
	show := &in.Catalog.Shows[0]
	show.Credits, show.Episodes[0].Credits = credits, credits
	e := &show.Episodes[0]
	e.PrimaryLanguage = "ru"
	e.Pages["ru"] = e.Pages["en"]
	in.Texts["ru:/@show/episodes/a"] = Text{}
	channel := channelOf(t, in)
	equalLines(t, podcastLines(channel, ""), []string{
		`podcast:person role="Host": "Ada"`,
		`podcast:person role="Host": "Ada E."`,
		`podcast:person role="Guest": "Ada E."`,
		`podcast:person role="Narrator" group="CAST": "Ada E."`,
		`podcast:person role="Host" group="Writing": "Ada E."`,
	})
	equalLines(t, podcastLines(channel.one(t, "item"), ""), []string{
		`podcast:person role="Host": "Ada"`,
		`podcast:person role="Host": "Ада"`,
		`podcast:person role="Guest": "Ада"`,
		`podcast:person role="Narrator" group="CAST": "Ада"`,
		`podcast:person role="Host" group="Writing": "Ада"`,
	})
}

func TestPersonAddresses(t *testing.T) {
	t.Parallel()
	const (
		profile = "http://example.net/private-profile"
		avatar  = "http://media.example.net/private-avatar.png"
	)
	for name, tc := range map[string]struct {
		mode     string
		serving  bool
		want     string // attributes after the role
		warnings []string
	}{
		"published": {inventory.Local, false, "", []string{"avatar", "url"}},
		"serving":   {inventory.Local, true, ` img="` + avatar + `"`, []string{"url"}},
		"s3":        {inventory.S3, true, "", []string{"avatar", "url"}},
	} {
		t.Run(name, func(t *testing.T) {
			in := minimal()
			in.Serving = tc.serving
			in.Catalog.People = map[string]content.Person{"ada": {Name: "Ada", URL: profile, Avatar: "avatar"}}
			a := asset("avatar", avatar, "image/png")
			a.Mode = tc.mode
			in.Inventory.Assets = append(in.Inventory.Assets, a)
			show := &in.Catalog.Shows[0]
			show.Credits = []content.Credit{{Person: "ada", Role: "Host"}, {Person: "ada", Role: "Guest"}}
			show.Episodes[0].Credits = show.Credits
			feeds, warnings, err := buildChecked(t, in)
			if err != nil {
				t.Fatal(err)
			}
			_, channel := parse(t, feeds["s"])
			equalLines(t, podcastLines(channel, ""), []string{
				`podcast:person role="Host"` + tc.want + `: "Ada"`,
				`podcast:person role="Guest"` + tc.want + `: "Ada"`,
			})
			if len(warnings) != len(tc.warnings) {
				t.Fatalf("warnings = %q, want one for each of %q", warnings, tc.warnings)
			}
			for i, field := range tc.warnings {
				if w := warnings[i]; !strings.Contains(w, `data/podcasts/people "ada": `+field+":") || strings.Contains(w, "private") {
					t.Errorf("warning = %q, want one about %s without the address", w, field)
				}
			}
		})
	}
}

// Trailers that refer to episodes add neither items nor identifiers.
func TestTrailersOfEpisodes(t *testing.T) {
	t.Parallel()
	in := minimal()
	ids := []string{"b", "c", "d"}
	for _, id := range ids {
		addEpisode(&in, id, "https://media.example.org/"+id+".mp3")
	}
	show := &in.Catalog.Shows[0]
	for i := range show.Episodes {
		show.Episodes[i].GUID = &content.GUID{Value: "urn:example:" + show.Episodes[i].ID}
	}
	guids := func() []string {
		var out []string
		for _, item := range channelOf(t, in).all("item") {
			out = append(out, item.one(t, "guid").Text)
		}
		return out
	}
	want := []string{"urn:example:a", "urn:example:b", "urn:example:c", "urn:example:d"}
	equalLines(t, guids(), want)
	for i, id := range ids {
		show.Episodes[i+1].EpisodeType = "trailer"
		show.Trailers = append(show.Trailers, content.Trailer{
			Title: "T " + id, Audio: id, PublishedAt: show.Episodes[i+1].PublishedAt,
		})
	}
	equalLines(t, guids(), want)
	var got []string
	for _, trailer := range channelOf(t, in).all("podcast:trailer") {
		url, _ := trailer.attr("url")
		got = append(got, trailer.Text+" "+url)
	}
	equalLines(t, got, []string{
		"T b https://media.example.org/b.mp3",
		"T c https://media.example.org/c.mp3",
		"T d https://media.example.org/d.mp3",
	})
}

func TestRepeatedTrailers(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		first, second *int
		repeated      bool
	}{
		"no season":         {nil, nil, true},
		"same season":       {number(1), number(1), true},
		"different seasons": {number(1), number(2), false},
		"one season":        {nil, number(1), false},
	} {
		t.Run(name, func(t *testing.T) {
			in := minimal()
			in.Catalog.Shows[0].Trailers = []content.Trailer{
				{Title: "One", Audio: "a", Season: tc.first},
				{Title: "Two", Audio: "a", Season: tc.second},
			}
			_, _, err := buildChecked(t, in)
			if tc.repeated {
				if err == nil || !strings.Contains(err.Error(), `show "s": podcast.trailers[1]: repeats`) {
					t.Errorf("Build: %v", err)
				}
			} else if err != nil {
				t.Errorf("Build: %v", err)
			}
		})
	}
}

func TestTrailerAddress(t *testing.T) {
	t.Parallel()
	const (
		public = "http://site.example.org/radio/media/teaser.mp3"
		legacy = "https://old.example.net/dl.php?file=teaser.mp3"
		plain  = "http://old.example.net/teaser.mp3"
	)
	for name, tc := range map[string]struct {
		mode, effective string
		serving         bool
		want            string // "" means an error
	}{
		"legacy":         {inventory.Local, legacy, false, legacy},
		"http":           {inventory.Local, plain, false, ""},
		"serving local":  {inventory.Local, legacy, true, public},
		"s3":             {inventory.S3, plain, false, ""},
		"serving, on s3": {inventory.S3, plain, true, ""},
	} {
		t.Run(name, func(t *testing.T) {
			in := minimal()
			in.Serving = tc.serving
			in.Inventory.Assets = append(in.Inventory.Assets, inventory.Asset{
				Ref: "teaser", Mode: tc.mode, PublicURL: public, LegacyURL: tc.effective, EffectiveURL: tc.effective,
				MIMEType: "audio/mpeg", Size: 99,
			})
			in.Catalog.Shows[0].Trailers = []content.Trailer{{Title: "T", Audio: "teaser"}}
			feeds, _, err := buildChecked(t, in)
			if tc.want == "" {
				if err == nil || !strings.Contains(err.Error(), `show "s": podcast.trailers[0]:`) || !strings.Contains(err.Error(), "https") {
					t.Errorf("Build: %v", err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			_, channel := parse(t, feeds["s"])
			if url, _ := channel.one(t, "podcast:trailer").attr("url"); url != tc.want {
				t.Errorf("url = %q, want %q", url, tc.want)
			}
		})
	}
}

func TestLicensePlacement(t *testing.T) {
	t.Parallel()
	declared := func(identifier, url string) *content.License {
		return &content.License{ID: "x", Declaration: &content.LicenseTerms{Identifier: identifier, URL: url}}
	}
	const shared = `podcast:license: "cc-by-4.0"`
	undeclared := &content.License{ID: "y", Name: "Y"}
	for name, tc := range map[string]struct {
		show    *content.License
		second  *content.License // of episode "b"; "a" has the shared license
		channel []string
		a, b    []string
	}{
		"all the same": {declared("cc-by-4.0", ""), declared("cc-by-4.0", ""), []string{shared}, nil, nil},
		"opted out":    {declared("cc-by-4.0", ""), nil, nil, []string{shared}, nil},
		"another": {declared("cc-by-4.0", ""), declared("arr", ""), nil,
			[]string{shared}, []string{`podcast:license: "arr"`}},
		"another address": {declared("cc-by-4.0", ""), declared("cc-by-4.0", "https://example.org/l"), nil,
			[]string{shared}, []string{`podcast:license url="https://example.org/l": "cc-by-4.0"`}},
		"undeclared": {declared("cc-by-4.0", ""), undeclared, nil, []string{shared}, nil},
		"terms": {declared("cc-by-4.0", ""), declared("terms", "https://example.org/t"), nil,
			[]string{shared}, []string{`podcast:license url="https://example.org/t": "terms"`}},
		"show without":    {nil, declared("cc-by-4.0", ""), nil, []string{shared}, []string{shared}},
		"show undeclared": {undeclared, declared("cc-by-4.0", ""), nil, []string{shared}, []string{shared}},
	} {
		t.Run(name, func(t *testing.T) {
			in := minimal()
			addEpisode(&in, "b", "https://media.example.org/b.mp3")
			show := &in.Catalog.Shows[0]
			show.License = tc.show
			show.Episodes[0].License = declared("cc-by-4.0", "")
			show.Episodes[1].License = tc.second
			channel := channelOf(t, in)
			equalLines(t, podcastLines(channel, ""), tc.channel)
			items := channel.all("item")
			equalLines(t, podcastLines(items[0], ""), tc.a)
			equalLines(t, podcastLines(items[1], ""), tc.b)
		})
	}
	t.Run("no episodes", func(t *testing.T) {
		in := minimal()
		in.Catalog.Shows[0].License = declared("cc-by-4.0", "")
		in.Catalog.Shows[0].Episodes = []content.Episode{}
		equalLines(t, podcastLines(channelOf(t, in), ""), []string{shared})
	})
}

func TestTxtUnchanged(t *testing.T) {
	t.Parallel()
	const value = "  00123\t\n two\r\nlines  "
	in := minimal()
	show := &in.Catalog.Shows[0]
	show.Txt = []content.Txt{{Value: value, Purpose: " a\tb\nc "}}
	show.Episodes[0].Txt = show.Txt
	channel := channelOf(t, in)
	for _, n := range []node{channel, channel.one(t, "item")} {
		txt := n.one(t, "podcast:txt")
		if purpose, _ := txt.attr("purpose"); txt.Text != value || purpose != " a\tb\nc " {
			t.Errorf("txt = %q, purpose %q", txt.Text, purpose)
		}
	}
}

func TestIsGeneratedAcrossVersions(t *testing.T) {
	t.Parallel()
	const (
		declaration = `<?xml version="1.0" encoding="UTF-8"?>` + "\n"
		old         = declaration + `<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
`
		complete = old + `    <title>Show</title>
    <link>https://example.org/show/</link>
    <description><![CDATA[<p>About</p>]]></description>
    <language>en-GB</language>
    <atom:link rel="self" href="https://example.org/show/feed.xml" type="application/rss+xml"></atom:link>
    <itunes:type>episodic</itunes:type>
    <item>
      <title>Episode</title>
      <guid isPermaLink="false">urn:example:a</guid>
      <enclosure url="https://media.example.org/a.mp3" length="1234" type="audio/mpeg"></enclosure>
    </item>
  </channel>
</rss>
`
		itunes  = ` xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"`
		podcast = ` xmlns:podcast="https://podcastindex.org/namespace/1.0"`
		body    = ">\n  <channel>\n    <title>Other</title>\n  </channel>\n</rss>\n"
	)
	for name, tc := range map[string]struct {
		feed string
		want bool
	}{
		"old":             {complete, true},
		"old, short":      {old + "  </channel>\n</rss>\n", true},
		"new":             {string(build(t, full())), true},
		"other order":     {declaration + `<rss version="2.0"` + podcast + itunes + body, false},
		"podcast first":   {declaration + `<rss xmlns:podcast="https://podcastindex.org/namespace/1.0" version="2.0"` + itunes + body, false},
		"comment first":   {declaration + "<!-- template -->\n" + complete[len(declaration):], false},
		"no line of its":  {declaration + `<rss version="2.0"` + itunes + body, false},
		"cut off channel": {old[:len(old)-2], false},
	} {
		if got, err := IsGenerated(strings.NewReader(tc.feed)); got != tc.want || err != nil {
			t.Errorf("%s: %v, %v; want %v", name, got, err, tc.want)
		}
	}
}

func TestNamespaceSameBytes(t *testing.T) {
	t.Parallel()
	in := full()
	if first, second := build(t, in), build(t, in); !bytes.Equal(first, second) {
		t.Errorf("two runs differ:\n%s\n%s", first, second)
	}
}

// The podcast namespace takes 0 for a season and an episode. Apple asks for a
// non-zero integer, so the iTunes tags leave it out.
func TestZeroNumbers(t *testing.T) {
	t.Parallel()
	in := minimal()
	show := &in.Catalog.Shows[0]
	show.Episodes[0].Season, show.Episodes[0].Episode = number(0), number(0)
	show.Trailers = []content.Trailer{{Title: "Soon", Audio: "a", Season: number(0)}}
	channel := channelOf(t, in)
	item := channel.one(t, "item")
	for _, name := range []string{"itunes:season", "itunes:episode"} {
		if found := item.all(name); len(found) != 0 {
			t.Errorf("%s = %q, want none", name, found[0].Text)
		}
	}
	for _, name := range []string{"podcast:season", "podcast:episode"} {
		if got := item.one(t, name).Text; got != "0" {
			t.Errorf("%s = %q, want 0", name, got)
		}
	}
	if got, ok := channel.one(t, "podcast:trailer").attr("season"); !ok || got != "0" {
		t.Errorf("trailer season = %q, %t", got, ok)
	}
}
