package build

import (
	"encoding/xml"
	"fmt"
	"os"
	"reflect"
	"slices"
	"strings"
	"testing"
	"unicode/utf8"
)

// Every expected value is written out, so that no production code computes it.

const feedBase = "https://site.example.org/radio/"

func guids(f rssFeed) []string {
	var out []string
	for _, i := range f.Channel.Items {
		if i.GUID == nil {
			out = append(out, "")
			continue
		}
		out = append(out, i.GUID.Value)
	}
	return out
}

func str(p *string) string {
	if p == nil {
		return "(absent)"
	}
	return *p
}

func selfLink(f rssFeed) string {
	for _, a := range f.Channel.Atom {
		if a.Rel == "self" {
			return a.Href
		}
	}
	return ""
}

func equal[T any](t *testing.T, what string, got, want T) {
	t.Helper()
	if !reflect.DeepEqual(got, want) {
		t.Errorf("%s:\ngot  %#v\nwant %#v", what, got, want)
	}
}

// episodePage writes an episode with its own GUID and audio file.
func (s *site) episodePage(name, id, date, extra, body string) {
	s.t.Helper()
	s.write("media/t/"+id+".mp3", "synthetic "+id)
	s.write(name, fmt.Sprintf("---\ntitle: %s\ntype: podcast-episode\ndate: %s\npodcast:\n  id: %s\n  guid: guid-%s\n  audio: t/%s.mp3\n%s---\n%s\n",
		id, date, id, id, id, extra, body))
}

func TestFeedsOfSeveralShows(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	// The same episode ID as in the other show.
	s.replace("content/en/field-notes/episodes/dusk.md", "id: dusk", "id: pilot")
	s.page("content/en/side/_index.md", "title: Side\ntype: podcast-show\npodcast:\n  id: side\n  feedPath: rss/all.xml")
	s.episodePage("content/en/side/one.md", "one", "2024-01-01T00:00:00Z", "", "")
	// The same GUID as in another show.
	s.replace("content/en/side/one.md", "guid: guid-one", "guid: urn:example:outtakes")
	public := s.build()

	example := publishedFeed(t, public, "@example-show/feed.xml")
	field := publishedFeed(t, public, "feeds/field-notes.xml")
	side := publishedFeed(t, public, "side/rss/all.xml")
	for _, tc := range []struct {
		feed  rssFeed
		name  string
		guids []string
	}{
		{example, "@example-show/feed.xml", []string{
			"example-show-0002", "urn:example:outtakes", feedBase + "@example-show/episodes/pilot/", "example-show-trailer",
		}},
		{field, "feeds/field-notes.xml", []string{feedBase + "legacy/dusk.html", "http://old.example.net/?p=12"}},
		{side, "side/rss/all.xml", []string{"urn:example:outtakes"}},
	} {
		equal(t, "self link", selfLink(tc.feed), feedBase+tc.name)
		equal(t, "GUIDs of "+tc.name, guids(tc.feed), tc.guids)
	}
	a := example.item(t, feedBase+"@example-show/episodes/pilot/")
	b := field.item(t, feedBase+"legacy/dusk.html")
	equal(t, "titles", []string{a.Title, b.Title}, []string{"Getting started", "Dusk"})
	equal(t, "enclosures", []string{a.Enclosures[0].URL, b.Enclosures[0].URL}, []string{feedBase + "audio/old-name.mp3", feedBase + "field-notes/dusk.mp3"})

	files := tree(t, public)
	for _, name := range []string{"index.xml", "@example-show/index.xml", "field-notes/index.xml", "side/index.xml", "ru/index.xml"} {
		body := files[name]
		if !strings.Contains(body, "<generator>Hugo</generator>") || strings.Contains(body, "itunes") || strings.Contains(body, "<enclosure") {
			t.Errorf("%s is not the feed of Hugo:\n%s", name, body)
		}
	}
	var titles []string
	for _, i := range parseFeed(t, files["@example-show/index.xml"]).Channel.Items {
		titles = append(titles, i.Title)
	}
	// The archive is a section of its own, so Hugo's feed of the show has the
	// pages beside it and no longer the episodes. The feed of the show has them.
	equal(t, "items of Hugo's section feed", titles, []string{"Follow from the Fediverse", "Listen and follow"})
}

func TestFeedSurvivesMigration(t *testing.T) {
	t.Parallel()
	const (
		enclosure = feedBase + "audio/old%20name.mp3?id=1&tag=a%2Bb%26c"
		pilot     = feedBase + "@example-show/episodes/pilot/"
		english   = "content/en/@example-show/episodes/"
		russian   = "content/ru/@example-show/episodes/"
	)
	s := newSite(t)
	s.replace(pilotFile, "legacyURL: "+feedBase+"audio/old-name.mp3", `legacyURL: "`+enclosure+`"`)
	s.replace(pilotFile, "- 00:00 Welcome", "- 00:00 [Welcome](notes.html)")
	before := publishedFeed(t, s.build(), exampleFeed)

	// The two newest are of one instant in different zones, so the ID decides.
	equal(t, "GUIDs", guids(before), []string{"example-show-0002", "urn:example:outtakes", pilot, "example-show-trailer"})
	var dates, types, permalinks []string
	for _, i := range before.Channel.Items {
		dates, types = append(dates, i.PubDate), append(types, i.EpisodeType)
		permalinks = append(permalinks, str(i.GUID.IsPermaLink))
	}
	equal(t, "dates", dates, []string{
		"Fri, 15 Mar 2024 09:00:00 +0100", "Fri, 15 Mar 2024 08:00:00 +0000",
		"Fri, 01 Mar 2024 09:00:00 +0100", "Thu, 01 Feb 2024 09:00:00 +0100",
	})
	equal(t, "types", types, []string{"full", "bonus", "full", "trailer"})
	equal(t, "isPermaLink", permalinks, []string{"false", "false", "(absent)", "false"})
	old := before.item(t, pilot)
	equal(t, "enclosure", old.Enclosures[0].URL, enclosure)

	for _, dir := range []string{english, russian} {
		if err := os.Rename(s.path(dir+"getting-started.md"), s.path(dir+"first-steps.md")); err != nil {
			t.Fatal(err)
		}
	}
	s.replace(english+"first-steps.md", "title: Getting started", "title: First steps")
	s.replace(english+"first-steps.md", `aliases: ["/@example-show/episodes/pilot/"]`,
		`aliases: ["/@example-show/episodes/pilot/", "/@example-show/episodes/getting-started/"]`)
	after := publishedFeed(t, s.build(), exampleFeed)

	moved := func(text *string) *string {
		out := strings.ReplaceAll(str(text), "episodes/getting-started/notes.html", "episodes/first-steps/notes.html")
		if out == str(text) {
			t.Error("the text has no link relative to the page")
		}
		return &out
	}
	want := before.Channel.Items
	i := slices.IndexFunc(want, func(i rssItem) bool { return i.Title == "Getting started" })
	want[i].Title, want[i].Link = "First steps", feedBase+"@example-show/episodes/first-steps/"
	want[i].Description, want[i].Content = moved(want[i].Description), moved(want[i].Content)
	equal(t, "items after a rename", after.Channel.Items, want)
}

// standardCategories returns category elements without a namespace.
func standardCategories(names ...string) []rssText {
	var out []rssText
	for _, name := range names {
		out = append(out, rssText{XMLName: xml.Name{Local: "category"}, Text: name})
	}
	return out
}

func TestFeedMetadata(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("hugo.toml", s.read("hugo.toml")+
		"\n[params]\nemail = \"site@example.net\"\n[params.author]\nname = \"Site Person\"\nemail = \"person@example.net\"\n")
	s.page("content/en/bare/_index.md", `
title: Bare
type: podcast-show
podcast:
  id: bare`)
	s.episodePage("content/en/bare/yes.md", "yes", "2024-01-03T00:00:00Z", "  explicit: true\n", "")
	s.episodePage("content/en/bare/no.md", "no", "2024-01-02T00:00:00Z", "  explicit: false\n", "")
	s.episodePage("content/en/bare/unset.md", "unset", "2024-01-01T00:00:00Z", "", "")
	s.page("content/en/clean/_index.md", `
title: Clean
type: podcast-show
podcast:
  id: clean
  explicit: false
  categories:
    - name: Technology
    - name: Arts & Leisure
      subcategories: ["Places & Travel", "How <To>"]
    - name: Education
      subcategories: ["How <To>", Courses]
    - name: Technology
  hubs: ["https://hub.example.org/", "https://hub.example.net/push?a=1&b=2"]`)
	s.episodePage("content/en/clean/inherited.md", "inherited", "2024-01-02T00:00:00Z", "", "")
	s.episodePage("content/en/clean/own.md", "own", "2024-01-01T00:00:00Z",
		"  explicit: true\n  artwork: {ref: bonus-cover}\n", "")
	public := s.build()

	bare := publishedFeed(t, public, "bare/feed.xml")
	c := bare.Channel
	if c.Author != nil || c.Copyright != nil || c.Owner != nil || c.Image != nil || c.Artwork != nil || c.Categories != nil || c.StandardCategories != nil || c.Explicit != nil || c.Block != nil {
		t.Errorf("a show with nothing but an ID has optional fields: %+v", c)
	}
	equal(t, "links without hubs", c.Atom, []rssAtom{{Rel: "self", Href: feedBase + "bare/feed.xml", Type: "application/rss+xml"}})
	var explicit []string
	for _, i := range c.Items {
		explicit = append(explicit, str(i.Explicit))
		if i.Season != nil || i.Episode != nil || i.Duration != nil || i.Artwork != nil || i.Description != nil || i.Content != nil {
			t.Errorf("%s has optional fields: %+v", i.Title, i)
		}
	}
	equal(t, "explicit below a show without it", explicit, []string{"true", "false", "(absent)"})

	clean := publishedFeed(t, public, "clean/feed.xml")
	equal(t, "explicit of a clean show", str(clean.Channel.Explicit), "false")
	equal(t, "inherited", str(clean.item(t, "guid-inherited").Explicit), "false")
	own := clean.item(t, "guid-own")
	equal(t, "own explicit", str(own.Explicit), "true")
	equal(t, "a GUID that is no address", str(own.GUID.IsPermaLink), "false")
	equal(t, "own artwork", own.Artwork, []rssHref{{feedBase + "images/bonus-cover.png"}})
	equal(t, "categories", clean.Channel.Categories, []rssCategory{
		{Text: "Technology"},
		{Text: "Arts & Leisure", Sub: []rssCategory{{Text: "Places & Travel"}, {Text: "How <To>"}}},
		{Text: "Education", Sub: []rssCategory{{Text: "How <To>"}, {Text: "Courses"}}},
		{Text: "Technology"},
	})
	equal(t, "standard categories", clean.Channel.StandardCategories,
		standardCategories("Technology", "Arts & Leisure", "Places & Travel", "How <To>", "Education", "Courses"))
	equal(t, "links with two hubs", clean.Channel.Atom, []rssAtom{
		{Rel: "self", Href: feedBase + "clean/feed.xml", Type: "application/rss+xml"},
		{Rel: "hub", Href: "https://hub.example.org/"},
		{Rel: "hub", Href: "https://hub.example.net/push?a=1&b=2"},
	})

	example := publishedFeed(t, public, exampleFeed)
	equal(t, "explicit show", str(example.Channel.Explicit), "true")
	equal(t, "configured owner", str(example.Channel.Owner.Email), "studio@example.org")
	equal(t, "nested categories", example.Channel.Categories, []rssCategory{
		{Text: "Technology"},
		{Text: "Society & Culture", Sub: []rssCategory{{Text: "Documentary"}, {Text: "Personal Journals"}}},
	})
	equal(t, "standard categories of the example", example.Channel.StandardCategories,
		standardCategories("Technology", "Society & Culture", "Documentary", "Personal Journals"))

	files := tree(t, public)
	for _, name := range []string{"bare/feed.xml", "clean/feed.xml", "feeds/field-notes.xml"} {
		for _, unwanted := range []string{"owner", "email", "site@example.net", "person@example.net", "Site Person", "managingEditor", "itunes:author"} {
			if strings.Contains(files[name], unwanted) {
				t.Errorf("%s contains %q", name, unwanted)
			}
		}
	}
}

func TestFeedContent(t *testing.T) {
	t.Parallel()
	const (
		page = feedBase + "field-notes/long/"
		long = "Длинный выпуск — 🎙 ünïcode text. "
	)
	s := newSite(t)
	s.write("layouts/_shortcodes/aside.html", `<aside>{{ .Get 0 }} ]]> "quoted" 'single'</aside>`)
	s.write("layouts/_markup/render-link.html",
		`<a class="hooked" href="{{ .Destination | htmlUnescape | safeURL }}">{{ .Text }}</a>`)
	body := strings.Repeat(long, 300) + `

- 00:00 Intro
- 1:02:03 [The dawn](../episodes/dawn/)
- 3:59:59 End

[Query](search?q=a%20b&amp;r=c+d&s=%2B) ![Picture](pic.png) Note[^1] "double" ]]> end.

{{< aside "Side" >}}

[^1]: The footnote.`
	s.episodePage("content/en/field-notes/long.md", "long", "2024-06-01T00:00:00Z", "  duration: 14399\n", body)
	s.episodePage("content/en/field-notes/short.md", "short", "2024-07-01T00:00:00Z", "", "")
	s.replace("content/en/field-notes/short.md", "title: short", "title: short\ndescription: 'Fish & chips <b> \"now\"'")
	feed := publishedFeed(t, s.build(), fieldFeed)

	item := feed.item(t, "guid-long")
	equal(t, "duration", str(item.Duration), "14399")
	want := "<p>" + strings.Repeat(long, 299) + strings.TrimSuffix(long, " ") + `</p>
<ul>
<li>00:00 Intro</li>
<li>1:02:03 <a class="hooked" href="` + feedBase + `field-notes/episodes/dawn/">The dawn</a></li>
<li>3:59:59 End</li>
</ul>
<p><a class="hooked" href="` + page + `search?q=a%20b&amp;r=c+d&amp;s=%2B">Query</a> <img src="` + page + `pic.png" alt="Picture"> Note<sup id="fnref:1"><a href="` + page + `#fn:1" class="footnote-ref" role="doc-noteref">1</a></sup> &ldquo;double&rdquo; ]]&gt; end.</p>
<aside>Side ]]> "quoted" 'single'</aside>
<div class="footnotes" role="doc-endnotes">
<hr>
<ol>
<li id="fn:1">
<p>The footnote.&#160;<a href="` + page + `#fnref:1" class="footnote-backref" role="doc-backlink">&#x21a9;&#xfe0e;</a></p>
</li>
</ol>
</div>`
	if n := utf8.RuneCountInString(want); n <= 8000 {
		t.Fatalf("the text has only %d characters", n)
	}
	equal(t, "content:encoded", str(item.Content), want)
	equal(t, "description", str(item.Description), want)

	short := feed.item(t, "guid-short")
	const fallback = "Fish &amp; chips &lt;b&gt; &#34;now&#34;"
	equal(t, "fallback description", str(short.Description), fallback)
	equal(t, "fallback content", str(short.Content), fallback)
}

func TestFeedMediaModes(t *testing.T) {
	t.Parallel()
	const file = "t/A b+c#d"
	for _, tc := range []struct{ site, other, local, s3 string }{
		{"local", "s3", "site", "override"},
		{"s3", "local", "override", "site"},
	} {
		t.Run(tc.site, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.replace("hugo.toml", `mode = "local"`, `mode = "`+tc.site+`"`)
			for name, mode := range map[string]string{"site": "", "override": tc.other} {
				source := file + " " + name + ".mp3"
				s.write("media/"+source, "audio of the "+name+" episode")
				audio := `"` + source + `"`
				if mode != "" {
					audio = "{source: " + audio + ", mode: " + mode + "}"
				}
				s.page("content/en/field-notes/"+name+".md", "title: "+name+"\ntype: podcast-episode\ndate: 2024-06-01T00:00:00Z\npodcast:\n  id: "+name+"\n  guid: guid-"+name+"\n  audio: "+audio)
			}
			public := s.build()
			feed := publishedFeed(t, public, fieldFeed)
			for name, base := range map[string]string{tc.local: feedBase, tc.s3: "https://media.example.org/shows/"} {
				got := feed.item(t, "guid-"+name).Enclosures
				info := stat(t, s.path("media/"+file+" "+name+".mp3"))
				equal(t, name+": enclosures", len(got), 1)
				equal(t, name+": URL", got[0].URL, base+"t/A%20b%2Bc%23d%20"+name+".mp3")
				equal(t, name+": type", got[0].Type, "audio/mpeg")
				equal(t, name+": length", got[0].Length, fmt.Sprint(info.Size()))
			}
			if !exists(public+"/"+file+" "+tc.local+".mp3") || exists(public+"/"+file+" "+tc.s3+".mp3") {
				t.Error("exactly the local file belongs into the output")
			}
		})
	}
}

func TestLocalFeedAddresses(t *testing.T) {
	t.Parallel()
	for _, base := range []string{"https://podcast.example.org/", "https://podcast.example.org/deep/er/"} {
		t.Run(base, func(t *testing.T) {
			t.Parallel()
			s := copySite(t, "exampleLocalSite")
			o := s.options()
			o.BaseURL = base
			public, err := Build(o)
			if err != nil {
				t.Fatalf("build failed: %v\n%s", err, &s.log)
			}
			feed := publishedFeed(t, public, "show/feed.xml")
			equal(t, "self link", selfLink(feed), base+"show/feed.xml")
			item := feed.item(t, "local-example-0001")
			equal(t, "enclosure", item.Enclosures[0].URL, base+"audio/pilot.mp3")
			equal(t, "length", item.Enclosures[0].Length, fmt.Sprint(stat(t, s.path("media/audio/pilot.mp3")).Size()))
			equal(t, "RSS image", feed.Channel.Image.URL, base+"images/show-cover.png")
			equal(t, "channel artwork", feed.Channel.Artwork, []rssHref{{base + "images/show-cover.png"}})
			equal(t, "episode artwork", item.Artwork, []rssHref{{base + "images/pilot-cover.png"}})
			items := publishedPodcast(t, public, "show/feed.xml").items
			i := slices.IndexFunc(items, func(i podcastItem) bool { return i.guid == "local-example-0001" })
			equal(t, "chapters", named(items[i].elements, "chapters"), []string{
				`chapters type="application/json+chapters" url="` + base + `chapters/pilot.json"`,
			})
			equal(t, "transcripts", named(items[i].elements, "transcript"), []string{
				`transcript language="en" rel="captions" type="text/vtt" url="` + base + `texts/pilot.vtt"`,
				`transcript language="en" type="application/json" url="` + base + `texts/pilot.json"`,
			})
			for _, name := range []string{"audio/pilot.mp3", "images/show-cover.png", "images/pilot-cover.png",
				"chapters/pilot.json", "texts/pilot.vtt", "texts/pilot.json"} {
				if !exists(public + "/" + name) {
					t.Errorf("%s is not in the output", name)
				}
			}
		})
	}
}

// TestHugeEnclosure reads a sparse file of more than 4 GiB, which takes too long
// for every run. Nothing is copied.
func TestHugeEnclosure(t *testing.T) {
	if os.Getenv("PODCASTS_LARGE_TEST") != "1" {
		t.Skip("set PODCASTS_LARGE_TEST=1 or run \"make test-large\"")
	}
	s := largeSite(t, func(f *os.File) error { return f.Truncate(4<<30 + 1234) })
	s.replace(dawnFile, "audio: field-notes/large.mp3", "audio: {source: field-notes/large.mp3, mode: s3}")
	feed := publishedFeed(t, s.build(), fieldFeed)
	equal(t, "length", feed.item(t, "http://old.example.net/?p=12").Enclosures[0].Length, "4294968530")
}

func TestFeedUsesThePrimaryPageOfAnEpisode(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.replace("content/en/@example-show/_index.md", "  id: example-show\n", "  id: example-show\n  feedLanguage: en-US\n")
	s.episodePage("content/ru/@example-show/episodes/russian.md", "russian", "2024-06-01T00:00:00Z", "", "[Дальше](more.html)")
	s.page("content/en/@example-show/episodes/russian.md", "title: Translated\ntype: podcast-episode\ndate: 2024-06-01T00:00:00Z\npodcast:\n  id: russian")
	public := s.build()

	feed := publishedFeed(t, public, exampleFeed)
	equal(t, "language", feed.Channel.Language, "en-US")
	equal(t, "channel title", feed.Channel.Title, "The Example Show")
	equal(t, "items", len(feed.Channel.Items), 5)
	const link = feedBase + "ru/@example-show/episodes/russian/"
	item := feed.item(t, "guid-russian")
	equal(t, "title", item.Title, "russian")
	equal(t, "link", item.Link, link)
	equal(t, "text", str(item.Content), `<p><a href="`+link+`more.html">Дальше</a></p>`)

	var feeds []string
	for name, body := range tree(t, public) {
		if strings.Contains(body, "<itunes:type>") {
			feeds = append(feeds, name)
		}
	}
	slices.Sort(feeds)
	equal(t, "feeds", feeds, []string{"@example-show/feed.xml", "feeds/field-notes.xml"})
}

// TestOwnPodcastTemplate keeps a site free to make another podcast feed itself.
func TestOwnPodcastTemplate(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const own = `<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"><channel><title>Own</title></channel></rss>`
	s.write("layouts/section.rss.xml", own)
	if got := tree(t, s.build())["field-notes/index.xml"]; got != own {
		t.Errorf("the feed of the site is %q", got)
	}
}

func TestPostProcessedResourceInFeed(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("assets/a.css", "a{}")
	s.write("layouts/_shortcodes/late.html", `{{ with resources.Get "a.css" | resources.PostProcess }}<a href="{{ .RelPermalink }}">late</a>{{ end }}`)
	s.replace(dawnFile, "Notes from an early morning.", "{{< late >}}")
	s.fail("field-notes/episodes/dawn.md", "resources.PostProcess")
}

func TestDeferredTemplateInFeed(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	// Without Hugo's own feeds, whose summaries make Hugo itself fail here.
	s.write("hugo.toml", "disableKinds = [\"rss\"]\n"+s.read("hugo.toml"))
	s.write("layouts/_shortcodes/late.html", `{{ with templates.Defer (dict "key" "late") }}late{{ end }}`)
	s.replace(dawnFile, "Notes from an early morning.", "{{< late >}}")
	s.fail("field-notes/episodes/dawn.md", "templates.Defer")
}

// TestFeedLinksMatchThePage compares with what Hugo makes of the same markup.
func TestFeedLinksMatchThePage(t *testing.T) {
	t.Parallel()
	const source = `<a href="/radio/about/">a</a><a href="/about/">b</a><video poster="/radio/p.png" src="/radio/v.mp4"></video><img srcset="/radio/x.png 1x, /y.png 2x">`
	s := newSite(t)
	s.write("hugo.toml", "canonifyURLs = true\n"+s.read("hugo.toml"))
	s.write("layouts/_shortcodes/links.html", source)
	s.replace(dawnFile, "Notes from an early morning.", "{{< links >}}")
	public := s.build()
	feed := publishedFeed(t, public, fieldFeed)
	want := `<a href="` + feedBase + `about/">a</a><a href="` + feedBase + `about/">b</a><video poster="` + feedBase + `p.png" src="` +
		feedBase + `v.mp4"></video><img srcset="` + feedBase + `x.png 1x, ` + feedBase + `y.png 2x">`
	equal(t, "content", str(feed.item(t, "http://old.example.net/?p=12").Content), want)
	// Hugo writes this one address as it is, which leads to the same place.
	onPage := strings.Replace(want, feedBase+"p.png", "/radio/p.png", 1)
	if page := readFile(t, public+"/field-notes/episodes/dawn/index.html"); !strings.Contains(page, onPage) {
		t.Errorf("the page does not contain %s:\n%s", onPage, page)
	}
}

// With either setting, Hugo reads a leading slash as the base URL.
func TestFeedLeadingSlash(t *testing.T) {
	t.Parallel()
	for setting, tc := range map[string]struct{ link, extra string }{
		"canonifyURLs": {link: "[About](/about/)"},
		// With this setting alone, Hugo's link hook adds the path of the base URL
		// to a Markdown link, on the page too. A shortcode writes it unchanged.
		"relativeURLs": {link: "{{< about >}}", extra: "\n[minify]\nminifyOutput = true\n"},
	} {
		t.Run(setting, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.write("hugo.toml", setting+" = true\n"+s.read("hugo.toml")+tc.extra)
			s.write("layouts/_shortcodes/about.html", `<a href="/about/">About</a>`)
			s.replace(dawnFile, "Notes from an early morning.", tc.link+" us.")
			public := s.build()
			feed := publishedFeed(t, public, fieldFeed)
			item := feed.item(t, "http://old.example.net/?p=12")
			const want = `<a href="` + feedBase + `about/">About</a> us.`
			// Around a shortcode that is alone in its line there is no paragraph.
			equal(t, "content", strings.TrimSuffix(strings.TrimPrefix(str(item.Content), "<p>"), "</p>"), want)
			equal(t, "description", str(item.Description), str(item.Content))
			equal(t, "link", item.Link, feedBase+"field-notes/episodes/dawn/")
			equal(t, "enclosure", item.Enclosures[0].URL, feedBase+"field-notes/dawn.mp3")
			equal(t, "self link", selfLink(feed), feedBase+fieldFeed)
			equal(t, "items", len(publishedFeed(t, public, exampleFeed).Channel.Items), 4)
		})
	}
}
