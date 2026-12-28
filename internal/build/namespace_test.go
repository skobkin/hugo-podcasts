package build

import (
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"
)

// These tests read the Podcasting 2.0 elements of generated feeds by namespace
// URI and local name. Every expected value is written out.

const podcastSpace = "https://podcastindex.org/namespace/1.0"

// podcastElements has one line for each element of the namespace, in document
// order: its name, its attributes sorted by name and its value.
type podcastElements struct {
	channel []string
	items   []podcastItem
}

type podcastItem struct {
	guid     string
	elements []string
}

func readPodcast(t *testing.T, body string) podcastElements {
	t.Helper()
	var out podcastElements
	var stack []string
	d := xml.NewDecoder(strings.NewReader(body))
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatalf("the feed is not well-formed: %v", err)
		}
		switch e := token.(type) {
		case xml.EndElement:
			stack = stack[:len(stack)-1]
		case xml.StartElement:
			at := strings.Join(stack, "/")
			guid := e.Name == xml.Name{Local: "guid"} && at == "rss/channel/item"
			if e.Name.Space != podcastSpace && !guid {
				stack = append(stack, strings.TrimSpace(e.Name.Space+" "+e.Name.Local))
				if strings.Join(stack, "/") == "rss/channel/item" {
					out.items = append(out.items, podcastItem{})
				}
				continue
			}
			var v struct {
				Text     string     `xml:",chardata"`
				Children []struct{} `xml:",any"`
			}
			if err := d.DecodeElement(&v, &e); err != nil {
				t.Fatal(err)
			}
			if guid {
				out.items[len(out.items)-1].guid = v.Text
				continue
			}
			var attrs []string
			for _, a := range e.Attr {
				attrs = append(attrs, fmt.Sprintf(" %s=%q", strings.TrimSpace(a.Name.Space+" "+a.Name.Local), a.Value))
			}
			slices.Sort(attrs)
			line := e.Name.Local + strings.Join(attrs, "")
			if v.Text != "" {
				line += fmt.Sprintf(" %q", v.Text)
			}
			if len(v.Children) > 0 {
				t.Errorf("%s has child elements", line)
			}
			switch at {
			case "rss/channel":
				out.channel = append(out.channel, line)
			case "rss/channel/item":
				i := &out.items[len(out.items)-1]
				i.elements = append(i.elements, line)
			default:
				t.Errorf("%s is below %s", line, at)
			}
		}
	}
}

// publishedPodcast reads the elements of a feed of a rendered site.
func publishedPodcast(t *testing.T, public, name string) podcastElements {
	t.Helper()
	return readPodcast(t, readFile(t, public+"/"+name))
}

// named returns the lines of the elements with a name.
func named(lines []string, name string) []string {
	var out []string
	for _, l := range lines {
		if l == name || strings.HasPrefix(l, name+" ") {
			out = append(out, l)
		}
	}
	return out
}

func allElements(p podcastElements) []string {
	out := slices.Clone(p.channel)
	for _, i := range p.items {
		out = append(out, i.elements...)
	}
	return out
}

var exampleChannel = []string{
	`guid "5b1f3c8e-7d56-5c51-9f0b-0d6c0c1f7a11"`,
	`medium "podcast"`,
	`locked owner="feeds@example.org" "yes"`,
	`updateFrequency "Sporadically"`,
	`person group="cast" href="https://ada.example.net/" img="https://site.example.org/radio/images/ada.png" role="host" "Ada Example"`,
	`person group="cast" href="https://ada.example.net/" img="https://site.example.org/radio/images/ada.png" role="editor" "Ada Example"`,
	`person group="crew" role="producer" "Brook Sample"`,
	`funding url="https://support.example.com/example-show" "Support the show"`,
	`txt purpose="verify" "0012345"`,
	`trailer length="4113" pubdate="Thu, 01 Feb 2024 09:00:00 +0100" type="audio/mpeg" url="https://media.example.org/shows/example-show/trailer.mp3" "Trailer"`,
	`trailer length="4112" pubdate="Wed, 10 Apr 2024 09:00:00 +0200" season="2" type="audio/mpeg" url="https://media.example.org/shows/example-show/teaser.mp3" "Coming in season two"`,
}

func TestExampleNamespace(t *testing.T) {
	t.Parallel()
	const ccBy = `license url="https://creativecommons.org/licenses/by/4.0/" "cc-by-4.0"`
	public := newSite(t).build()
	for name, want := range map[string]podcastElements{
		exampleFeed: {exampleChannel, []podcastItem{
			{"example-show-0002", []string{
				`season name="Beginnings" "1"`, `episode display="2 and 3" "2"`, ccBy,
				`chapters type="application/json+chapters" url="https://site.example.org/radio/chapters/parts.json"`,
			}},
			{"urn:example:outtakes", []string{`season name="Beginnings" "1"`}},
			{feedBase + "@example-show/episodes/pilot/", []string{
				`season name="Beginnings" "1"`,
				`episode "1"`,
				`person group="cast" href="https://ada.example.net/" img="https://site.example.org/radio/images/ada.png" role="host" "Ada Example"`,
				`person group="crew" href="https://ada.example.net/" img="https://site.example.org/radio/images/ada.png" role="composer" "Ada Example"`,
				`person group="cast" role="guest" "Casey Placeholder"`,
				`license url="https://site.example.org/terms/example-show-1.html" "example-show-terms-1"`,
				`socialInteract protocol="activitypub" uri="https://social.example.net/@exampleshow/1"`,
				`chapters type="application/json+chapters" url="https://site.example.org/radio/chapters/pilot.json"`,
				`transcript language="en" rel="captions" type="application/x-subrip" url="https://site.example.org/radio/texts/pilot.en.srt"`,
				`transcript language="ru" type="application/x-subrip" url="https://site.example.org/radio/texts/pilot.ru.srt"`,
			}},
			{"example-show-trailer", []string{ccBy}},
		}},
		fieldFeed: {[]string{`license "arr"`}, []podcastItem{
			{feedBase + "legacy/dusk.html", nil},
			{"http://old.example.net/?p=12", []string{
				`person role="host" "Brook Sample"`,
				`person href="https://ada.example.net/" img="https://site.example.org/radio/images/ada.png" role="guest" "Ada Example"`,
				`transcript language="en" type="application/x-subrip" url="https://site.example.org/radio/texts/dawn.srt"`,
			}},
		}},
	} {
		equal(t, name, publishedPodcast(t, public, name), want)
	}

	local := publishedPodcast(t, copySite(t, "exampleLocalSite").build(), "show/feed.xml")
	equal(t, "local site", local, podcastElements{nil, []podcastItem{
		{"local-example-0002", nil},
		{"local-example-0001", []string{
			`person img="https://podcast.example.org/show/images/host.png" role="host" "Robin Example"`,
			`chapters type="application/json+chapters" url="https://podcast.example.org/show/chapters/pilot.json"`,
			`transcript language="en" rel="captions" type="text/vtt" url="https://podcast.example.org/show/texts/pilot.vtt"`,
			`transcript language="en" type="application/json" url="https://podcast.example.org/show/texts/pilot.json"`,
		}},
	}})
}

const manyPeople = `
ann:
  name: Ann Example
  names: {ru: Анна Пример}
  url: https://ann.example.net/
  avatar: t/ann.png
bo:
  name: Bo Sample
  names: {ru: Бо Пример}
cy:
  name: Cy Sample
dee:
  name: Dee Sample
eli:
  name: Eli Sample
sam-a:
  name: Sam Twin
sam-b:
  name: Sam Twin
  url: https://sam.example.com/
`

func TestManyCreditsAndTrailers(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("data/podcasts/people.yaml", s.read("data/podcasts/people.yaml")+manyPeople)
	s.write("media/t/ann.png", s.read("media/images/ada.png")+"ann")
	const show = "content/en/many/_index.md"
	s.page(show, "title: Many\ntype: podcast-show\npodcast:\n  id: many")
	s.episodePage("content/en/many/main.md", "main", "2024-03-01T00:00:00Z", `  credits:
    - {person: ann, group: cast, roles: [host, Executive Producer]}
    - {person: sam-a, group: cast, roles: [guest]}
    - {person: sam-a, roles: [Guest]} # the same, because cast is the default
    - {person: sam-b, group: cast, roles: [guest]}
    - {person: bo, group: Audio Post-Production, roles: [Audio Editor, Sound Designer]}
    - {person: cy, group: Creative Direction, roles: [Director]}
    - {person: dee, roles: [Composer]}
    - {person: eli, group: Visuals, roles: [Cover Art Designer]}
    - {person: ann, group: Audio Post-Production, roles: [Audio Editor]}
    - {person: sam-a, roles: [host]}
`, "")
	s.episodePage("content/en/many/tr1.md", "tr1", "2024-01-02T00:00:00Z", "  episodeType: trailer\n", "")
	s.episodePage("content/en/many/tr2.md", "tr2", "2024-01-03T00:00:00+03:00", "  episodeType: trailer\n  season: 2\n", "")
	s.episodePage("content/en/many/tr3.md", "tr3", "2024-01-04T00:00:00Z", "  episodeType: trailer\n", "")
	public := s.build()
	before, beforePodcast := publishedFeed(t, public, "many/feed.xml"), publishedPodcast(t, public, "many/feed.xml")

	s.replace(show, "  id: many\n", `  id: many
  trailers:
    - episode: tr1
    - episode: tr2
    - {episode: tr3, title: Third look, season: 3}
`)
	public = s.build()
	after, afterPodcast := publishedFeed(t, public, "many/feed.xml"), publishedPodcast(t, public, "many/feed.xml")

	equal(t, "GUIDs", guids(after), []string{"guid-main", "guid-tr3", "guid-tr2", "guid-tr1"})
	equal(t, "items with trailers", after.Channel.Items, before.Channel.Items)
	equal(t, "item elements with trailers", afterPodcast.items, beforePodcast.items)
	equal(t, "trailers", named(afterPodcast.channel, "trailer"), []string{
		`trailer length="13" pubdate="Tue, 02 Jan 2024 00:00:00 +0000" type="audio/mpeg" url="https://site.example.org/radio/t/tr1.mp3" "tr1"`,
		`trailer length="13" pubdate="Wed, 03 Jan 2024 00:00:00 +0300" season="2" type="audio/mpeg" url="https://site.example.org/radio/t/tr2.mp3" "tr2"`,
		`trailer length="13" pubdate="Thu, 04 Jan 2024 00:00:00 +0000" season="3" type="audio/mpeg" url="https://site.example.org/radio/t/tr3.mp3" "Third look"`,
	})
	const ann = `href="https://ann.example.net/" img="https://site.example.org/radio/t/ann.png"`
	equal(t, "persons", named(afterPodcast.items[0].elements, "person"), []string{
		`person group="cast" ` + ann + ` role="host" "Ann Example"`,
		`person group="cast" ` + ann + ` role="Executive Producer" "Ann Example"`,
		`person group="cast" role="guest" "Sam Twin"`,
		`person group="cast" href="https://sam.example.com/" role="guest" "Sam Twin"`,
		`person group="Audio Post-Production" role="Audio Editor" "Bo Sample"`,
		`person group="Audio Post-Production" role="Sound Designer" "Bo Sample"`,
		`person group="Creative Direction" role="Director" "Cy Sample"`,
		`person role="Composer" "Dee Sample"`,
		`person group="Visuals" role="Cover Art Designer" "Eli Sample"`,
		`person group="Audio Post-Production" ` + ann + ` role="Audio Editor" "Ann Example"`,
		`person role="host" "Sam Twin"`,
	})

	var audio []string
	for _, a := range s.inventory("production") {
		if strings.HasPrefix(a.Source, "t/tr") {
			audio = append(audio, a.Source)
		}
	}
	slices.Sort(audio)
	equal(t, "trailer audio in the inventory", audio, []string{"t/tr1.mp3", "t/tr2.mp3", "t/tr3.mp3"})
}

func TestNamespaceTranslations(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	translated := publishedPodcast(t, s.build(), exampleFeed)
	equal(t, "channel of a translated show", translated.channel, exampleChannel)
	if err := os.RemoveAll(s.path("content/ru/@example-show")); err != nil {
		t.Fatal(err)
	}
	equal(t, "without translations", publishedPodcast(t, s.build(), exampleFeed), translated)

	// Pages that exist in Russian only, next to an English one.
	const credits = "  credits:\n    - {person: ada, roles: [host]}\n    - {person: brook, roles: [guest]}\n"
	s.page("content/ru/@example-show/_index.md", "title: Примерный подкаст\ntype: podcast-show\npodcast:\n  id: example-show")
	s.episodePage("content/ru/@example-show/episodes/russian.md", "russian", "2024-06-01T00:00:00Z", credits, "")
	s.page("content/ru/solo/_index.md", "title: Соло\ntype: podcast-show\npodcast:\n  id: solo\n  license: {optOut: true}\n"+credits)
	public := s.build()

	const ada = `href="https://ada.example.net/" img="https://site.example.org/radio/images/ada.png"`
	russian := []string{
		`person ` + ada + ` role="host" "Ада Пример"`,
		`person role="guest" "Brook Sample"`, // no Russian name
	}
	mixed := publishedPodcast(t, public, exampleFeed)
	equal(t, "channel", mixed.channel, exampleChannel)
	equal(t, "Russian episode", mixed.items[0].guid, "guid-russian")
	equal(t, "its persons", named(mixed.items[0].elements, "person"), russian)
	equal(t, "English episodes", mixed.items[1:], translated.items)
	equal(t, "Russian show", publishedPodcast(t, public, "ru/solo/feed.xml").channel, russian)
}

// TestTrailerListEdits checks that the inventory keeps the identity of a trailer's
// audio when the list around it changes.
func TestTrailerListEdits(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const show = "content/en/teasers/_index.md"
	for _, id := range []string{"one", "two", "three"} {
		s.write("media/t/"+id+".mp3", "synthetic "+id)
	}
	build := func(ids ...string) (inventory map[string]string, trailers []string) {
		t.Helper()
		list := ""
		for _, id := range ids {
			list += "    - {id: " + id + ", title: " + id + ", date: 2024-04-10T09:00:00+02:00, audio: t/" + id + ".mp3}\n"
		}
		s.page(show, "title: Teasers\ntype: podcast-show\npodcast:\n  id: teasers\n  trailers:\n"+strings.TrimSuffix(list, "\n"))
		trailers = named(publishedPodcast(t, s.build(), "teasers/feed.xml").channel, "trailer")
		inventory = map[string]string{}
		for _, a := range s.inventory("production") {
			if strings.HasPrefix(a.Ref, "show/teasers/") {
				inventory[a.Ref] = a.Source + " " + strings.Join(a.UsedBy, ",")
			}
		}
		return inventory, trailers
	}
	asset := func(id string) string { return "t/" + id + ".mp3 show/teasers/trailer/" + id }
	for _, ids := range [][]string{{"one", "two"}, {"three", "one", "two"}, {"two", "one", "three"}, {"two"}} {
		want := map[string]string{}
		for _, id := range ids {
			want["show/teasers/trailer/"+id] = asset(id)
		}
		inventory, trailers := build(ids...)
		equal(t, strings.Join(ids, ", "), inventory, want)
		for i, id := range ids { // the feed has the written order
			if len(trailers) != len(ids) || !strings.Contains(trailers[i], "/t/"+id+".mp3") {
				t.Errorf("trailers of %q: %q", ids, trailers)
			}
		}
	}
}

// TestFrontMatterForms covers values that YAML and TOML do not keep as strings.
func TestFrontMatterForms(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	show := func(id, extra string) {
		s.page("content/en/"+id+"/_index.md", "title: "+id+"\ntype: podcast-show\npodcast:\n  id: "+id+"\n"+extra)
	}
	forms := []struct{ id, written, want string }{
		{"word-yes", "yes", "yes"},
		{"word-no", "no", "no"},
		{"bool", "true", "yes"},
		{"bool-false", "false", "no"},
		{"quoted", `"no"`, "no"},
	}
	for _, f := range forms {
		show(f.id, "  locked: "+f.written)
	}
	s.write("media/t/yaml.mp3", "synthetic yaml")
	s.write("media/t/toml.mp3", "synthetic toml")
	show("yaml-date", "  trailers:\n    - {id: soon, title: Soon, date: 2024-04-10T09:00:00+02:00, audio: t/yaml.mp3}")
	const tomlShow = "content/en/toml-date/_index.md"
	s.write(tomlShow, `+++
title = "TOML"
type = "podcast-show"
[podcast]
id = "toml-date"
locked = false
[[podcast.trailers]]
id = "soon"
title = "Soon"
date = 2024-04-10T09:00:00-03:30
audio = "t/toml.mp3"
+++
`)
	public := s.build()
	for _, f := range forms {
		equal(t, "locked: "+f.written, named(publishedPodcast(t, public, f.id+"/feed.xml").channel, "locked"), []string{`locked "` + f.want + `"`})
	}
	for id, date := range map[string]string{"yaml-date": "Wed, 10 Apr 2024 09:00:00 +0200", "toml-date": "Wed, 10 Apr 2024 09:00:00 -0330"} {
		name := strings.TrimSuffix(id, "-date")
		equal(t, id, named(publishedPodcast(t, public, id+"/feed.xml").channel, "trailer"), []string{
			`trailer length="14" pubdate="` + date + `" type="audio/mpeg" url="https://site.example.org/radio/t/` + name + `.mp3" "Soon"`,
		})
	}
	equal(t, "TOML locked", named(publishedPodcast(t, public, "toml-date/feed.xml").channel, "locked"), []string{`locked "no"`})

	// A date without a time or an offset gets none invented.
	for _, date := range []string{"2024-04-10T09:00:00", "2024-04-10"} {
		s.replace(tomlShow, "2024-04-10T09:00:00-03:30", date)
		s.fail("toml-date/_index.md", "podcast.trailers[0].date")
		s.replace(tomlShow, "date = "+date+"\n", "date = 2024-04-10T09:00:00-03:30\n")
	}

	original := s.read(dawnFile)
	for _, tc := range []struct {
		added string
		want  []string
	}{
		// YAML reads this as the number 5349.
		{"  txt:\n    - value: 0012345\n", []string{"dawn.md", "txt", "quote"}},
		{"  episode: 1.5\n", []string{"dawn.md", "episode"}},
	} {
		s.write(dawnFile, strings.Replace(original, "  id: dawn\n", "  id: dawn\n"+tc.added, 1))
		s.fail(tc.want...)
	}
}

func TestTrailerOfExcludedEpisode(t *testing.T) {
	t.Parallel()
	const index, owner = "content/en/@example-show/_index.md", "@example-show/_index.md"
	for episode, title := range map[string]string{
		"unreleased": "Unreleased episode", "scheduled": "Scheduled episode", "retired": "Retired episode", "dawn": "",
	} {
		t.Run(episode, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			before := tree(t, s.build())
			s.replace(index, "    - episode: intro\n", "    - episode: "+episode+"\n    - episode: intro\n")
			s.fail(owner, "podcast.trailers[0].episode")
			sameTree(t, "previous site", before, tree(t, s.path("build/podcasts/production/public")))
			if title == "" { // of the other show, which no preview allows either
				o := s.options()
				o.Preview = true
				_, err := Build(o)
				wantError(t, "preview", err, owner, "podcast.trailers[0].episode")
				return
			}
			for name, body := range before {
				for _, private := range []string{marker, title, "private/" + episode} {
					if strings.Contains(name+body, private) {
						t.Errorf("%s of the production site contains %q", name, private)
					}
				}
			}
			trailers := named(publishedPodcast(t, s.ownBuild(ownClock, true), exampleFeed).channel, "trailer")
			if len(trailers) != 3 || !strings.Contains(trailers[0], "/private/"+episode+".mp3") || !strings.HasSuffix(trailers[0], `"`+title+`"`) {
				t.Errorf("preview trailers: %q", trailers)
			}
		})
	}
}

func TestLicenseCoverage(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	licenses := func() (channel []string, items map[string][]string, public string) {
		t.Helper()
		s.log.Reset()
		public = s.build()
		p := publishedPodcast(t, public, fieldFeed)
		items = map[string][]string{}
		for _, i := range p.items {
			if l := named(i.elements, "license"); l != nil {
				items[i.guid] = l
			}
		}
		return named(p.channel, "license"), items, public
	}
	warnings := func() []string {
		var out []string
		for _, l := range strings.Split(s.log.String(), "\n") {
			if strings.HasPrefix(l, "warning:") && strings.Contains(l, "license") {
				out = append(out, l)
			}
		}
		return out
	}
	const dawn, dusk = "http://old.example.net/?p=12", feedBase + "legacy/dusk.html"
	arr := []string{`license "arr"`}

	channel, items, _ := licenses()
	equal(t, "all covered, channel", channel, arr)
	equal(t, "all covered, items", items, map[string][]string{})

	s.episodePage("content/en/field-notes/episodes/open.md", "open", "2024-01-01T00:00:00Z", "  license: {optOut: true}\n", "")
	channel, items, _ = licenses()
	equal(t, "one opted out, channel", channel, []string(nil))
	equal(t, "one opted out, items", items, map[string][]string{dawn: arr, dusk: arr})

	s.replace(dawnFile, "  id: dawn\n", "  id: dawn\n  license: {id: all-rights-reserved, attribution: Example Attribution, exceptions: The jingle is not covered.}\n")
	channel, items, public := licenses()
	equal(t, "exceptions, channel", channel, []string(nil))
	equal(t, "exceptions, items", items, map[string][]string{dusk: arr})
	if w := warnings(); len(w) != 1 || !strings.Contains(w[0], "field-notes/episodes/dawn.md") || !strings.Contains(w[0], "podcast.license.exceptions") {
		t.Errorf("warnings: %q", w)
	}
	for name, texts := range map[string][]string{
		"field-notes/episodes/dawn":              {"Example Attribution", "The jingle is not covered."},
		"@example-show/episodes/getting-started": {"Example Studio and guests", "The theme music is not covered."},
	} {
		section := strings.Join(license(t, page(t, public, name)), "\n")
		for _, text := range texts {
			if !strings.Contains(section, text) {
				t.Errorf("%s does not show %q:\n%s", name, text, section)
			}
		}
	}

	for _, id := range []string{"  identifier: cc-by-4.0\n", "  identifier: arr\n"} {
		s.replace("data/podcasts/licenses.yaml", id, "")
	}
	s.replace(pilotFile, "    terms:\n      identifier: example-show-terms-1\n      url: https://site.example.org/terms/example-show-1.html\n", "")
	_, _, public = licenses()
	for _, name := range []string{exampleFeed, fieldFeed} {
		equal(t, "without identifiers, "+name, named(allElements(publishedPodcast(t, public, name)), "license"), []string(nil))
	}
	equal(t, "without identifiers, warnings", warnings(), []string(nil))
}

func TestPreviewNamespace(t *testing.T) {
	t.Parallel()
	public := newSite(t).ownBuild(ownClock, true)
	equal(t, "channel", publishedPodcast(t, public, exampleFeed).channel, exampleChannel)
	feed := publishedFeed(t, public, exampleFeed)
	equal(t, "block", str(feed.Channel.Block), "Yes")
	// The pilot is public, so a preview announces the same files for it.
	items := publishedPodcast(t, public, exampleFeed).items
	i := slices.IndexFunc(items, func(i podcastItem) bool { return i.guid == feedBase+"@example-show/episodes/pilot/" })
	if i < 0 {
		t.Fatal("the preview feed lacks the pilot")
	}
	equal(t, "tracks of the pilot", slices.Concat(named(items[i].elements, "chapters"), named(items[i].elements, "transcript")), []string{
		`chapters type="application/json+chapters" url="https://site.example.org/radio/chapters/pilot.json"`,
		`transcript language="en" rel="captions" type="application/x-subrip" url="https://site.example.org/radio/texts/pilot.en.srt"`,
		`transcript language="ru" type="application/x-subrip" url="https://site.example.org/radio/texts/pilot.ru.srt"`,
	})
	if strings.Contains(readFile(t, public+"/"+exampleFeed), `rel="hub"`) {
		t.Error("the preview feed announces a hub")
	}
}

// TestServeNamespace is not parallel, because it needs a port.
func TestServeNamespace(t *testing.T) {
	s := newSite(t)
	const source = "source: example-show/"
	s.replace("content/en/@example-show/_index.md", source+"teaser.mp3\n        mode: s3", source+"teaser.mp3\n        mode: local")
	s.replace("content/en/@example-show/episodes/trailer.md", "mode: s3", "mode: local")
	srv := s.serve("")
	_, body := srv.get(srv.base + exampleFeed)
	channel := readPodcast(t, body).channel
	trailers := named(channel, "trailer")
	equal(t, "trailers", len(trailers), 2)
	for i, name := range []string{"trailer.mp3", "teaser.mp3"} {
		address := srv.base + "example-show/" + name
		if i >= len(trailers) || !strings.Contains(trailers[i], `url="`+address+`"`) {
			t.Errorf("trailer %d does not point to %s: %q", i, address, trailers)
		} else if response, _ := srv.get(address); response.StatusCode != http.StatusOK {
			t.Errorf("%s: %s", address, response.Status)
		}
	}
	if p := named(channel, "person"); len(p) == 0 || !strings.Contains(p[0], `img="`+srv.base+`images/ada.png"`) {
		t.Errorf("the avatar does not point to this server: %q", p)
	}
}

// oldFeed is a feed as written before the podcast namespace was added.
const oldFeed = `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:atom="http://www.w3.org/2005/Atom" xmlns:content="http://purl.org/rss/1.0/modules/content/" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd">
  <channel>
    <title>Old</title>
    <link>https://site.example.org/radio/old/</link>
    <description>An old feed.</description>
  </channel>
</rss>
`

func TestVerifyFindsOldAndCurrentFeeds(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	current := readFile(t, public+"/"+fieldFeed)
	put := func(name, body string) {
		t.Helper()
		s.write("build/podcasts/production/public/"+name, body)
	}
	check := func(what, body string) {
		t.Helper()
		put("stray/feed.xml", body)
		wantError(t, what, Verify(s.options(), public), `output file "stray/feed.xml"`, "no show has its feed there")
	}
	check("old format", oldFeed)
	check("moved feed", current)

	// Somebody else's feed that uses the namespace.
	put("stray/feed.xml", `<?xml version="1.0" encoding="UTF-8"?>
<rss version="2.0" xmlns:itunes="http://www.itunes.com/dtds/podcast-1.0.dtd" xmlns:podcast="https://podcastindex.org/namespace/1.0">
  <channel>
    <title>Other</title>
    <podcast:medium>podcast</podcast:medium>
  </channel>
</rss>
`)
	if err := Verify(s.options(), public); err != nil {
		t.Errorf("an unrelated feed: %v", err)
	}

	if err := os.RemoveAll(s.path("content/en/field-notes")); err != nil {
		t.Fatal(err)
	}
	public = s.build()
	check("feed of a removed show", current)
}

// withoutPodcast lists everything of a feed that is not in the namespace.
func withoutPodcast(t *testing.T, body string) []string {
	t.Helper()
	var out []string
	d := xml.NewDecoder(strings.NewReader(body))
	for {
		token, err := d.Token()
		if errors.Is(err, io.EOF) {
			return out
		} else if err != nil {
			t.Fatal(err)
		}
		switch e := token.(type) {
		case xml.StartElement:
			if e.Name.Space != podcastSpace {
				out = append(out, fmt.Sprint(e.Name, e.Attr))
			} else if err := d.Skip(); err != nil {
				t.Fatal(err)
			}
		case xml.EndElement:
			out = append(out, "/")
		case xml.CharData:
			if strings.TrimSpace(string(e)) != "" {
				out = append(out, string(e))
			}
		}
	}
}

func TestNamespaceKeepsTheRestOfTheFeed(t *testing.T) {
	t.Parallel()
	const index = "content/en/@example-show/_index.md"
	full := func() *site {
		s := newSite(t)
		s.replace(pilotFile, "  id: pilot\n", "  id: pilot\n  txt: [{value: item-record}]\n  funding: [{url: \"https://support.example.com/pilot\", text: Thanks}]\n")
		return s
	}
	a, b := full(), full()
	first, second := a.build(), b.build()
	for _, name := range []string{exampleFeed, fieldFeed} {
		equal(t, "another directory, "+name, readFile(t, second+"/"+name), readFile(t, first+"/"+name))
	}

	plain := newSite(t)
	body := plain.read(index)
	from, to := strings.Index(body, "  # The rest is for"), strings.Index(body, "---\nA show")
	if from < 0 || to < from {
		t.Fatal("the fields of the namespace have moved")
	}
	plain.write(index, body[:from]+body[to:])
	plain.replace(mixingFile, "  episodeDisplay: 2 and 3\n", "")
	plain.replace(pilotFile, "    terms:\n      identifier: example-show-terms-1\n      url: https://site.example.org/terms/example-show-1.html\n", "")
	plain.replace(pilotFile, "    protocol: activitypub\n", "")
	for _, id := range []string{"  identifier: cc-by-4.0\n", "  identifier: arr\n"} {
		plain.replace("data/podcasts/licenses.yaml", id, "")
	}
	bare := plain.build()
	for _, name := range []string{exampleFeed, fieldFeed} {
		equal(t, "other elements of "+name, withoutPodcast(t, readFile(t, first+"/"+name)), withoutPodcast(t, readFile(t, bare+"/"+name)))
	}
}

func TestInvalidNamespaceValues(t *testing.T) {
	t.Parallel()
	const index, owner, secret = "content/en/@example-show/_index.md", "@example-show/_index.md", "hunter2"
	for name, tc := range map[string]struct {
		file, old, new string
		want           []string
	}{
		"funding over http": {
			index, "https://support.example.com/example-show", "http://support.example.com/hunter2",
			[]string{owner, "podcast.funding[0].url"},
		},
		"unknown medium": {index, "medium: podcast", "medium: hunter2", []string{owner, "podcast.medium"}},
		"owner with a name": {
			index, "owner: feeds@example.org", "owner: Hunter <hunter2@example.org>",
			[]string{owner, "podcast.locked.owner"},
		},
		"GUID of another version": {
			index, "5b1f3c8e-7d56-5c51-9f0b-0d6c0c1f7a11", "5b1f3c8e-7d56-4c51-9f0b-hunter200000",
			[]string{owner, "podcast.guid"},
		},
		"protocol without a root post": {
			pilotFile, "rootURI: https://social.example.net/@exampleshow/1\n    url: https://social.example.net/web",
			"url: https://social.example.net/hunter2",
			[]string{"@example-show/episodes/getting-started.md", "podcast.discussion.rootURI"},
		},
		"signed address as an episode": {
			index, "    - episode: intro\n", "    - episode: https://media.example.org/a.mp3?X-Amz-Signature=hunter2\n",
			[]string{owner, "podcast.trailers[0].episode"},
		},
		"episode that does not exist": {
			index, "    - episode: intro\n", "    - episode: hunter2\n",
			[]string{owner, "podcast.trailers[0].episode", `show "example-show"`},
		},
		"listed license with spaces as terms": {
			pilotFile, "identifier: example-show-terms-1", `identifier: " CC-BY-4.0 "`,
			[]string{"@example-show/episodes/getting-started.md", "podcast.license.terms.identifier", "public license"},
		},
		"listed license with spaces": {
			"data/podcasts/licenses.yaml", "identifier: cc-by-4.0", `identifier: " CC-BY-4.0 "`,
			[]string{"data/podcasts/licenses", "identifier", "whitespace"},
		},
		// Found when the feed is written, so the owner is the show, not a file.
		"duplicate trailer": {
			index, "    - episode: intro\n", "    - episode: intro\n    - {episode: intro, title: hunter2}\n",
			[]string{`show "example-show"`, "podcast.trailers[1]"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.replace(tc.file, tc.old, tc.new)
			_, err := Build(s.options())
			wantError(t, name, err, tc.want...)
			if err != nil && strings.Contains(err.Error(), secret) {
				t.Errorf("the error repeats the value:\n%v", err)
			}
		})
	}
}
