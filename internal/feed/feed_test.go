package feed

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/feedcheck"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// The feeds are read back with types of their own, so that a mistake in the
// structure that writes them cannot hide itself. Namespaces are written out for
// the same reason: a reader knows a feed element by its URI, not by its prefix.
type node struct {
	XMLName xml.Name
	Attrs   []xml.Attr `xml:",any,attr"`
	Text    string     `xml:",chardata"`
	Nodes   []node     `xml:",any"`
}

var prefixes = map[string]string{
	"":                            "",
	"http://www.w3.org/2005/Atom": "atom:",
	"http://purl.org/rss/1.0/modules/content/":   "content:",
	"http://www.itunes.com/dtds/podcast-1.0.dtd": "itunes:",
	"https://podcastindex.org/namespace/1.0":     "podcast:",
}

func (n node) name() string {
	prefix, ok := prefixes[n.XMLName.Space]
	if !ok {
		prefix = "{" + n.XMLName.Space + "}"
	}
	return prefix + n.XMLName.Local
}

func (n node) all(name string) []node {
	var out []node
	for _, c := range n.Nodes {
		if c.name() == name {
			out = append(out, c)
		}
	}
	return out
}

func (n node) one(t *testing.T, name string) node {
	t.Helper()
	found := n.all(name)
	if len(found) != 1 {
		t.Fatalf("%d elements %s in %s, want one", len(found), name, n.name())
	}
	return found[0]
}

func (n node) attr(name string) (string, bool) {
	for _, a := range n.Attrs {
		if a.Name.Space == "" && a.Name.Local == name {
			return a.Value, true
		}
	}
	return "", false
}

// outline lists the elements below n, one line each, without the items. Comparing
// it with a literal also shows that nothing else, not even empty, is there.
func (n node) outline(parent string) []string {
	var out []string
	for _, c := range n.Nodes {
		if c.name() == "item" && parent == "" {
			continue
		}
		line := parent + c.name()
		for _, a := range c.Attrs {
			line += fmt.Sprintf(" %s=%q", a.Name.Local, a.Value)
		}
		if len(c.Nodes) == 0 && (c.Text != "" || len(c.Attrs) == 0) {
			line += fmt.Sprintf(": %q", c.Text)
		}
		out = append(out, line)
		out = append(out, c.outline(parent+c.name()+"/")...)
	}
	return out
}

func equalLines(t *testing.T, got, want []string) {
	t.Helper()
	if !slices.Equal(got, want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

const (
	audioURL   = "https://media.example.org/a.mp3"
	artworkURL = "https://media.example.org/show.png"
	episodeURL = siteBase + "@show/episodes/a/"
	showURL    = siteBase + "@show/"
)

func asset(ref, address, mimeType string) inventory.Asset {
	return inventory.Asset{
		Ref: ref, Mode: inventory.Local, PublicURL: address, EffectiveURL: address,
		MIMEType: mimeType, Size: 1234,
	}
}

// minimal is a show "s" with an episode "a" and nothing optional.
func minimal() Input {
	return Input{
		Catalog: &content.Catalog{
			Profile: "production",
			BaseURL: siteBase,
			Shows: []content.Show{{
				ID:              "s",
				PrimaryLanguage: "en",
				Pages:           map[string]content.Page{"en": {Path: "/@show", URL: showURL, Title: "Show"}},
				FeedLanguage:    "en-GB",
				ShowType:        "episodic",
				Feed:            content.Feed{URL: showURL + "feed.xml"},
				Episodes:        []content.Episode{episode("a")},
			}},
		},
		Inventory: &inventory.Inventory{Assets: []inventory.Asset{asset("a", audioURL, "audio/mpeg")}},
		Texts: map[string]Text{
			"en:/@show":            {Owner: "show page", HTML: "<p>About</p>"},
			"en:/@show/episodes/a": {Owner: "page a", HTML: "<p>Notes</p>"},
		},
	}
}

// episode refers to the asset and the page that are named after its ID.
func episode(id string) content.Episode {
	return content.Episode{
		ID:              id,
		PrimaryLanguage: "en",
		Pages: map[string]content.Page{"en": {
			Path: "/@show/episodes/" + id, URL: siteBase + "@show/episodes/" + id + "/", Title: "Episode " + id,
		}},
		PublishedAt: time.Date(2024, 3, 5, 7, 8, 9, 0, time.UTC),
		EpisodeType: "full",
		Audio:       id,
	}
}

// addEpisode appends an episode with its audio file and text.
func addEpisode(in *Input, id, address string) {
	show := &in.Catalog.Shows[0]
	show.Episodes = append(show.Episodes, episode(id))
	in.Inventory.Assets = append(in.Inventory.Assets, asset(id, address, "audio/mpeg"))
	in.Texts["en:/@show/episodes/"+id] = Text{Owner: "page " + id, HTML: "<p>" + id + "</p>"}
}

// buildChecked is Build, and every feed that it returns must also pass the check
// that shares no code with it. The check knows nothing of the development server.
// Most inputs here have no GUIDs, which a real production build refuses, so that
// report is left out.
func buildChecked(t *testing.T, in Input) (map[string][]byte, content.Problems, error) {
	t.Helper()
	feeds, warnings, err := Build(in)
	if err != nil || in.Serving {
		return feeds, warnings, err
	}
	checker := feedcheck.New(in.Catalog, in.Inventory)
	for i := range in.Catalog.Shows {
		show := &in.Catalog.Shows[i]
		problems := slices.DeleteFunc(checker.Check(show, feeds[show.ID]), func(p string) bool {
			return strings.HasSuffix(p, ": podcast.guid: is missing in the catalog, and a production feed needs it")
		})
		if len(problems) > 0 {
			t.Errorf("feedcheck:\n%v", problems)
		}
	}
	return feeds, warnings, err
}

func build(t *testing.T, in Input) []byte {
	t.Helper()
	feeds, _, err := buildChecked(t, in)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	return feeds["s"]
}

func parse(t *testing.T, feed []byte) (root, channel node) {
	t.Helper()
	if err := xml.Unmarshal(feed, &root); err != nil {
		t.Fatalf("the feed is not well-formed: %v\n%s", err, feed)
	}
	if root.XMLName != (xml.Name{Local: "rss"}) {
		t.Fatalf("root element = %v", root.XMLName)
	}
	return root, root.one(t, "channel")
}

func channelOf(t *testing.T, in Input) node {
	t.Helper()
	_, channel := parse(t, build(t, in))
	return channel
}

func itemOf(t *testing.T, in Input) node {
	t.Helper()
	return channelOf(t, in).one(t, "item")
}

func TestFullChannel(t *testing.T) {
	t.Parallel()
	for _, explicit := range []bool{true, false} {
		in := minimal()
		show := &in.Catalog.Shows[0]
		show.Copyright = "© 2024 Example & Co"
		show.Author = "Ada <Example>"
		show.Owner = &content.Owner{Name: "Brook Sample", Email: "feeds@example.org"}
		show.Artwork = "art"
		show.Episodes[0].Artwork = "art" // as the catalog inherits it
		show.ShowType = "serial"
		show.Explicit = &explicit
		show.Categories = []content.Category{
			{Name: "Society & Culture", Subcategories: []string{"Documentary", "Places & Travel"}},
			{Name: "Technology"},
		}
		in.Inventory.Assets = append(in.Inventory.Assets, asset("art", artworkURL, "image/png"))

		root, channel := parse(t, build(t, in))
		if version, _ := root.attr("version"); version != "2.0" {
			t.Errorf("version = %q", version)
		}
		declared := map[string]string{}
		for _, a := range root.Attrs {
			if a.Name.Space == "xmlns" {
				declared[a.Name.Local] = a.Value
			}
		}
		if want := "map[atom:http://www.w3.org/2005/Atom content:http://purl.org/rss/1.0/modules/content/ itunes:http://www.itunes.com/dtds/podcast-1.0.dtd podcast:https://podcastindex.org/namespace/1.0]"; fmt.Sprint(declared) != want {
			t.Errorf("namespaces = %v, want %s", declared, want)
		}
		equalLines(t, channel.outline(""), []string{
			`title: "Show"`,
			`link: "` + showURL + `"`,
			`description: "<p>About</p>"`,
			`language: "en-GB"`,
			`copyright: "© 2024 Example & Co"`,
			`atom:link rel="self" href="` + showURL + `feed.xml" type="application/rss+xml"`,
			`image`,
			`image/url: "` + artworkURL + `"`,
			`image/title: "Show"`,
			`image/link: "` + showURL + `"`,
			`itunes:author: "Ada <Example>"`,
			`itunes:owner`,
			`itunes:owner/itunes:name: "Brook Sample"`,
			`itunes:owner/itunes:email: "feeds@example.org"`,
			`itunes:image href="` + artworkURL + `"`,
			`itunes:type: "serial"`,
			`itunes:category text="Society & Culture"`,
			`itunes:category/itunes:category text="Documentary"`,
			`itunes:category/itunes:category text="Places & Travel"`,
			`itunes:category text="Technology"`,
			`category: "Society & Culture"`,
			`category: "Documentary"`,
			`category: "Places & Travel"`,
			`category: "Technology"`,
			`itunes:explicit: "` + fmt.Sprint(explicit) + `"`,
		})
	}
}

// The standard elements name each category once. The hierarchy keeps every
// category as it is declared.
func TestCategories(t *testing.T) {
	t.Parallel()
	in := minimal()
	in.Catalog.Shows[0].Categories = []content.Category{
		{Name: "Technology"},
		{Name: "Leisure", Subcategories: []string{"Games", "<Crafts> & \"Hobbies\"", "Games"}},
		{Name: "Education", Subcategories: []string{"How To", "Technology"}},
		{Name: "Games"},
		{Name: "Leisure", Subcategories: []string{"Hobbies"}},
		{Name: "technology"},
	}
	var got []string
	for _, line := range channelOf(t, in).outline("") {
		if strings.Contains(line, "category") {
			got = append(got, line)
		}
	}
	equalLines(t, got, []string{
		`itunes:category text="Technology"`,
		`itunes:category text="Leisure"`,
		`itunes:category/itunes:category text="Games"`,
		`itunes:category/itunes:category text="<Crafts> & \"Hobbies\""`,
		`itunes:category/itunes:category text="Games"`,
		`itunes:category text="Education"`,
		`itunes:category/itunes:category text="How To"`,
		`itunes:category/itunes:category text="Technology"`,
		`itunes:category text="Games"`,
		`itunes:category text="Leisure"`,
		`itunes:category/itunes:category text="Hobbies"`,
		`itunes:category text="technology"`,
		`category: "Technology"`,
		`category: "Leisure"`,
		`category: "Games"`,
		`category: "<Crafts> & \"Hobbies\""`,
		`category: "Education"`,
		`category: "How To"`,
		`category: "Hobbies"`,
		`category: "technology"`,
	})
}

func TestMinimalChannelAndItem(t *testing.T) {
	t.Parallel()
	channel := channelOf(t, minimal())
	equalLines(t, channel.outline(""), []string{
		`title: "Show"`,
		`link: "` + showURL + `"`,
		`description: "<p>About</p>"`,
		`language: "en-GB"`,
		`atom:link rel="self" href="` + showURL + `feed.xml" type="application/rss+xml"`,
		`itunes:type: "episodic"`,
	})
	equalLines(t, channel.one(t, "item").outline("item/"), []string{
		`item/title: "Episode a"`,
		`item/link: "` + episodeURL + `"`,
		`item/pubDate: "Tue, 05 Mar 2024 07:08:09 +0000"`,
		`item/description: "<p>Notes</p>"`,
		`item/content:encoded: "<p>Notes</p>"`,
		`item/enclosure url="` + audioURL + `" length="1234" type="audio/mpeg"`,
		`item/itunes:episodeType: "full"`,
	})

	// An owner needs no address.
	in := minimal()
	in.Catalog.Shows[0].Owner = &content.Owner{Name: "Brook Sample"}
	owner := channelOf(t, in).one(t, "itunes:owner")
	equalLines(t, owner.outline(""), []string{`itunes:name: "Brook Sample"`})
}

func TestItemNumbers(t *testing.T) {
	t.Parallel()
	in := minimal()
	season, number, duration, explicit := 2, 17, 3723, false
	e := &in.Catalog.Shows[0].Episodes[0]
	e.EpisodeType, e.Season, e.Episode, e.Duration = "bonus", &season, &number, &duration
	// The feed states what is in effect, which may come from the show.
	e.EffectiveExplicit = &explicit
	item := itemOf(t, in)
	for name, want := range map[string]string{
		"itunes:episodeType": "bonus", "itunes:season": "2", "itunes:episode": "17",
		"itunes:duration": "3723", "itunes:explicit": "false",
	} {
		if got := item.one(t, name).Text; got != want {
			t.Errorf("%s = %q, want %q", name, got, want)
		}
	}
}

func TestHubsAndPreview(t *testing.T) {
	t.Parallel()
	self := "self " + showURL + "feed.xml application/rss+xml"
	for _, profile := range []string{"production", "preview"} {
		for _, hubs := range [][]string{
			nil,
			{"https://hub.example.org/"},
			{"https://z.example.net/hub?a=1&b=2", "https://a.example.org/", "https://m.example.com/"},
		} {
			in := minimal()
			in.Catalog.Profile = profile
			in.Catalog.Shows[0].Feed.Hubs = hubs
			channel := channelOf(t, in)
			var got []string
			for _, l := range channel.all("atom:link") {
				rel, _ := l.attr("rel")
				href, _ := l.attr("href")
				kind, _ := l.attr("type")
				got = append(got, strings.TrimSpace(rel+" "+href+" "+kind))
			}
			want := []string{self}
			block := 0
			if profile == "preview" {
				block = 1
			} else {
				for _, hub := range hubs {
					want = append(want, "hub "+hub)
				}
			}
			equalLines(t, got, want)
			blocks := channel.all("itunes:block")
			if len(blocks) != block || block == 1 && blocks[0].Text != "Yes" {
				t.Errorf("%s: itunes:block = %+v", profile, blocks)
			}
		}
	}
}

func TestItemOrder(t *testing.T) {
	t.Parallel()
	in := minimal()
	addEpisode(&in, "c", "https://media.example.org/c.mp3")
	addEpisode(&in, "b", "https://media.example.org/b.mp3")
	// The catalog is already ordered; neither dates nor IDs may reorder it.
	// This one is not, on purpose, so the feed does not pass feedcheck.
	in.Catalog.Shows[0].Episodes[1].PublishedAt = time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	feeds, _, err := Build(in)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	_, channel := parse(t, feeds["s"])
	var got []string
	for _, item := range channel.all("item") {
		got = append(got, item.one(t, "title").Text)
	}
	equalLines(t, got, []string{"Episode a", "Episode c", "Episode b"})
}

func TestPubDate(t *testing.T) {
	t.Parallel()
	for offset, want := range map[int]string{
		3600:             "Sun, 31 Dec 2023 23:30:00 +0100",
		0:                "Sun, 31 Dec 2023 23:30:00 +0000",
		-(3*3600 + 1800): "Sun, 31 Dec 2023 23:30:00 -0330",
	} {
		in := minimal()
		published := time.Date(2023, 12, 31, 23, 30, 0, 0, time.FixedZone("", offset))
		in.Catalog.Shows[0].Episodes[0].PublishedAt = published
		got := itemOf(t, in).one(t, "pubDate").Text
		if got != want {
			t.Errorf("offset %d: pubDate = %q, want %q", offset, got, want)
		}
		if parsed, err := time.Parse(time.RFC1123Z, got); err != nil || !parsed.Equal(published) {
			t.Errorf("offset %d: %q reads as %v, %v; want %v", offset, got, parsed, err, published)
		}
	}
}

func TestItemGUID(t *testing.T) {
	t.Parallel()
	yes, no := true, false
	const messy = "urn:example:<a>&amp;\"b\"'  c\td ]]>"
	for name, tc := range map[string]struct {
		value string
		flag  *bool
		want  string // of the attribute, or "absent"
	}{
		"special characters": {messy, &no, "false"},
		"given true":         {"https://old.example.net/?p=1&q=%7e", &yes, "true"},
		"given false":        {"https://old.example.net/?p=2", &no, "false"},
		"omitted, URL":       {"http://old.example.net/?p=3", nil, "absent"},
		"omitted, opaque":    {"episode 4", nil, "false"}, // RSS would assume true
		"omitted, no host":   {"https://?p=5", nil, "false"},
		"omitted, percent":   {"http://old.example.net/100%", nil, "absent"},
	} {
		t.Run(name, func(t *testing.T) {
			in := minimal()
			in.Catalog.Shows[0].Episodes[0].GUID = &content.GUID{Value: tc.value, IsPermaLink: tc.flag}
			guid := itemOf(t, in).one(t, "guid")
			flag, ok := guid.attr("isPermaLink")
			if !ok {
				flag = "absent"
			}
			if guid.Text != tc.value || flag != tc.want {
				t.Errorf("guid = %q, isPermaLink %s; want %q, %s", guid.Text, flag, tc.value, tc.want)
			}
		})
	}
}

func TestPreviewWithoutGUID(t *testing.T) {
	t.Parallel()
	in := minimal()
	in.Catalog.Profile = "preview"
	if guids := itemOf(t, in).all("guid"); len(guids) != 0 {
		t.Errorf("an identifier was invented: %+v", guids)
	}
}

func TestEnclosure(t *testing.T) {
	t.Parallel()
	const (
		legacy = "https://old.example.net/dl.php?file=a%2Bb+c.mp3&x=%2f&y=1"
		public = "https://site.example.org/radio/media/a.mp3"
	)
	for name, tc := range map[string]struct {
		mode    string
		serving bool
		want    string
	}{
		"local":          {inventory.Local, false, legacy},
		"local, serving": {inventory.Local, true, public},
		"s3":             {inventory.S3, false, legacy},
		"s3, serving":    {inventory.S3, true, legacy},
	} {
		t.Run(name, func(t *testing.T) {
			in := minimal()
			in.Serving = tc.serving
			in.Inventory.Assets[0] = inventory.Asset{
				Ref: "a", Mode: tc.mode, PublicURL: public, LegacyURL: legacy, EffectiveURL: legacy,
				MIMEType: "audio/x-m4a", Size: 5368709123,
			}
			enclosure := itemOf(t, in).one(t, "enclosure")
			url, _ := enclosure.attr("url")
			length, _ := enclosure.attr("length")
			kind, _ := enclosure.attr("type")
			if url != tc.want || length != "5368709123" || kind != "audio/x-m4a" {
				t.Errorf("enclosure = %q %s %q, want %q", url, length, kind, tc.want)
			}
		})
	}
}

func TestItemArtwork(t *testing.T) {
	t.Parallel()
	in := minimal()
	in.Catalog.Shows[0].Artwork = "art"
	in.Catalog.Shows[0].Episodes[0].Artwork = "art"
	addEpisode(&in, "b", "https://media.example.org/b.mp3")
	in.Catalog.Shows[0].Episodes[1].Artwork = "own"
	in.Inventory.Assets = append(in.Inventory.Assets,
		asset("art", artworkURL, "image/png"), asset("own", "https://media.example.org/own.png", "image/png"))
	items := channelOf(t, in).all("item")
	if images := items[0].all("itunes:image"); len(images) != 0 {
		t.Errorf("the show's artwork is repeated: %+v", images)
	}
	if href, _ := items[1].one(t, "itunes:image").attr("href"); href != "https://media.example.org/own.png" {
		t.Errorf("own artwork = %q", href)
	}
}

func TestLongText(t *testing.T) {
	t.Parallel()
	// Feed readers must get the whole text, so it is longer than common limits.
	var list strings.Builder
	list.WriteString("<ul>\n")
	for i := range 300 {
		fmt.Fprintf(&list, "<li>%02d:%02d:00 — Тема “%d” ]]> &amp; \"quoted\" 'too'</li>\n", i/60, i%60, i)
	}
	list.WriteString("</ul>\n")
	source := list.String() + `<p><a href="https://example.net/?a=1&amp;b=2">out</a> <a href="../b/">next</a></p>`
	want := list.String() + `<p><a href="https://example.net/?a=1&amp;b=2">out</a> <a href="` + siteBase + `@show/episodes/b/">next</a></p>`
	if n := utf8.RuneCountInString(want); n <= 8000 {
		t.Fatalf("the text has only %d characters", n)
	}
	in := minimal()
	in.Texts["en:/@show/episodes/a"] = Text{HTML: source}
	item := itemOf(t, in)
	for _, name := range []string{"description", "content:encoded"} {
		if got := item.one(t, name).Text; got != want {
			t.Errorf("%s has %d bytes, want %d:\n%s", name, len(got), len(want), got)
		}
	}
}

func TestPrimaryLanguageOfAnEpisode(t *testing.T) {
	t.Parallel()
	in := minimal()
	e := &in.Catalog.Shows[0].Episodes[0]
	e.PrimaryLanguage = "ru"
	e.Pages["ru"] = content.Page{Path: "/@show/episodes/a", URL: siteBase + "ru/@show/episodes/a/", Title: "Выпуск"}
	in.Texts["ru:/@show/episodes/a"] = Text{HTML: `<a href="x">тут</a>`}
	item := itemOf(t, in)
	want := `<a href="` + siteBase + `ru/@show/episodes/a/x">тут</a>`
	if title, link, text := item.one(t, "title").Text, item.one(t, "link").Text, item.one(t, "content:encoded").Text; title != "Выпуск" || link != siteBase+"ru/@show/episodes/a/" || text != want {
		t.Errorf("item = %q %q %q", title, link, text)
	}
}

func TestTextFallbacks(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		text          Text
		channel, item string // "" means that the item has no text
	}{
		"description":  {Text{Description: " 1 < 2 & 3 "}, "1 &lt; 2 &amp; 3", "1 &lt; 2 &amp; 3"},
		"only comment": {Text{HTML: "<!-- raw HTML omitted -->\n", Description: "Plain"}, "Plain", "Plain"},
		"nothing":      {Text{}, "A &lt;b&gt; &amp; c", ""},
		"blank":        {Text{HTML: "<!-- x -->", Description: "  "}, "A &lt;b&gt; &amp; c", ""},
	} {
		t.Run(name, func(t *testing.T) {
			in := minimal()
			in.Catalog.Shows[0].Pages["en"] = content.Page{Path: "/@show", URL: showURL, Title: "A <b> & c"}
			in.Texts["en:/@show"] = tc.text
			in.Texts["en:/@show/episodes/a"] = tc.text
			channel := channelOf(t, in)
			if got := channel.one(t, "description").Text; got != tc.channel {
				t.Errorf("channel description = %q, want %q", got, tc.channel)
			}
			item := channel.one(t, "item")
			for _, element := range []string{"description", "content:encoded"} {
				found := item.all(element)
				if tc.item == "" && len(found) != 0 || tc.item != "" && (len(found) != 1 || found[0].Text != tc.item) {
					t.Errorf("item %s = %+v, want %q", element, found, tc.item)
				}
			}
		})
	}
}

func TestBuildErrors(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(*Input)
		want   []string // parts of one diagnostic
	}{
		"same audio reference": {func(in *Input) {
			addEpisode(in, "b", "https://media.example.org/b.mp3")
			in.Catalog.Shows[0].Episodes[1].Audio = "a"
		}, []string{`episode "b" of show "s"`, "podcast.audio", `episode "a"`}},
		"same address written differently": {func(in *Input) {
			in.Inventory.Assets[0] = asset("a", "https://media.example.org/x%2fy.mp3", "audio/mpeg")
			addEpisode(in, "b", "https://media.example.org/x%2Fy.mp3")
		}, []string{`episode "b" of show "s"`, "podcast.audio", `episode "a"`}},
		"control character": {func(in *Input) {
			in.Texts["en:/@show/episodes/a"] = Text{Owner: "page a", HTML: "<p>\v</p>"}
		}, []string{"page a", "content", "U+000B"}},
		// The address after it makes the list be written anew.
		"control character as a reference": {func(in *Input) {
			in.Texts["en:/@show/episodes/a"] = Text{Owner: "page a", HTML: `<img srcset="https://e.example/&#11; 1x, b.png 2x">`}
		}, []string{"page a", "content", "U+000B"}},
		"placeholder of Hugo": {func(in *Input) {
			in.Texts["en:/@show/episodes/a"] = Text{Owner: "page a", HTML: `<a href="__h_pp_l1_1_RelPermalink__e=">`}
		}, []string{"page a", "content", "resources.PostProcess"}},
		"placeholder of a deferred template": {func(in *Input) {
			in.Texts["en:/@show/episodes/a"] = Text{Owner: "page a", HTML: "<p>__hdeferred/1_2__d=</p>"}
		}, []string{"page a", "content", "templates.Defer"}},
		"missing text": {func(in *Input) {
			delete(in.Texts, "en:/@show/episodes/a")
		}, []string{"/@show/episodes/a", "text is missing"}},
	} {
		t.Run(name, func(t *testing.T) {
			in := minimal()
			tc.change(&in)
			feeds, _, err := buildChecked(t, in)
			if err == nil || feeds != nil {
				t.Fatalf("Build = %d feeds, %v; want only an error", len(feeds), err)
			}
			for line := range strings.SplitSeq(err.Error(), "\n") {
				if !slices.ContainsFunc(tc.want, func(p string) bool { return !strings.Contains(line, p) }) {
					return
				}
			}
			t.Errorf("no diagnostic contains all of %q:\n%v", tc.want, err)
		})
	}
}

func TestSameAudioInTwoShows(t *testing.T) {
	t.Parallel()
	in := minimal()
	other := in.Catalog.Shows[0]
	other.ID = "t"
	in.Catalog.Shows = append(in.Catalog.Shows, other)
	feeds, _, err := buildChecked(t, in)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{"s", "t"} {
		_, channel := parse(t, feeds[id])
		if url, _ := channel.one(t, "item").one(t, "enclosure").attr("url"); url != audioURL {
			t.Errorf("show %s: enclosure = %q", id, url)
		}
	}
}

func TestEmptyShow(t *testing.T) {
	t.Parallel()
	in := minimal()
	in.Catalog.Shows[0].Episodes = []content.Episode{}
	channel := channelOf(t, in)
	if items := channel.all("item"); len(items) != 0 {
		t.Errorf("items = %+v", items)
	}
	if got := channel.one(t, "title").Text; got != "Show" {
		t.Errorf("title = %q", got)
	}
}

func TestIsGenerated(t *testing.T) {
	t.Parallel()
	feed := string(build(t, minimal()))
	for name, tc := range map[string]struct {
		body string
		want bool
	}{
		"own feed":    {feed, true},
		"other order": {strings.Replace(feed, ` version="2.0"`, "", 1), false},
		"template":    {`<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel></channel></rss>`, false},
		"short":       {feed[:20], false},
		"empty":       {"", false},
	} {
		if got, err := IsGenerated(strings.NewReader(tc.body)); got != tc.want || err != nil {
			t.Errorf("%s: %v, %v", name, got, err)
		}
	}
}

func TestSameBytes(t *testing.T) {
	t.Parallel()
	in := minimal()
	addEpisode(&in, "b", "https://media.example.org/b.mp3")
	if first, second := build(t, in), build(t, in); !bytes.Equal(first, second) {
		t.Errorf("two runs differ:\n%s\n%s", first, second)
	}
}
