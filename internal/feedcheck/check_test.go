package feedcheck

import (
	"encoding/xml"
	"fmt"
	"io"
	"math/rand/v2"
	"regexp"
	"slices"
	"strings"
	"testing"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

const (
	inShow   = `show "example-show": `
	inFinale = `episode "finale" of show "example-show": `
	inPilot  = `episode "pilot" of show "example-show": `
	inSecond = `episode "second" of show "example-show": `

	foreignElement   = "has an element that a feed of this module cannot have here, at line {line}"
	foreignAttribute = "has an attribute that a feed of this module cannot have here, at line {line}"
	foreignText      = "has text where a feed of this module has none, at line {line}"
	malformed        = inShow + "its feed is not well-formed XML, at line {line}"
)

// setup changes the fixture before a check.
type setup func(*content.Catalog, *inventory.Inventory)

func check(feed string, setups ...setup) content.Problems {
	catalog, inv := fixture()
	for _, s := range setups {
		s(catalog, inv)
	}
	return New(catalog, inv).Check(&catalog.Shows[0], []byte(feed))
}

// replace changes a feed and fails if the text is not there as often as meant,
// so that no case passes because it changed nothing.
func replace(t *testing.T, feed, old, new string, times int) string {
	t.Helper()
	if n := strings.Count(feed, old); n != times {
		t.Fatalf("%q occurs %d times, want %d", old, n, times)
	}
	return strings.ReplaceAll(feed, old, new)
}

// compare fills in the line of the first occurrence of at for {line}.
func compare(t *testing.T, got content.Problems, feed, at string, want []string) {
	t.Helper()
	want = slices.Clone(want)
	if at != "" {
		i := strings.Index(feed, at)
		if i < 0 {
			t.Fatalf("%q is not in the feed", at)
		}
		line := fmt.Sprint(1 + strings.Count(feed[:i], "\n"))
		for j := range want {
			want[j] = strings.ReplaceAll(want[j], "{line}", line)
		}
	}
	if !slices.Equal([]string(got), want) {
		t.Errorf("got:\n%s\nwant:\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func preview(c *content.Catalog, _ *inventory.Inventory) { c.Profile = "preview" }

func episodeOf(c *content.Catalog, id string) *content.Episode {
	for i := range c.Shows[0].Episodes {
		if e := &c.Shows[0].Episodes[i]; e.ID == id {
			return e
		}
	}
	panic("no episode " + id)
}

func noGUID(id string) setup {
	return func(c *content.Catalog, _ *inventory.Inventory) { episodeOf(c, id).GUID = nil }
}

const (
	previewHubs = `    <atom:link rel="hub" href="https://hub.example.org/"></atom:link>
    <atom:link rel="hub" href="https://hub2.example.org/"></atom:link>
`
	block     = "    <itunes:block>Yes</itunes:block>\n"
	pilotGUID = `      <guid isPermaLink="false">urn:example:pilot</guid>
`
)

func previewFeed() string {
	return strings.Replace(strings.Replace(valid, previewHubs, block, 1), pilotGUID, "", 1)
}

func TestValid(t *testing.T) {
	t.Parallel()
	otherPrefixes := strings.NewReplacer(
		"xmlns:atom=", "xmlns:a=", "<atom:", "<a:", "</atom:", "</a:",
		"xmlns:content=", "xmlns:c=", "<content:", "<c:", "</content:", "</c:",
		"xmlns:itunes=", "xmlns:i=", "<itunes:", "<i:", "</itunes:", "</i:",
		"xmlns:podcast=", "xmlns:p=", "<podcast:", "<p:", "</podcast:", "</p:",
	).Replace(valid)
	for name, tc := range map[string]struct {
		feed   string
		setups []setup
	}{
		"rich":           {feed: valid},
		"other prefixes": {feed: otherPrefixes},
		"local binding": {feed: strings.Replace(valid, "<itunes:type>serial</itunes:type>",
			`<x:type xmlns:x="http://www.itunes.com/dtds/podcast-1.0.dtd">serial</x:type>`, 1)},
		"default namespace": {feed: strings.Replace(valid, "<itunes:type>serial</itunes:type>",
			`<type xmlns="http://www.itunes.com/dtds/podcast-1.0.dtd">serial</type>`, 1)},
		"comments":          {feed: "<!-- a -->\n" + strings.Replace(valid[strings.Index(valid, "<rss"):], "Example Show<", "Example <!-- b -->Show<", 2)},
		"short declaration": {feed: strings.Replace(valid, ` encoding="UTF-8"`, "", 1)},
		"full declaration":  {feed: strings.Replace(valid, `encoding="UTF-8"`, `encoding="utf-8" standalone="yes" `, 1)},
		"no declaration":    {feed: valid[strings.Index(valid, "<rss"):]},
		"space between attributes": {feed: strings.Replace(valid,
			`<atom:link rel="self" href="https://example.org/show/feed.xml" type="application/rss+xml"></atom:link>`,
			"<atom:link\n\trel = \"self\"\r\nhref\t=\t'https://example.org/show/feed.xml'\r   type=\n\"application/rss+xml\"\t></atom:link >", 1)},
		"unused prefixes": {feed: strings.Replace(valid, "<channel>", `<channel xmlns:_k="urn:k" xmlns:é.1="urn:l">`, 1)},
		"self-closing tags": {feed: strings.NewReplacer(
			`type="audio/mpeg"></enclosure>`, `type="audio/mpeg" />`,
			`rel="captions"></podcast:transcript>`, `rel="captions"/>`,
		).Replace(valid)},
		"delimiters in values": {feed: strings.Replace(valid, `role="Host" group="Cast"`, `role='a>b/c"d="e"f' group="g'h>i/j='k'l"`, 1)},
		"around the root": {feed: strings.Replace(strings.Replace(valid, "<rss ", "\r\n\t <!-- a --> \n<rss ", 1),
			"</rss>", "</rss >  \r\n\t<!-- b &#xD800; -->\n <!-- c --> ", 1)},
		"references and CDATA inside": {feed: strings.NewReplacer(
			"<channel>", "<channel>&#32;&#x9;<![CDATA[ ]]><![CDATA[]]>",
			"<title>Example Show</title>", "<title><![CDATA[Example]]>&#32;Show</title>",
		).Replace(valid)},
		// Only a reference to a surrogate is wrong, not what reads like one.
		"surrogates as text": {feed: strings.NewReplacer(
			"<![CDATA[<p>The end</p>]]>", "<![CDATA[<p>&#xD800;</p>]]>",
			">Brook Sample<", ">&#xD7FF;&#57344;&#x10000;&amp;#xD800;<",
			`group="Cast"`, `group="&#xE000;&amp;#55296;"`,
		).Replace(valid)},
		"preview": {feed: previewFeed(), setups: []setup{preview, noGUID("pilot")}},
		"no episodes": {feed: head + tail, setups: []setup{func(c *content.Catalog, _ *inventory.Inventory) {
			c.Shows[0].Episodes = nil
		}}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			compare(t, check(tc.feed, tc.setups...), tc.feed, "", nil)
		})
	}
}

func TestMinimal(t *testing.T) {
	t.Parallel()
	const feed = `<rss version="2.0"><channel><title>Other Show</title><link>https://example.org/other/</link>
<description>Other</description><language>en</language>
<link xmlns="http://www.w3.org/2005/Atom" rel="self" href="https://example.org/other/feed.xml" type="application/rss+xml"/>
<type xmlns="http://www.itunes.com/dtds/podcast-1.0.dtd">episodic</type>
<item><title>Other pilot</title><link>https://example.org/show/pilot/</link><guid isPermaLink="false">urn:example:other</guid>
<pubDate>Wed, 01 May 2024 07:00:00 +0000</pubDate>
<enclosure url="http://old.example.org/get?ep=1&amp;f=mp3" length="1000" type="audio/mpeg"/>
<episodeType xmlns="http://www.itunes.com/dtds/podcast-1.0.dtd">full</episodeType></item></channel></rss>`
	catalog, inv := fixture()
	show := &catalog.Shows[1]
	// The ID is that of an episode of the first show too.
	compare(t, New(catalog, inv).Check(show, []byte(feed)), feed, "", nil)
}

type change struct {
	name     string
	old, new string
	times    int // of old, 1 if not stated
	setups   []setup
	at       string // text on the line that the reports give
	want     []string
}

func run(t *testing.T, feed string, changes []change) {
	t.Helper()
	for _, c := range changes {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			changed := feed
			if c.old != "" {
				changed = replace(t, feed, c.old, c.new, max(c.times, 1))
			}
			compare(t, check(changed, c.setups...), changed, c.at, c.want)
		})
	}
}

func one(line string) []string { return []string{line} }

func TestMalformed(t *testing.T) {
	t.Parallel()
	const title = "<title>Example Show</title>\n    <link>"
	run(t, valid, []change{
		{name: "syntax", old: "</language>", new: "</lang>", at: "</lang>", want: one(malformed)},
		{name: "truncated", old: "  </channel>\n</rss>\n", new: "", want: one(inShow + "its feed is not well-formed XML, at line 84")},
		{name: "empty", old: valid, new: "", want: one(inShow + "its feed is not well-formed XML, at line 1")},
		{name: "text after root", old: "</rss>", new: "</rss>\nx", at: "\nx", want: one(inShow + "its feed is not well-formed XML, at line 87")},
		{name: "text before root", old: "<rss ", new: "x<rss ", at: "x<rss", want: one(malformed)},
		{name: "second root", old: "</rss>", new: "</rss><rss/>", at: "<rss/>", want: one(malformed)},
		{name: "late declaration", old: "<?xml", new: "\n<?xml", at: "<?xml", want: one(malformed)},
		{name: "declaration inside", old: "<channel>", new: `<channel><?xml version="1.0"?>`, at: "<channel>", want: one(malformed)},
		{name: "doctype", old: "<rss ", new: "<!DOCTYPE rss>\n<rss ", at: "<!DOCTYPE", want: one(malformed)},
		{name: "two colons", old: "<language>", new: "<a:b:c/><language>", at: "<a:b:c/>", want: one(malformed)},
		{name: "colon in attribute", old: `rel="self"`, new: `rel="self" a:b:c="1"`, at: "a:b:c", want: one(malformed)},
		{name: "repeated attribute", old: `rel="self"`, new: `rel="self" rel="self"`, at: `rel="self"`, want: one(malformed)},
		{name: "same expanded name", old: title, new: `<title xmlns:q="urn:q" xmlns:r="urn:q" q:a="" r:a="">x</title><link>`, at: "xmlns:q", want: one(malformed)},
		{name: "repeated declaration", old: "<channel>", new: `<channel xmlns:q="urn:q" xmlns:q="urn:q">`, at: "xmlns:q", want: one(malformed)},
		{name: "undeclared prefix binding", old: "<channel>", new: `<channel xmlns:q="">`, at: "xmlns:q", want: one(malformed)},
		{name: "broken entity", old: "en-GB", new: "&nbsp;", at: "&nbsp;", want: one(malformed)},
		{name: "forbidden character", old: "en-GB", new: "&#1;", at: "&#1;", want: one(malformed)},
		{name: "declaration in capitals", old: "<?xml", new: "<?XML", want: one(inShow + "its feed is not well-formed XML, at line 1")},
		{name: "declaration without version", old: `version="1.0" encoding`, new: `encoding`, want: one(inShow + "its feed is not well-formed XML, at line 1")},
		{name: "empty declaration", old: `<?xml version="1.0" encoding="UTF-8"?>`, new: `<?xml?>`, want: one(inShow + "its feed is not well-formed XML, at line 1")},
		{name: "misspelled encoding", old: `" encoding=`, new: `" encodng=`, want: one(inShow + "its feed is not well-formed XML, at line 1")},
		{name: "no space in declaration", old: `" encoding=`, new: `"encoding=`, want: one(inShow + "its feed is not well-formed XML, at line 1")},
		{name: "text in declaration", old: `UTF-8"?>`, new: `UTF-8" x?>`, want: one(inShow + "its feed is not well-formed XML, at line 1")},
		{name: "instruction first", old: "<?xml", new: "<?a b?><?xml", at: "<?a", want: one(malformed)},
		{name: "instruction inside", old: "<channel>", new: "<channel><?a b?>", at: "<?a", want: one(malformed)},
		{name: "instruction after root", old: "</rss>", new: "</rss><?a?>", at: "<?a", want: one(malformed)},
		{name: "prefix xml", old: "<channel>", new: `<channel xmlns:xml="http://www.w3.org/XML/1998/namespace">`, at: "xmlns:xml=", want: one(malformed)},
		{name: "prefix xmlns", old: "<channel>", new: `<channel xmlns:xmlns="urn:q">`, at: "xmlns:xmlns", want: one(malformed)},
		{name: "prefix bound to xmlns", old: `rel="self"`, new: `xmlns:q="xmlns" q:rel="x" rel="self"`, at: "xmlns:q", want: one(malformed)},
		{name: "null in comment", old: "<channel>", new: "<channel><!-- \x00 -->", at: "<!--", want: one(malformed)},
		{name: "control in comment", old: "<channel>", new: "<channel><!-- \x01 -->", at: "<!--", want: one(malformed)},
		{name: "no character in comment", old: "<channel>", new: "<channel><!-- \uFFFE -->", at: "<!--", want: one(malformed)},
		{name: "broken UTF-8 in comment", old: "<channel>", new: "<channel><!-- \xff -->", at: "<!--", want: one(malformed)},
		{name: "other encoding", old: "UTF-8", new: "latin1", want: one(inShow + "its feed is not well-formed XML, at line 1")},

		{name: "attributes joined", old: `" length="1000"`, new: `"length="1000"`, at: `"length="1000"`, want: one(malformed)},
		{name: "single-quoted attributes joined", old: `length="1000" type=`, new: `length='1000'type=`, at: `'1000'type`, want: one(malformed)},
		{name: "attribute joined to the root", old: `version="2.0" `, new: `version="2.0"`, at: "<rss", want: one(malformed)},
		{name: "declarations joined", old: `" xmlns:itunes=`, new: `"xmlns:itunes=`, at: "<rss", want: one(malformed)},
		{name: "attributes joined in an empty tag", old: "<image>", new: `<atom:link rel="next"href="x"/><image>`, at: `"next"`, want: one(malformed)},
		{name: "space reference after root", old: "</rss>", new: "</rss>&#32;", want: one(inShow + "its feed is not well-formed XML, at line 86")},
		{name: "space reference before root", old: "<rss ", new: "&#x9;<rss ", at: "&#x9;", want: one(malformed)},
		{name: "newline reference before declaration", old: "<?xml", new: "&#10;<?xml", at: "&#10;", want: one(malformed)},
		{name: "blank CDATA after root", old: "</rss>", new: "</rss><![CDATA[ ]]>", at: "<![CDATA[ ]]>", want: one(malformed)},
		{name: "empty CDATA after root", old: "</rss>", new: "</rss><![CDATA[]]>", at: "<![CDATA[]]>", want: one(malformed)},
		{name: "blank CDATA before root", old: "<rss ", new: "<![CDATA[ ]]><rss ", at: "<![CDATA[ ]]>", want: one(malformed)},
		{name: "empty CDATA before root", old: "<rss ", new: "<![CDATA[]]><rss ", at: "<![CDATA[]]>", want: one(malformed)},
		{name: "surrogate in text", old: ">Brook Sample<", new: ">&#xD800;<", at: "&#xD800;", want: one(malformed)},
		{name: "decimal surrogate in text", old: ">Brook Sample<", new: ">a&#0057343;b<", at: "&#0057343;", want: one(malformed)},
		{name: "surrogate in an attribute", old: `group="Cast"`, new: `group="&#xdfff;"`, at: "&#xdfff;", want: one(malformed)},
		{name: "decimal surrogate in an attribute", old: `group="Cast"`, new: `group='&#55296;'`, at: "&#55296;", want: one(malformed)},
		{name: "prefix bound to the namespace of xmlns", old: "<channel>", new: `<channel xmlns:k="http://www.w3.org/2000/xmlns/">`, at: "xmlns:k", want: one(malformed)},
		{name: "prefix bound to the namespace of xml", old: "<channel>", new: `<channel xmlns:k="http://www.w3.org/XML/1998/namespace">`, at: "xmlns:k", want: one(malformed)},
		{name: "prefix that is no name", old: "<channel>", new: `<channel xmlns:1="urn:k">`, at: "xmlns:1", want: one(malformed)},
		{name: "default namespace of xmlns", old: "<channel>", new: `<channel xmlns="http://www.w3.org/2000/xmlns/">`, at: "/2000/xmlns/", want: one(malformed)},
		{name: "default namespace of xml", old: "<channel>", new: `<channel xmlns="http://www.w3.org/XML/1998/namespace">`, at: "/XML/1998/", want: one(malformed)},
	})
}

func TestStructure(t *testing.T) {
	t.Parallel()
	const (
		itunes    = `xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd"`
		typeTag   = "<itunes:type>serial</itunes:type>"
		noType    = inShow + "channel.itunes:type: is missing"
		inChannel = inShow + "channel: " + foreignElement
	)
	run(t, valid, []change{
		{name: "other root", old: valid, new: "<feed/>", at: "<feed/>", want: one(inShow + foreignElement)},
		{name: "namespaced root", old: "<rss ", new: `<rss xmlns="urn:x" `, at: "<rss", want: one(inShow + foreignElement)},
		{name: "version", old: `version="2.0" `, new: `version="2.00" `, want: one(inShow + "rss.version: is not 2.0")},
		{name: "no version", old: `<rss version="2.0" `, new: `<rss `, want: one(inShow + "rss.version: is missing")},
		{name: "no channel", old: valid, new: `<rss version="2.0"/>`, want: one(inShow + "channel: is missing")},
		{name: "two channels", old: "</channel>", new: "</channel><channel/>", want: one(inShow + "channel: appears more than once")},
		{name: "beside channel", old: "</channel>", new: "</channel><extra/>", at: "<extra/>", want: one(inShow + "rss: " + foreignElement)},
		{name: "wrong namespace", old: itunes, new: `xmlns:itunes="urn:x"`, times: 1, at: "<channel>", want: []string{
			// The first ten of many, and the rest counted.
			inShow + "channel: has an element that a feed of this module cannot have here, at line 17",
			inShow + "channel: has an element that a feed of this module cannot have here, at line 18",
			inShow + "channel: has an element that a feed of this module cannot have here, at line 22",
			inShow + "channel: has an element that a feed of this module cannot have here, at line 23",
			inShow + "channel: has an element that a feed of this module cannot have here, at line 24",
			inShow + "channel: has an element that a feed of this module cannot have here, at line 25",
			inShow + "channel: has an element that a feed of this module cannot have here, at line 32",
			inShow + "channel.itunes:author: is missing",
			inShow + "channel.itunes:type: is missing",
			inShow + "channel.itunes:explicit: is missing",
			inShow + "its feed has 22 more problems that are not listed",
		}},
		{name: "undeclared prefix", old: typeTag, new: "<it:type>serial</it:type>", at: "<it:type>", want: []string{inChannel, noType}},
		{name: "rebound prefix", old: typeTag, new: `<itunes:type xmlns:itunes="urn:x">serial</itunes:type>`, at: "urn:x", want: []string{inChannel, noType}},
		{name: "namespaced element", old: "<language>", new: `<language xmlns="urn:x">en-GB</language><language>`, at: "urn:x", want: one(inChannel)},
		{name: "qualified attribute", old: `rel="self"`, new: `atom:rel="self"`, at: "atom:rel", want: []string{
			inShow + "channel.atom:link[1]: " + foreignAttribute,
			inShow + "channel.atom:link[1].rel: is missing",
			inShow + "channel.atom:link: the link of the feed to itself is missing",
		}},
		{name: "extra qualified attribute", old: `rel="self"`, new: `rel="self" atom:rel="x"`, at: "atom:rel", want: one(inShow + "channel.atom:link[1]: " + foreignAttribute)},
		{name: "undeclared prefix of an attribute", old: `rel="self"`, new: `rel="self" q:href="x"`, at: "q:href", want: one(inShow + "channel.atom:link[1]: " + foreignAttribute)},
		{name: "attribute of rss", old: `version="2.0" `, new: `version="2.0" lang="en" `, at: "lang=", want: one(inShow + "rss: " + foreignAttribute)},
		{name: "attribute of a title", old: "<title>Finale", new: `<title type="x">Finale`, at: `type="x"`, want: one(inFinale + "item[1].title: " + foreignAttribute)},
		{name: "item field in channel", old: "<language>", new: "<pubDate>x</pubDate><language>", at: "<pubDate>x", want: one(inChannel)},
		{name: "channel field in item", old: "<title>Pilot</title>", new: "<title>Pilot</title><language>en</language>", at: "<language>en<", want: one(inPilot + "item[2]: " + foreignElement)},
		{name: "third category level", old: `<itunes:category text="Documentary">`, new: `<itunes:category text="Documentary"><itunes:category text="x"/>`, at: `text="x"`,
			want: one(inShow + "channel.itunes:category[2].itunes:category[1]: " + foreignElement)},
		{name: "twice", old: "<language>en-GB</language>", new: "<language>en-GB</language><language>en-GB</language>", want: one(inShow + "channel.language: appears more than once")},
		{name: "twice in item", old: "<title>Pilot</title>", new: "<title>Pilot</title><title>Pilot</title>", want: one(inPilot + "item[2].title: appears more than once")},
		{name: "text in channel", old: "<channel>", new: "<channel>x", at: "<channel>", want: one(inShow + "channel: " + foreignText)},
		{name: "text in enclosure", old: "></enclosure>\n      <itunes:episodeType>trailer", new: ">x</enclosure>\n      <itunes:episodeType>trailer", at: `ep=1`,
			want: one(inPilot + "item[2].enclosure: " + foreignText)},
		{name: "element in text", old: "<title>Pilot</title>", new: "<title>Pilot<b/></title>", at: "<b/>", want: one(inPilot + "item[2].title: " + foreignElement)},
		{name: "element of an unknown item", old: "</channel>", new: "<item><x/></item></channel>", at: "<x/>", want: []string{
			inShow + "item[4]: " + foreignElement,
			inShow + "item[4]: matches no episode of the catalog",
		}},
	})
}

func TestChannel(t *testing.T) {
	t.Parallel()
	const channel = inShow + "channel."
	differs := func(field string) []string { return one(channel + field + ": differs from the catalog") }
	missing := func(field string) []string { return one(channel + field + ": is missing") }
	unwanted := func(field string) []string { return one(channel + field + ": is not expected") }
	inventoried := func(field string) []string { return one(channel + field + ": differs from the inventory") }
	noShow := func(change func(*content.Show)) []setup {
		return []setup{func(c *content.Catalog, _ *inventory.Inventory) { change(&c.Shows[0]) }}
	}
	run(t, valid, []change{
		{name: "title", old: "<title>Example Show</title>\n    <link>", new: "<title>Example show</title>\n    <link>", want: differs("title")},
		{name: "link", old: "<link>https://example.org/show/</link>\n    <description>", new: "<link>https://example.org/show</link>\n    <description>", want: differs("link")},
		{name: "description", old: "<description><![CDATA[<p>About the show</p>]]></description>", new: "", want: missing("description")},
		{name: "blank description", old: "<![CDATA[<p>About the show</p>]]>", new: " &#10; ", want: one(channel + "description: is blank")},
		{name: "language", old: "en-GB", new: "en-gb", want: differs("language")},
		{name: "type", old: ">serial<", new: ">episodic<", want: differs("itunes:type")},
		{name: "copyright", old: "<copyright>2024 Example Studio</copyright>", new: "", want: missing("copyright")},
		{name: "unwanted copyright", setups: noShow(func(s *content.Show) { s.Copyright = "" }), want: unwanted("copyright")},
		{name: "author", old: ">Example Studio</itunes:author>", new: "> Example Studio</itunes:author>", want: differs("itunes:author")},
		{name: "explicit", old: "<itunes:explicit>false</itunes:explicit>\n    <podcast:guid>", new: "<podcast:guid>", want: missing("itunes:explicit")},
		{name: "explicit not stated", setups: noShow(func(s *content.Show) { s.Explicit = nil }), want: unwanted("itunes:explicit")},
		{name: "guid", old: "01234567-89ab", new: "01234567-89AB", want: differs("podcast:guid")},
		{name: "medium", old: "<podcast:medium>podcast</podcast:medium>", new: "", want: missing("podcast:medium")},
		{name: "block", old: "<itunes:explicit>false</itunes:explicit>\n    <podcast:guid>", new: "<itunes:explicit>false</itunes:explicit><itunes:block>Yes</itunes:block><podcast:guid>", want: unwanted("itunes:block")},

		{name: "no owner", setups: noShow(func(s *content.Show) { s.Owner = nil }), want: unwanted("itunes:owner")},
		{name: "owner name", old: ">Ada Example</itunes:name>", new: ">Ada</itunes:name>", want: differs("itunes:owner.itunes:name")},
		{name: "owner email", old: "<itunes:email>ada@example.org</itunes:email>", new: "", want: missing("itunes:owner.itunes:email")},
		{name: "owner gone", old: "<itunes:owner>\n      <itunes:name>Ada Example</itunes:name>\n      <itunes:email>ada@example.org</itunes:email>\n    </itunes:owner>", new: "", want: missing("itunes:owner")},

		{name: "self address", old: `href="https://example.org/show/feed.xml"`, new: `href="https://example.org/feed.xml"`, want: differs("atom:link[1].href")},
		{name: "self type", old: ` type="application/rss+xml"`, new: ` type="application/xml"`, want: one(channel + "atom:link[1].type: differs from the media type of a feed")},
		{name: "no self", old: `<atom:link rel="self" href="https://example.org/show/feed.xml" type="application/rss+xml"></atom:link>`, new: "", want: one(channel + "atom:link: the link of the feed to itself is missing")},
		{name: "two selfs", old: `<atom:link rel="hub" href="https://hub.example.org/">`, new: `<atom:link rel="self"/><atom:link rel="hub" href="https://hub.example.org/">`, want: one(channel + "atom:link[2]: appears more than once")},
		{name: "other rel", old: `<image>`, new: `<atom:link rel="next" href="https://example.org/2"/><image>`, want: unwanted("atom:link[4].rel")},
		{name: "hub address", old: "https://hub.example.org/", new: "https://hub.example.org", want: differs("atom:link[2].href")},
		{name: "hub type", old: `rel="hub" href="https://hub2.example.org/"`, new: `rel="hub" type="text/html" href="https://hub2.example.org/"`, want: unwanted("atom:link[3].type")},
		{name: "hub gone", old: `<atom:link rel="hub" href="https://hub2.example.org/"></atom:link>`, new: "", want: one(channel + "atom:link: a hub is missing")},
		{name: "hub added", old: `<image>`, new: `<atom:link rel="hub" href="https://hub3.example.org/"/><image>`, want: unwanted("atom:link[4]")},

		{name: "image url", old: "<url>https://media.example.org/show.png</url>", new: "<url>https://media.example.org/finale.png</url>", want: inventoried("image.url")},
		{name: "image title", old: "<title>Example Show</title>\n      <link>", new: "<title>Show</title>\n      <link>", want: differs("image.title")},
		{name: "image link", old: "</title>\n      <link>https://example.org/show/</link>", new: "</title>\n      <link>https://example.org/</link>", want: differs("image.link")},
		{name: "itunes image", old: `<itunes:image href="https://media.example.org/show.png">`, new: `<itunes:image href="https://media.example.org/finale.png">`, want: inventoried("itunes:image.href")},
		{name: "no artwork", setups: noShow(func(s *content.Show) { s.Artwork = "" }), want: []string{
			channel + "image: is not expected",
			channel + "itunes:image: is not expected",
			// The pilot has the old artwork of the show, which is its own now.
			inPilot + "item[2].itunes:image: is missing",
		}},
		{name: "artwork gone", old: `<itunes:image href="https://media.example.org/show.png"></itunes:image>`, new: "", want: missing("itunes:image")},

		{name: "category", old: `text="Documentary"`, new: `text="History"`, want: differs("itunes:category[2].itunes:category[1].text")},
		{name: "category order", old: "<category>Technology</category>\n    <category>Society &amp; Culture</category>", new: "<category>Society &amp; Culture</category>\n    <category>Technology</category>",
			want: []string{channel + "category[1]: differs from the catalog", channel + "category[2]: differs from the catalog"}},
		{name: "category gone", old: `<itunes:category text="Technology"></itunes:category>
    <itunes:category`, new: "<itunes:category", want: []string{
			channel + "itunes:category[1].text: differs from the catalog",
			channel + "itunes:category[1].itunes:category[1]: is not expected",
			channel + "itunes:category[1].itunes:category[2]: is not expected",
			channel + "itunes:category[2]: is missing",
		}},
		{name: "repeated plain category", old: "<category>Documentary</category>", new: "<category>Documentary</category><category>Technology</category>", want: unwanted("category[4]")},
		{name: "plain category gone", old: "<category>Documentary</category>", new: "", want: missing("category[3]")},
		{name: "asset gone", setups: []setup{func(_ *content.Catalog, inv *inventory.Inventory) { inv.Assets = inv.Assets[1:] }},
			want: one(channel + "itunes:image: has no asset in the inventory")},
	})
}

func TestItemValues(t *testing.T) {
	t.Parallel()
	const (
		finale  = inFinale + "item[1]."
		pilot   = inPilot + "item[2]."
		second  = inSecond + "item[3]."
		length  = `length="1000"`
		address = `url="http://old.example.org/get?ep=1&amp;f=mp3"`
		date    = ">Wed, 01 May 2024 07:00:00 +0000<"
		urn     = ">urn:example:pilot<"
	)
	inAsset := func(i int, change func(*inventory.Asset)) []setup {
		return []setup{func(_ *content.Catalog, inv *inventory.Inventory) { change(&inv.Assets[i]) }}
	}
	run(t, valid, []change{
		{name: "title", old: "<title>Pilot</title>", new: "<title>Pilot (de)</title>", want: one(pilot + "title: differs from the catalog")},
		{name: "link", old: "show/pilot/</link>", new: "de/pilot/</link>", want: one(pilot + "link: differs from the catalog")},
		{name: "one second off", old: date, new: ">Wed, 01 May 2024 07:00:01 +0000<", want: one(pilot + "pubDate: differs from the catalog")},
		{name: "other offset", old: date, new: ">Wed, 01 May 2024 09:00:00 +0200<", want: one(pilot + "pubDate: differs from the catalog")},
		{name: "wrong weekday", old: date, new: ">Thu, 01 May 2024 07:00:00 +0000<", want: one(pilot + "pubDate: differs from the catalog")},

		{name: "guid", old: urn, new: ">urn:example:Pilot<", want: one(pilot + "guid: differs from the catalog")},
		{name: "space in guid", old: urn, new: "> urn:example:pilot<", want: one(pilot + "guid: differs from the catalog")},
		{name: "no guid", old: pilotGUID, new: "", want: one(pilot + "guid: is missing")},
		{name: "flag removed", old: `<guid isPermaLink="false">urn`, new: "<guid>urn", want: one(pilot + "guid.isPermaLink: is missing")},
		{name: "stated flag removed", old: `<guid isPermaLink="false">https`, new: "<guid>https", want: one(second + "guid.isPermaLink: is missing")},
		{name: "flag added", old: "<guid>https://example.org", new: `<guid isPermaLink="true">https://example.org`, want: one(finale + "guid.isPermaLink: is not expected")},
		{name: "flag flipped", old: `<guid isPermaLink="false">urn`, new: `<guid isPermaLink="true">urn`, want: one(pilot + "guid.isPermaLink: differs from the catalog")},

		{name: "encoding", old: "second%20one", new: "second+one", want: one(second + "enclosure.url: differs from the inventory")},
		{name: "query", old: "ep=1&amp;f=mp3", new: "f=mp3&amp;ep=1", want: one(pilot + "enclosure.url: differs from the inventory")},
		{name: "longer", old: length, new: `length="1001"`, want: one(pilot + "enclosure.length: differs from the inventory")},
		{name: "signed length", old: length, new: `length="+1000"`, want: one(pilot + "enclosure.length: differs from the inventory")},
		{name: "leading zero", old: length, new: `length="01000"`, want: one(pilot + "enclosure.length: differs from the inventory")},
		{name: "no length", old: length, new: "", want: one(pilot + "enclosure.length: is missing")},
		{name: "no size", old: length, new: `length="0"`, setups: inAsset(3, func(a *inventory.Asset) { a.Size = 0 }),
			want: one(pilot + "enclosure.length: has no positive size in the inventory")},
		{name: "media type", old: `length="1000" type="audio/mpeg"`, new: `length="1000" type="audio/x-m4a"`, want: one(pilot + "enclosure.type: differs from the inventory")},
		{name: "no url", old: address, new: "", want: one(pilot + "enclosure.url: is missing")},
		{name: "no enclosure", old: `<enclosure ` + address + ` length="1000" type="audio/mpeg"></enclosure>`, new: "", want: one(inPilot + "item[2].enclosure: is missing")},
		{name: "two enclosures", old: "<itunes:episodeType>trailer", new: "<enclosure/><itunes:episodeType>trailer", want: one(pilot + "enclosure: appears more than once")},
		{name: "same address", old: address, new: `url="HTTPS://Media.example.org:443/second%20%6Fne.mp3#x"`, want: []string{
			pilot + "enclosure.url: differs from the inventory",
			second + "enclosure.url: has the same address as the enclosure of an earlier item",
		}},
		{name: "no audio asset", setups: inAsset(3, func(a *inventory.Asset) { a.Ref = "gone" }), want: one(inPilot + "item[2].enclosure: has no asset in the inventory")},

		{name: "episode type", old: ">trailer</itunes:episodeType>", new: ">full</itunes:episodeType>", want: one(pilot + "itunes:episodeType: differs from the catalog")},
		{name: "season", old: "<itunes:season>2</itunes:season>", new: "<itunes:season>1</itunes:season>", want: one(finale + "itunes:season: differs from the catalog")},
		{name: "episode number", old: "<itunes:episode>3</itunes:episode>", new: "", want: one(finale + "itunes:episode: is missing")},
		{name: "duration", old: ">1800<", new: ">30:00<", want: one(finale + "itunes:duration: differs from the catalog")},
		{name: "unwanted duration", old: ">trailer</itunes:episodeType>", new: ">trailer</itunes:episodeType><itunes:duration>1</itunes:duration>", want: one(pilot + "itunes:duration: is not expected")},
		{name: "explicit", old: ">true</itunes:explicit>", new: ">false</itunes:explicit>", want: one(finale + "itunes:explicit: differs from the catalog")},
		{name: "explicit missing", old: "<itunes:explicit>false</itunes:explicit>\n    </item>", new: "</item>", want: one(pilot + "itunes:explicit: is missing")},

		{name: "podcast season", old: `>2</podcast:season>`, new: `>02</podcast:season>`, want: one(finale + "podcast:season: differs from the catalog")},
		{name: "season name", old: ` name="Second year"`, new: "", want: one(finale + "podcast:season.name: is missing")},
		{name: "no podcast season", old: `<podcast:season name="Second year">2</podcast:season>`, new: "", want: one(inFinale + "item[1].podcast:season: is missing")},
		{name: "display", old: `display="Ch. 3"`, new: `display="Ch. 4"`, want: one(finale + "podcast:episode.display: differs from the catalog")},
		{name: "unwanted podcast episode", old: ">trailer</itunes:episodeType>", new: ">trailer</itunes:episodeType><podcast:episode>1</podcast:episode>", want: one(inPilot + "item[2].podcast:episode: is not expected")},

		{name: "artwork", old: `href="https://media.example.org/finale.png"`, new: `href="https://media.example.org/show.png"`, want: one(finale + "itunes:image.href: differs from the inventory")},
		{name: "artwork gone", old: `<itunes:image href="https://media.example.org/finale.png"></itunes:image>`, new: "", want: one(inFinale + "item[1].itunes:image: is missing")},
		{name: "artwork of the show", old: ">trailer</itunes:episodeType>", new: `>trailer</itunes:episodeType><itunes:image href="https://media.example.org/show.png"/>`, want: one(inPilot + "item[2].itunes:image: is not expected")},

		{name: "chapters address", old: "finale.json", new: "pilot.json", want: one(finale + "podcast:chapters.url: differs from the inventory")},
		{name: "chapters type", old: "application/json+chapters", new: "application/json", want: one(finale + "podcast:chapters.type: differs from the inventory")},
		{name: "chapters gone", old: `<podcast:chapters url="https://media.example.org/finale.json" type="application/json+chapters"></podcast:chapters>`, new: "", want: one(inFinale + "item[1].podcast:chapters: is missing")},
		{name: "http chapters", old: ">trailer</itunes:episodeType>", new: `>trailer</itunes:episodeType><podcast:chapters url="http://media.example.org/pilot.json" type="application/json+chapters"/>`, want: one(inPilot + "item[2].podcast:chapters: is not expected")},

		{name: "rel lost", old: ` rel="captions"`, new: "", want: one(finale + "podcast:transcript[1].rel: is missing")},
		{name: "language", old: `language="de"`, new: `language="en"`, want: one(finale + "podcast:transcript[2].language: differs from the catalog")},
		{name: "transcripts swapped", old: `<podcast:transcript url="https://media.example.org/finale.srt" type="application/x-subrip" language="en" rel="captions"></podcast:transcript>
      <podcast:transcript url="https://media.example.org/finale.html" type="text/html" language="de"></podcast:transcript>`,
			new: `<podcast:transcript url="https://media.example.org/finale.html" type="text/html" language="de"></podcast:transcript>
      <podcast:transcript url="https://media.example.org/finale.srt" type="application/x-subrip" language="en" rel="captions"></podcast:transcript>`,
			want: []string{
				finale + "podcast:transcript[1].url: differs from the inventory",
				finale + "podcast:transcript[1].type: differs from the inventory",
				finale + "podcast:transcript[1].language: differs from the catalog",
				finale + "podcast:transcript[1].rel: is missing",
				finale + "podcast:transcript[2].url: differs from the inventory",
				finale + "podcast:transcript[2].type: differs from the inventory",
				finale + "podcast:transcript[2].language: differs from the catalog",
				finale + "podcast:transcript[2].rel: is not expected",
			}},
		{name: "transcript gone", old: `<podcast:transcript url="https://media.example.org/finale.html" type="text/html" language="de"></podcast:transcript>`, new: "", want: one(inFinale + "item[1].podcast:transcript[2]: is missing")},

		{name: "other text", old: "<![CDATA[<p>The end</p>]]></content:encoded>", new: "<![CDATA[<p>End</p>]]></content:encoded>", want: one(finale + "content:encoded: differs from the description")},
		{name: "no description", old: "<description><![CDATA[<p>The end</p>]]></description>", new: "", want: one(finale + "description: is missing")},
		{name: "no content", old: "<content:encoded><![CDATA[<p>The end</p>]]></content:encoded>", new: "", want: one(finale + "content:encoded: is missing")},
		{name: "blank text", old: "<![CDATA[<p>The end</p>]]>", new: " ", times: 2, want: one(finale + "description: is blank")},
	})
}

func TestMatching(t *testing.T) {
	t.Parallel()
	const unknownItem = `<item><title>Draft</title><link>https://example.org/show/draft/</link><guid>urn:example:draft</guid></item>`
	run(t, valid, []change{
		{name: "missing item", old: itemPilot, new: "", want: one(inPilot + "item: is missing")},
		{name: "draft", old: tail, new: unknownItem + tail, want: one(inShow + "item[4]: matches no episode of the catalog")},
		{name: "repeated item", old: itemPilot, new: itemPilot + itemPilot, want: []string{
			inPilot + "item[3].guid: repeats the GUID of another item",
			inPilot + "item[3].enclosure.url: has the same address as the enclosure of an earlier item",
		}},
		{name: "copied guid", old: ">urn:example:pilot<", new: ">https://example.org/show/finale/<", want: one(inPilot + "item[2].guid: repeats the GUID of another item")},
		{name: "copied guid first", old: "<guid>https://example.org/show/finale/</guid>", new: `<guid isPermaLink="false">urn:example:pilot</guid>`, want: one(inFinale + "item[1].guid: repeats the GUID of another item")},
		{name: "unknown guid and link", old: itemPilot, new: unknownItem, want: []string{
			inShow + "item[2]: matches no episode of the catalog",
			inPilot + "item: is missing",
		}},
		{name: "two items with the link of one episode",
			old: itemPilot,
			new: strings.Replace(itemPilot, ">urn:example:pilot<", ">urn:example:one<", 1) + strings.Replace(itemPilot, ">urn:example:pilot<", ">urn:example:two<", 1),
			want: []string{
				inPilot + "item[2].guid: differs from the catalog",
				inShow + "item[3]: matches no episode of the catalog",
				inShow + "item[3].enclosure.url: has the same address as the enclosure of an earlier item",
			}},
		{name: "tied items swapped", old: itemPilot + itemSecond, new: itemSecond + itemPilot, want: one(inPilot + "item[3]: is out of order")},
		{name: "first item last", old: itemFinale + itemPilot + itemSecond, new: itemPilot + itemSecond + itemFinale, want: one(inFinale + "item[3]: is out of order")},
		{name: "newer in the catalog", setups: []setup{func(c *content.Catalog, _ *inventory.Inventory) {
			e := episodeOf(c, "second")
			e.PublishedAt = e.PublishedAt.Add(1)
		}}, want: one(inSecond + "item[3]: is out of order")},
		{name: "no guid in production", setups: []setup{noGUID("pilot")}, want: one(inPilot + "podcast.guid: is missing in the catalog, and a production feed needs it")},
	})
	run(t, previewFeed(), []change{
		{name: "preview wrong link", old: "show/pilot/</link>", new: "show/draft/</link>", setups: []setup{preview, noGUID("pilot")}, want: one(inPilot + "item[2].link: differs from the catalog")},
		{name: "preview invented guid", old: "show/pilot/</link>", new: "show/pilot/</link><guid>x</guid>", setups: []setup{preview, noGUID("pilot")}, want: one(inPilot + "item[2].guid: is not expected")},
		{name: "preview lost guid", old: `<guid isPermaLink="false">https://old.example.org/?p=12</guid>`, new: "", setups: []setup{preview, noGUID("pilot")}, want: one(inSecond + "item[3].guid: is missing")},
		{name: "preview hub", old: block, new: block + previewHubs, setups: []setup{preview, noGUID("pilot")}, want: []string{
			inShow + "channel.atom:link[2]: is not expected",
			inShow + "channel.atom:link[3]: is not expected",
		}},
		{name: "preview without block", old: block, new: "", setups: []setup{preview, noGUID("pilot")}, want: one(inShow + "channel.itunes:block: is missing")},
	})
}

func TestOtherShow(t *testing.T) {
	t.Parallel()
	catalog, inv := fixture()
	got := New(catalog, inv).Check(&catalog.Shows[1], []byte(valid))
	const other = `show "other-show": `
	compare(t, got, valid, "", []string{
		other + "channel.title: differs from the catalog",
		other + "channel.link: differs from the catalog",
		other + "channel.language: differs from the catalog",
		other + "channel.copyright: is not expected",
		other + "channel.itunes:author: is not expected",
		other + "channel.itunes:type: differs from the catalog",
		other + "channel.itunes:explicit: is not expected",
		other + "channel.podcast:guid: is not expected",
		other + "channel.podcast:medium: is not expected",
		other + "channel.atom:link[1].href: differs from the catalog",
		other + "its feed has 16 more problems that are not listed",
	})
}

func TestLimit(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		extra int
		last  string
	}{
		{10, inShow + "channel: has an element that a feed of this module cannot have here, at line 21"},
		{11, inShow + "its feed has 1 more problem that is not listed"},
		{13, inShow + "its feed has 3 more problems that are not listed"},
	} {
		feed := strings.Replace(valid, "<image>", strings.Repeat("<x/>\n", tc.extra)+"<image>", 1)
		first := check(feed)
		if len(first) != min(tc.extra, limit+1) || first[len(first)-1] != tc.last {
			t.Errorf("%d problems give:\n%s", tc.extra, strings.Join(first, "\n"))
		}
		for range 20 {
			if again := check(feed); !slices.Equal(first, again) {
				t.Fatalf("the report changes:\n%s", strings.Join(again, "\n"))
			}
		}
	}
}

func TestEqualReportsCountOnce(t *testing.T) {
	t.Parallel()
	// More than the limit, all on the line of the image.
	feed := replace(t, valid, "<image>", strings.Repeat("<x/>", limit+2)+"<image>", 1)
	compare(t, check(feed), feed, "<image>", []string{inShow + "channel: " + foreignElement})
}

// occurrence is one element of a feed.
type occurrence struct {
	rule       string // the names from the root, as in the table
	path       string // as in a report
	owner      string
	start, end int64
}

func occurrences(t *testing.T, feed string) []occurrence {
	t.Helper()
	d := xml.NewDecoder(strings.NewReader(feed))
	var out []occurrence
	var open []int // indices into out; the root is not in it
	depth, items := 0, 0
	for {
		start := d.InputOffset()
		token, err := d.Token()
		if err == io.EOF {
			return out
		}
		if err != nil {
			t.Fatal(err)
		}
		switch token := token.(type) {
		case xml.StartElement:
			depth++
			if depth == 1 {
				continue
			}
			o := occurrence{rule: name(token.Name), path: name(token.Name), owner: inShow, start: start}
			if len(open) > 0 {
				parent := out[open[len(open)-1]]
				o.rule, o.path, o.owner = parent.rule+"/"+o.rule, parent.path+"."+o.path, parent.owner
			}
			if o.rule == "channel/item" {
				o.path = fmt.Sprintf("item[%d]", items+1)
				o.owner = []string{inFinale, inPilot, inSecond}[items]
				items++
			}
			open = append(open, len(out))
			out = append(out, o)
		case xml.EndElement:
			depth--
			if depth > 0 {
				out[open[len(open)-1]].end = d.InputOffset()
				open = open[:len(open)-1]
			}
		}
	}
}

// singletons lists the elements of the table that may not be repeated.
func singletons(r rule, at string) []string {
	var out []string
	for name, child := range r.children {
		path := at + name
		if path == "channel/item" {
			child = itemRule
			child.many = true
		}
		if !child.many {
			out = append(out, path)
		}
		out = append(out, singletons(child, path+"/")...)
	}
	return out
}

// Every element of a valid feed is repeated, one at a time. The names that may
// repeat are listed here again, so that the table cannot widen unnoticed.
func TestCardinality(t *testing.T) {
	t.Parallel()
	repeatable := []string{
		"atom:link", "category", "itunes:category", "podcast:person", "podcast:funding",
		"podcast:txt", "podcast:trailer", "podcast:transcript", "item",
	}
	exercised := map[string]bool{}
	for _, tc := range []struct {
		feed   string
		setups []setup
	}{
		{feed: valid},
		{feed: previewFeed(), setups: []setup{preview, noGUID("pilot")}}, // has itunes:block
	} {
		for _, o := range occurrences(t, tc.feed) {
			if slices.Contains(repeatable, o.rule[strings.LastIndex(o.rule, "/")+1:]) {
				continue
			}
			exercised[o.rule] = true
			feed := tc.feed[:o.end] + tc.feed[o.start:o.end] + tc.feed[o.end:]
			want := []string{o.owner + o.path + ": appears more than once"}
			if got := check(feed, tc.setups...); !slices.Equal([]string(got), want) {
				t.Errorf("%s twice gives:\n%s\nwant:\n%s", o.path, strings.Join(got, "\n"), want[0])
			}
		}
	}
	all := singletons(rssRule, "")
	slices.Sort(all)
	for _, path := range all {
		if !exercised[path] {
			t.Errorf("no fixture has %s, so its cardinality is not checked", path)
		}
	}
}

func TestReportsDoNotQuote(t *testing.T) {
	t.Parallel()
	const marker = "SECRET-MARKER"
	// Every name, value and text of the valid feed, and new ones in every place.
	feeds := map[string]string{
		"element":      strings.Replace(valid, "<image>", "<SECRET-MARKER/><image>", 1),
		"namespace":    strings.Replace(valid, "<image>", `<a xmlns="SECRET-MARKER"/><image>`, 1),
		"prefix":       strings.Replace(valid, "<image>", `<SECRET-MARKER:a/><image>`, 1),
		"attribute":    strings.Replace(valid, "<image>", `<image SECRET-MARKER="SECRET-MARKER">`, 1),
		"text":         strings.Replace(valid, "<channel>", "<channel>SECRET-MARKER", 1),
		"root":         "<SECRET-MARKER/>",
		"version":      strings.Replace(valid, `"2.0"`, `"SECRET-MARKER"`, 1),
		"mismatch":     strings.Replace(valid, "</language>", "</SECRET-MARKER>", 1),
		"entity":       strings.Replace(valid, "en-GB", "&SECRET-MARKER;", 1),
		"truncated":    valid[:strings.Index(valid, "</channel>")] + "<SECRET-MARKER",
		"outside":      valid + "SECRET-MARKER",
		"directive":    "<!DOCTYPE SECRET-MARKER>" + valid,
		"instruction":  strings.Replace(valid, "<channel>", `<channel><?xml SECRET-MARKER?>`, 1),
		"encoding":     strings.Replace(valid, "UTF-8", "SECRET-MARKER", 1),
		"declarations": strings.Replace(valid, "<channel>", `<channel xmlns:a="SECRET-MARKER" xmlns:a="SECRET-MARKER">`, 1),
	}
	// What the decoder itself accepts, so that only parse can refuse it.
	for name, feed := range map[string]string{
		"joined attributes": strings.Replace(valid, "<image>", `<image a="SECRET-MARKER"SECRET-MARKER="SECRET-MARKER">`, 1),
		"space reference":   valid + "&#32;<!-- SECRET-MARKER -->",
		"CDATA outside":     valid + "<![CDATA[ ]]><!-- SECRET-MARKER -->",
		"surrogate in text": strings.Replace(valid, "<channel>", "<channel>SECRET-MARKER&#xD800;", 1),
		"surrogate in attribute": strings.Replace(valid, "<image>",
			`<image SECRET-MARKER="SECRET-MARKER&#xD800;">`, 1),
		"reserved namespace": strings.Replace(valid, "<channel>",
			`<channel xmlns:SECRET-MARKER="http://www.w3.org/2000/xmlns/">`, 1),
	} {
		feeds[name] = feed
		if got := check(feed); len(got) != 1 || !strings.Contains(got[0], "is not well-formed XML") {
			t.Errorf("%s gives:\n%s", name, strings.Join(got, "\n"))
		}
	}
	// Each text and attribute value, one at a time.
	for _, pattern := range []string{">([^<>\n]+)<", `="([^"]*)"`, `CDATA\[([^\]]*)\]`} {
		for i, at := range regexp.MustCompile(pattern).FindAllStringSubmatchIndex(valid, -1) {
			feeds[fmt.Sprint(pattern, i)] = valid[:at[2]] + marker + valid[at[3]:]
		}
	}
	for name, feed := range feeds {
		got := strings.Join(check(feed), "\n")
		if strings.Contains(got, marker) {
			t.Errorf("%s: the report quotes the feed:\n%s", name, got)
		}
		if strings.Contains(got, "example.org") || strings.Contains(got, "urn:") {
			t.Errorf("%s: the report has an address or identifier:\n%s", name, got)
		}
	}
}

// quadratic is the plain form of misplaced, which tries every pair of items.
func quadratic(episode []int) []bool {
	length, previous := make([]int, len(episode)), make([]int, len(episode))
	out := make([]bool, len(episode))
	last := -1
	for i, e := range episode {
		if e < 0 {
			continue
		}
		out[i], length[i], previous[i] = true, 1, -1
		for j := range i {
			if episode[j] >= 0 && episode[j] < e && length[j] >= length[i] {
				length[i], previous[i] = length[j]+1, j
			}
		}
		if last < 0 || length[i] > length[last] {
			last = i
		}
	}
	for i := last; i >= 0; i = previous[i] {
		out[i] = false
	}
	return out
}

func misplaced(episode []int) []bool {
	p := &pairing{items: make([]*element, len(episode)), episode: episode}
	return p.misplaced()
}

// permute calls visit with every order of the numbers from i on.
func permute(numbers []int, i int, visit func()) {
	if i == len(numbers) {
		visit()
		return
	}
	for j := i; j < len(numbers); j++ {
		numbers[i], numbers[j] = numbers[j], numbers[i]
		permute(numbers, i+1, visit)
		numbers[i], numbers[j] = numbers[j], numbers[i]
	}
}

// Of several longest runs, the same one as by the plain form must be chosen.
func TestMisplaced(t *testing.T) {
	t.Parallel()
	same := func(episode []int) {
		t.Helper()
		if got, want := misplaced(episode), quadratic(episode); !slices.Equal(got, want) {
			t.Fatalf("%v gives %v, want %v", episode, got, want)
		}
	}
	for n := range 8 {
		numbers := make([]int, n)
		for i := range numbers {
			numbers[i] = i
		}
		permute(numbers, 0, func() {
			// The numbers from paired on stand for items without an episode.
			for paired := range n + 1 {
				episode := slices.Clone(numbers)
				for i, e := range episode {
					if e >= paired {
						episode[i] = -1
					}
				}
				same(episode)
			}
		})
	}
	random := rand.New(rand.NewPCG(1, 2))
	for round := range 3000 {
		episode := random.Perm(1 + random.IntN(200))
		if round%2 == 0 { // nearly in order
			slices.Sort(episode)
			for range random.IntN(8) {
				i, j := random.IntN(len(episode)), random.IntN(len(episode))
				episode[i], episode[j] = episode[j], episode[i]
			}
		}
		for range random.IntN(len(episode)/2 + 1) {
			episode[random.IntN(len(episode))] = -1
		}
		same(episode)
	}
}

// A comparison of every pair of so many items takes minutes, and a search a part
// of a second.
func TestMisplacedLongFeed(t *testing.T) {
	t.Parallel()
	const n, limit = 1_000_000, 10 * time.Second
	ordered := make([]int, n)
	for i := range ordered {
		ordered[i] = i
	}
	reversed := slices.Clone(ordered)
	slices.Reverse(reversed)
	for _, tc := range []struct {
		name    string
		episode []int
		moved   int
	}{{"ordered", ordered, 0}, {"reversed", reversed, n - 1}} {
		start := time.Now()
		out := misplaced(tc.episode)
		took := time.Since(start)
		t.Logf("%s: %v", tc.name, took)
		if took > limit {
			t.Errorf("%s: %d items took %v", tc.name, n, took)
		}
		moved := 0
		for _, m := range out {
			if m {
				moved++
			}
		}
		if moved != tc.moved {
			t.Errorf("%s: %d items are out of order, want %d", tc.name, moved, tc.moved)
		}
	}
}

// A feed states 0 in the tags of the podcast namespace only.
func TestZeroNumbers(t *testing.T) {
	t.Parallel()
	const finale = inFinale + "item[1]."
	zero := []setup{func(c *content.Catalog, _ *inventory.Inventory) {
		for i := range c.Shows[0].Episodes {
			if e := &c.Shows[0].Episodes[i]; e.ID == "finale" {
				e.Season, e.Episode = ref(0), ref(0)
			}
		}
	}}
	feed := valid
	for old, new := range map[string]string{
		"<itunes:season>2</itunes:season>":   "",
		"<itunes:episode>3</itunes:episode>": "",
		`>2</podcast:season>`:                `>0</podcast:season>`,
		`>3</podcast:episode>`:               `>0</podcast:episode>`,
	} {
		feed = replace(t, feed, old, new, 1)
	}
	run(t, feed, []change{
		{name: "valid", setups: zero},
		{name: "iTunes season", old: "<itunes:duration>1800", new: "<itunes:season>0</itunes:season><itunes:duration>1800",
			setups: zero, want: one(finale + "itunes:season: is not expected")},
		{name: "iTunes episode", old: "<itunes:duration>1800", new: "<itunes:episode>0</itunes:episode><itunes:duration>1800",
			setups: zero, want: one(finale + "itunes:episode: is not expected")},
		{name: "no podcast season", old: `<podcast:season name="Second year">0</podcast:season>`, new: "", setups: zero,
			want: one(inFinale + "item[1].podcast:season: is missing")},
		{name: "no podcast episode", old: `<podcast:episode display="Ch. 3">0</podcast:episode>`, new: "", setups: zero,
			want: one(inFinale + "item[1].podcast:episode: is missing")},
	})
}
