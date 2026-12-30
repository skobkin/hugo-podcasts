package build

import (
	"crypto/sha256"
	"encoding/base64"
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

// Tests of the show, archive, links, follow and episode pages, as Hugo renders
// them.

var (
	listedEpisode    = regexp.MustCompile(`<li data-podcast-episode="([^"]+)">\s*<a class="podcast-episode-title" href="([^"]*)"`)
	audioElement     = regexp.MustCompile(`<audio [^>]*>`)
	yearHeading      = regexp.MustCompile(`<h2>(\d{4})</h2>|<li data-podcast-episode="([^"]+)">`)
	linkGroup        = regexp.MustCompile(`(?s)<section data-podcast-links="([^"]*)">(.*?)</section>`)
	groupEntry       = regexp.MustCompile(`<li(?: data-podcast-platform="([^"]*)")?><a href="([^"]*)">([^<]*)</a></li>`)
	feedLink         = regexp.MustCompile(`<a [^>]*href="([^"]*)" type="application/rss\+xml" data-podcast-feed>`)
	navigation       = regexp.MustCompile(`(?s)<nav class="podcast-nav"[^>]*>(.*?)</nav>`)
	anchor           = regexp.MustCompile(`<a href="([^"]*)"([^>]*)>([^<]*)</a>`)
	latestLink       = regexp.MustCompile(`href="([^"]*)" data-podcast-latest="([^"]*)"`)
	moduleStyle      = regexp.MustCompile(`<link rel="stylesheet" href="([^"]*/podcasts/podcasts\.[0-9a-f]+\.css)" integrity="([^"]*)">`)
	moduleScript     = regexp.MustCompile(`<script src="([^"]*/podcasts/podcasts\.[0-9a-f]+\.js)" integrity="([^"]*)" defer></script>`)
	technical        = regexp.MustCompile(`(?s)<details class="podcast-technical" data-podcast-technical>.*?</details>`)
	hiddenCopyButton = regexp.MustCompile(`<button [^>]*data-podcast-copy [^>]* hidden>`)
	emptyHeading     = regexp.MustCompile(`</h[1-6]>\s*(?:<ul[^>]*>\s*</ul>\s*)?</section>`)
)

// listed returns the episodes of a list page in the order of the page.
func listed(body string) []string {
	var ids []string
	for _, m := range listedEpisode.FindAllStringSubmatch(body, -1) {
		ids = append(ids, m[1])
	}
	return ids
}

// navigationOf describes the navigation of a show on a page: the label and
// address of each entry, with a mark on the current one.
func navigationOf(body string) []string {
	var entries []string
	for _, m := range anchor.FindAllStringSubmatch(strings.Join(navigation.FindAllString(body, -1), ""), -1) {
		entry := html.UnescapeString(m[3]) + " " + m[1]
		if strings.Contains(m[2], `aria-current="page"`) {
			entry += " (current)"
		}
		entries = append(entries, entry)
	}
	return entries
}

// groups describes the platform and social lists of a page in page order.
func groups(body string) []string {
	var out []string
	for _, section := range linkGroup.FindAllStringSubmatch(body, -1) {
		out = append(out, section[1])
		for _, m := range groupEntry.FindAllStringSubmatch(section[2], -1) {
			out = append(out, strings.TrimSpace(m[1]+" "+m[2]+" "+html.UnescapeString(m[3])))
		}
	}
	return out
}

// noEmptyParts finds headings without anything below them and links that lead
// nowhere.
func noEmptyParts(t *testing.T, public string) {
	t.Helper()
	for name, body := range htmlPages(t, public) {
		for _, found := range []string{emptyHeading.FindString(body), emptyText.FindString(body), emptyList.FindString(body)} {
			if found != "" {
				t.Errorf("%s has an empty part %q", name, found)
			}
		}
		for _, empty := range []string{`href=""`, `src=""`} {
			if strings.Contains(body, empty) {
				t.Errorf("%s has %s", name, empty)
			}
		}
	}
}

// integrityOf expects the file that a tag names, with the digest of the tag, and
// returns its contents.
func integrityOf(t *testing.T, public, base, address, integrity string) string {
	t.Helper()
	name, ok := strings.CutPrefix(address, base)
	if !ok {
		t.Fatalf("%s is not below %s", address, base)
	}
	body := readFile(t, filepath.Join(public, filepath.FromSlash(name)))
	digest := sha256.Sum256([]byte(body))
	equal(t, "integrity of "+address, html.UnescapeString(integrity), "sha256-"+base64.StdEncoding.EncodeToString(digest[:]))
	return body
}

// checkPlayer expects one player, which loads nothing, and a link to the same file.
func checkPlayer(t *testing.T, name, body, address string) {
	t.Helper()
	players := audioElement.FindAllString(body, -1)
	if len(players) != 1 {
		t.Errorf("%s has %d players", name, len(players))
		return
	}
	for _, want := range []string{" controls ", ` preload="none"`, ` src="` + address + `"`, ` aria-label="`} {
		if !strings.Contains(players[0], want) {
			t.Errorf("%s: the player lacks %s: %s", name, want, players[0])
		}
	}
	if strings.Contains(players[0], "autoplay") {
		t.Errorf("%s: the player starts by itself", name)
	}
	if !strings.Contains(body, `<a href="`+address+`" data-podcast-asset=`) {
		t.Errorf("%s has no link to %s", name, address)
	}
}

func TestPagesOfTwoShows(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.page("content/en/field-notes/all.md", "title: Every note\ntype: podcast-archive")
	s.replace("content/en/field-notes/_index.md", "  spokenLanguages: [en]\n", `  spokenLanguages: [en]
  platforms:
    - {name: "Zeta <Player>", url: "https://zeta.example.com/field-notes", platform: zeta-unknown}
    - {name: Alpha, url: "https://alpha.example.com/field-notes"}
  social:
    - {name: Field Social, url: "https://social.example.org/@fieldnotes"}
`)
	public := s.build()
	assets := s.inventory("production")
	const (
		show    = radioBase + "@example-show/"
		ru      = radioBase + "ru/@example-show/"
		feed    = show + "feed.xml"
		episode = "@example-show/episodes/getting-started"
	)
	ids := []string{"mixing", "outtakes", "pilot", "intro"}

	t.Run("archives", func(t *testing.T) {
		equal(t, "example show", listed(page(t, public, "@example-show/episodes")), ids)
		equal(t, "Russian", listed(page(t, public, "ru/@example-show/episodes")), ids)
		equal(t, "field notes", listed(page(t, public, "field-notes/all")), []string{"dusk", "dawn"})
		equal(t, "field notes show", listed(page(t, public, "field-notes")), []string{"dusk", "dawn"})
		for _, name := range []string{"@example-show", "@example-show/episodes", "ru/@example-show/episodes", "field-notes/all"} {
			body := page(t, public, name)
			for _, unwanted := range []string{"<audio", "<video", "<iframe", "data-podcast-chapters", "data-podcast-transcript", ".mp3", ".srt"} {
				// The technical details of the show name no episode file.
				if strings.Contains(body, unwanted) {
					t.Errorf("the list on %s has %s", name, unwanted)
				}
			}
		}
		if body := page(t, public, "@example-show/episodes"); strings.Contains(body, "<img") {
			t.Error("the archive loads images")
		}
	})

	t.Run("links of each show", func(t *testing.T) {
		example := []string{
			"platforms",
			"example-directory https://directory.example.com/shows/example-show Example Directory",
			"https://player.example.com/example-show Another player",
			"social",
			"https://social.example.net/@exampleshow Example Social",
		}
		field := []string{
			"platforms",
			"zeta-unknown https://zeta.example.com/field-notes Zeta <Player>",
			"https://alpha.example.com/field-notes Alpha",
			"social",
			"https://social.example.org/@fieldnotes Field Social",
		}
		for name, want := range map[string][]string{
			"@example-show": example, "ru/@example-show": example, "@example-show/links": example, "field-notes": field,
		} {
			equal(t, name, groups(page(t, public, name)), want)
		}
		for name, want := range map[string]string{
			"@example-show": feed, "ru/@example-show": feed, "@example-show/links": feed,
			"field-notes": radioBase + "feeds/field-notes.xml",
		} {
			var got []string
			for _, m := range feedLink.FindAllStringSubmatch(page(t, public, name), -1) {
				got = append(got, m[1])
			}
			equal(t, "feed link of "+name, got, []string{want})
			if !strings.Contains(page(t, public, name), "<code>"+want+"</code>") {
				t.Errorf("%s does not show the address of the feed", name)
			}
		}
		for name, body := range htmlPages(t, public) {
			if strings.HasPrefix(name, "field-notes/") && (strings.Contains(body, `data-podcast-show="example-show"`) || strings.Contains(body, "data-podcast-follow")) {
				t.Errorf("%s has parts of the other show", name)
			}
		}
	})

	t.Run("navigation and translations", func(t *testing.T) {
		full := func(current string) []string {
			entries := []string{"Show " + show, "Episodes " + show + "episodes/", "Links " + show + "links/", "Follow " + show + "follow/"}
			for i, e := range entries {
				if strings.HasPrefix(e, current+" ") {
					entries[i] += " (current)"
				}
			}
			return entries
		}
		equal(t, "show", navigationOf(page(t, public, "@example-show")), full("Show"))
		equal(t, "archive", navigationOf(page(t, public, "@example-show/episodes")), full("Episodes"))
		equal(t, "links", navigationOf(page(t, public, "@example-show/links")), full("Links"))
		equal(t, "follow", navigationOf(page(t, public, "@example-show/follow")), full("Follow"))
		// There is no Russian links page, so nothing leads to the English one.
		equal(t, "Russian show", navigationOf(page(t, public, "ru/@example-show")),
			[]string{"О подкасте " + ru + " (current)", "Выпуски " + ru + "episodes/", "Федиверс " + ru + "follow/"})
		equal(t, "no optional pages of this kind", navigationOf(page(t, public, "field-notes")),
			[]string{"Show " + radioBase + "field-notes/ (current)", "Episodes " + radioBase + "field-notes/all/"})
		for name, body := range htmlPages(t, public) {
			if strings.HasPrefix(name, "ru/") && strings.Contains(body, `href="`+show+`links/"`) {
				t.Errorf("%s links the untranslated links page", name)
			}
		}

		body := page(t, public, "ru/"+episode)
		for _, want := range []string{
			`<a href="` + ru + `" data-podcast-show="example-show">Примерный подкаст</a>`,
			`<a href="` + ru + `episodes/">Выпуски</a>`, ">Слушать</h2>", ">Технические сведения</summary>",
		} {
			if !strings.Contains(body, want) {
				t.Errorf("the Russian episode lacks %s", want)
			}
		}
		// An episode without a translation is marked in the list.
		want := `href="` + show + `episodes/part-one-and-two/" lang="en-GB" hreflang="en-GB">Parts one and two</a>`
		if !strings.Contains(page(t, public, "ru/@example-show"), want) {
			t.Errorf("the Russian show lacks %s", want)
		}
		// The recording is the same, and so is the feed.
		checkPlayer(t, "ru/"+episode, body, assets["episode/example-show/pilot/audio"].EffectiveURL)
		if _, err := os.Stat(filepath.Join(public, "ru/@example-show/feed.xml")); err == nil {
			t.Error("the translation has a feed of its own")
		}
		equal(t, "items", len(publishedFeed(t, public, "@example-show/feed.xml").Channel.Items), len(ids))
	})

	t.Run("players", func(t *testing.T) {
		for name, ref := range map[string]string{
			episode: "episode/example-show/pilot/audio", // a legacy URL
			"@example-show/episodes/part-one-and-two": "episode/example-show/mixing/audio", // S3
			"field-notes/episodes/dawn":               "episode/field-notes/dawn/audio",    // local
		} {
			checkPlayer(t, name, page(t, public, name), assets[ref].EffectiveURL)
		}
		if got := assets["episode/field-notes/dawn/audio"]; got.EffectiveURL != radioBase+"field-notes/dawn.mp3" {
			t.Errorf("local audio is at %s", got.EffectiveURL)
		}
		for name, body := range htmlPages(t, public) {
			if n := len(audioElement.FindAllString(body, -1)); n > 0 && !strings.Contains(body, "data-podcast-episode-page") {
				t.Errorf("%s has %d players", name, n)
			}
		}
	})

	t.Run("technical details", func(t *testing.T) {
		body := page(t, public, episode)
		details := technical.FindString(body)
		audio := assets["episode/example-show/pilot/audio"]
		for _, want := range []string{
			`<time datetime="2024-03-01T09:00:00&#43;01:00">`,
			"<code data-podcast-guid>" + radioBase + "@example-show/episodes/pilot/</code>",
			`data-podcast-permalink="null"`, `data-podcast-explicit="false"`, `data-podcast-effective-explicit="false"`,
			"<code data-podcast-discussion-root>https://social.example.net/@exampleshow/1</code>",
			"<dd data-podcast-mime>audio/mpeg</dd>", "<dd data-podcast-size>" + strconv.FormatInt(audio.Size, 10) + "</dd>",
			"<code data-podcast-digest>" + audio.Digest + "</code>", "<dd>Example Studio</dd>",
		} {
			if !strings.Contains(details, want) {
				t.Errorf("the details lack %s", want)
			}
		}
		for _, hook := range []string{"data-podcast-guid", "data-podcast-digest", "data-podcast-size", "data-podcast-mime"} {
			if strings.Count(body, hook) != strings.Count(details, hook) {
				t.Errorf("%s is outside the details", hook)
			}
		}
		for name, body := range htmlPages(t, public) {
			for _, private := range []string{"studio@example.org", "feeds@example.org", "0012345"} {
				if strings.Contains(body, private) {
					t.Errorf("%s has %s", name, private)
				}
			}
		}
	})

	t.Run("style and script", func(t *testing.T) {
		withScript := map[string]bool{
			"@example-show/index.html": true, "ru/@example-show/index.html": true,
			"@example-show/follow/index.html": true, "ru/@example-show/follow/index.html": true,
		}
		for name, body := range htmlPages(t, public) {
			if !strings.Contains(body, "<main") {
				continue // an alias
			}
			style, script := moduleStyle.FindStringSubmatch(body), moduleScript.FindStringSubmatch(body)
			if own := strings.Contains(body, `<article class="podcast"`); (style != nil) != own {
				t.Errorf("%s: module page %t, has the style %t", name, own, style != nil)
			}
			// Hidden until the script has found that it can copy.
			if hiddenCopyButton.MatchString(body) != withScript[name] {
				t.Errorf("%s: the copy button is missing, unwanted or shown without the script", name)
			}
			if (script != nil) != withScript[name] || strings.Contains(body, "data-podcast-copy ") != withScript[name] {
				t.Errorf("%s: wrong choice about the script", name)
			}
			if style != nil {
				got := integrityOf(t, public, "/radio/", style[1], style[2])
				equal(t, "published style", got, readFile(t, filepath.Join(repository, "assets/podcasts/podcasts.css")))
			}
			if script != nil {
				got := integrityOf(t, public, "/radio/", script[1], script[2])
				equal(t, "published script", got, readFile(t, filepath.Join(repository, "assets/podcasts/podcasts.js")))
			}
		}
	})

	t.Run("links", func(t *testing.T) {
		checkLinks(t, public, assets)
		noEmptyParts(t, public)
	})

	// Last, because it removes pages.
	t.Run("verify", func(t *testing.T) {
		for name, owner := range map[string]string{
			"@example-show/episodes": `the archive of show "example-show"`,
			"@example-show/links":    `the links of show "example-show"`,
			"@example-show/follow":   `the follow instructions of show "example-show"`,
		} {
			file := filepath.Join(public, filepath.FromSlash(name), "index.html")
			body := readFile(t, file)
			if err := os.Remove(file); err != nil {
				t.Fatal(err)
			}
			wantError(t, "Verify without "+name, Verify(s.options(), public), owner, "was not rendered")
			if err := os.WriteFile(file, []byte(body), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	})
}

func TestArchiveAndLists(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	show := func(id, extra string) {
		s.page("content/en/"+id+"/_index.md", "title: Show "+id+"\ntype: podcast-show\npodcast:\n  id: "+id+"\n"+extra)
	}
	companion := func(name, pageType string) {
		s.page("content/en/"+name+".md", "title: "+name+"\ntype: "+pageType)
	}
	long := strings.Repeat("LONG-DESCRIPTION ", 200)
	show("years", "  seasons: [{number: 0, name: Specials}]")
	s.page("content/en/years/episodes/_index.md", "title: All of them\ntype: podcast-archive\noutputs: [html]")
	for name, e := range map[string]struct{ date, extra string }{
		"zero":    {"2023-05-01T00:00:00Z", "  season: 0\n  episode: 0\n  duration: 3725\n"},
		"shown":   {"2023-05-01T00:00:00Z", "  episode: 7\n  episodeDisplay: 7 and a half\n  duration: 59\ndescription: " + long + "\n"},
		"bonus":   {"2024-01-01T00:00:00Z", "  episodeType: bonus\n  explicit: true\n"},
		"teaser":  {"2024-02-01T00:00:00Z", "  episodeType: trailer\n  explicit: false\n"},
		"plain":   {"2024-03-01T00:00:00Z", "  duration: 60\n"},
		"newest":  {"2025-01-01T00:00:00Z", "  duration: 7200\n"},
		"hidden":  {"2025-02-01T00:00:00Z", "draft: true\n"},
		"planned": {"2099-01-01T00:00:00Z", ""},
	} {
		s.episodePage("content/en/years/episodes/"+name+".md", name, e.date, e.extra, "")
	}
	show("six", `  platforms:
    - {name: Player, url: "https://player.example.com/six"}
  social:
    - {name: Social, url: "https://social.example.net/@six"}
`)
	for i := 1; i <= 6; i++ {
		id := "n" + strconv.Itoa(i)
		s.episodePage("content/en/six/"+id+".md", id, "2024-01-0"+strconv.Itoa(i)+"T00:00:00Z", "", "")
	}
	show("empty", "")
	companion("empty/archive", "podcast-archive")
	companion("empty/links", "podcast-links")
	public := s.build()
	const base = radioBase
	all := []string{"newest", "plain", "teaser", "bonus", "shown", "zero"}

	t.Run("order and years", func(t *testing.T) {
		var got []string
		for _, m := range yearHeading.FindAllStringSubmatch(page(t, public, "years/episodes"), -1) {
			got = append(got, m[1]+m[2])
		}
		// "shown" and "zero" have the same date; their IDs decide.
		equal(t, "archive", got, []string{"2025", "newest", "2024", "plain", "teaser", "bonus", "2023", "shown", "zero"})
	})

	t.Run("entries", func(t *testing.T) {
		body := page(t, public, "years/episodes")
		entries := map[string]string{}
		for _, m := range regexp.MustCompile(`(?s)<li data-podcast-episode="([^"]+)">(.*?)</li>`).FindAllStringSubmatch(body, -1) {
			facts := regexp.MustCompile(`(?s)<p class="podcast-facts">(.*?)</p>`).FindStringSubmatch(m[2])
			text := regexp.MustCompile(`<[^>]*>`).ReplaceAllString(facts[1], "")
			entries[m[1]] = strings.Join(strings.Fields(html.UnescapeString(text)), " ")
		}
		equal(t, "entries", entries, map[string]string{
			"newest": "1 January 2025 · 2 h",
			"plain":  "1 March 2024 · 1 min",
			"teaser": "1 February 2024 · Trailer",
			"bonus":  "1 January 2024 · Bonus · Explicit",
			"shown":  "1 May 2023 · 59 s · Episode 7 and a half",
			"zero":   "1 May 2023 · 1 h 2 min · Season 0 (Specials) · Episode 0",
		})
		if !strings.Contains(body, `<time datetime="PT3725S" data-podcast-duration>`) {
			t.Error("the exact duration is lost")
		}
		for _, name := range []string{"years", "years/episodes"} {
			if strings.Contains(page(t, public, name), "LONG-DESCRIPTION") {
				t.Errorf("%s repeats a description", name)
			}
		}
		for name, body := range htmlPages(t, public) {
			if strings.Contains(body, "years/episodes/hidden") || strings.Contains(body, "years/episodes/planned") {
				t.Errorf("%s links an unpublished episode", name)
			}
		}
	})

	t.Run("show pages", func(t *testing.T) {
		latest := func(name string) []string {
			var out []string
			for _, m := range latestLink.FindAllStringSubmatch(page(t, public, name), -1) {
				out = append(out, m[2]+" "+m[1])
			}
			return out
		}
		more := `<a href="` + base + `years/episodes/">All episodes (6)</a>`
		body := page(t, public, "years")
		equal(t, "five newest", listed(body), all[:5])
		if !strings.Contains(body, more) {
			t.Errorf("the show lacks %s", more)
		}
		equal(t, "latest", latest("years"), []string{"newest " + base + "years/episodes/newest/"})
		body = page(t, public, "six")
		equal(t, "without an archive", listed(body), []string{"n6", "n5", "n4", "n3", "n2", "n1"})
		if strings.Contains(body, "podcast-more") || navigationOf(body) != nil {
			t.Error("the show without pages leads to some")
		}
		equal(t, "latest without an archive", latest("six"), []string{"n6 " + base + "six/n6/"})
		// All episodes are listed, so the players to subscribe with come first.
		platforms := strings.Index(body, `data-podcast-links="platforms"`)
		if platforms < 0 || platforms > strings.Index(body, "<li data-podcast-episode=") {
			t.Error("the platforms do not come before the episodes")
		}
		if strings.Index(body, `data-podcast-links="social"`) < strings.LastIndex(body, "<li data-podcast-episode=") {
			t.Error("the social profiles come before the episodes")
		}
	})

	t.Run("empty show", func(t *testing.T) {
		for _, name := range []string{"empty", "empty/archive"} {
			body := page(t, public, name)
			if !strings.Contains(body, "There are no episodes yet.") || strings.Contains(body, "podcast-episodes") || strings.Contains(body, "data-podcast-latest") || strings.Contains(body, "All episodes (") {
				t.Errorf("%s does not say that there are no episodes, or has a list or a link", name)
			}
		}
		body := page(t, public, "empty/links")
		if len(feedLink.FindAllString(body, -1)) != 1 || groups(body) != nil || strings.Contains(body, "data-podcast-follow") {
			t.Error("the links page of the empty show should have the feed only")
		}
		checkLinks(t, public, s.inventory("production"))
		noEmptyParts(t, public)
	})

	t.Run("preview", func(t *testing.T) {
		o := s.options()
		o.Preview = true
		preview, err := Build(o)
		if err != nil {
			t.Fatalf("%v\n%s", err, &s.log)
		}
		equal(t, "archive", listed(page(t, preview, "years/episodes")), append([]string{"planned", "hidden"}, all...))
		if !strings.Contains(page(t, preview, "years"), "All episodes (8)") {
			t.Error("the preview does not count its episodes")
		}
	})
}

func TestOptionalPages(t *testing.T) {
	t.Parallel()

	t.Run("none", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		for _, name := range []string{
			"content/en/@example-show/episodes/_index.md", "content/ru/@example-show/episodes/_index.md",
			"content/en/@example-show/links.md", "content/en/@example-show/follow.md", "content/ru/@example-show/follow.md",
		} {
			if err := os.Remove(s.path(name)); err != nil {
				t.Fatal(err)
			}
		}
		public := s.build()
		for name, body := range htmlPages(t, public) {
			if navigation.MatchString(body) || strings.Contains(body, "All episodes") || strings.Contains(body, "How to follow") {
				t.Errorf("%s leads to a page that does not exist", name)
			}
		}
		// The show page has it all.
		body := page(t, public, "@example-show")
		equal(t, "episodes", listed(body), []string{"mixing", "outtakes", "pilot", "intro"})
		for _, want := range []string{"<code data-podcast-handle>@example_show@social.example.net</code>", `<a href="https://www.example.net/@example_show">`, "<ol>", "data-podcast-feed"} {
			if !strings.Contains(body, want) {
				t.Errorf("the show lacks %s", want)
			}
		}
		checkLinks(t, public, s.inventory("production"))
		noEmptyParts(t, public)
	})

	t.Run("own paths and an ordinary page", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		for _, name := range []string{"content/en/@example-show/links.md", "content/en/@example-show/follow.md", "content/ru/@example-show/follow.md"} {
			if err := os.Remove(s.path(name)); err != nil {
				t.Fatal(err)
			}
		}
		s.page("content/en/@example-show/where.md", "title: Where\ntype: podcast-links\nurl: /listen/here/")
		s.page("content/en/@example-show/links.md", "title: Our own page")
		public := s.build()
		if body := page(t, public, "@example-show/links"); strings.Contains(body, `class="podcast`) || moduleStyle.MatchString(body) || !strings.Contains(body, "Our own page") {
			t.Error("the module has changed an ordinary page")
		}
		body := page(t, public, "listen/here")
		// Without a follow page the links page has the complete instructions.
		if !strings.Contains(body, "<ol>") || !moduleScript.MatchString(body) || strings.Contains(body, "How to follow") {
			t.Error("the links page lacks the instructions or their script")
		}
		if !strings.Contains(strings.Join(navigationOf(page(t, public, "@example-show")), "\n"), "Links "+radioBase+"listen/here/") {
			t.Error("the show does not lead to the page")
		}
		checkLinks(t, public, s.inventory("production"))
	})

	t.Run("conflict", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		s.replace("content/en/@example-show/links.md", "type: podcast-links", "type: podcast-links\nurl: /about/")
		s.fail("/about/index.html", "about.md", "@example-show/links.md")
	})
}

// TestImportedText follows a plain description, as an importer writes it, to the
// page and the feed, and authored content beside it.
func TestImportedText(t *testing.T) {
	t.Parallel()
	const text = "<script>alert('x')</script> \"quoted\" & more\n{{< x >}} and {{ . }}\n[link](javascript:alert(1)) <a href=\"javascript:alert(2)\">a</a>"
	s := newSite(t)
	s.episodePage("content/en/field-notes/episodes/imported.md", "imported", "2024-06-01T00:00:00Z",
		"description: "+strconv.Quote(text)+"\n", "")
	s.episodePage("content/en/field-notes/episodes/authored.md", "authored", "2024-06-02T00:00:00Z",
		"description: NOT-SHOWN\n", "**Bold** [there](https://there.example.org/) {{< note >}}")
	s.write("layouts/_shortcodes/note.html", "<em>from a shortcode</em>")
	s.write("layouts/_markup/render-link.html", `<a class="hooked" href="{{ .Destination }}">{{ .Text }}</a>`)
	public := s.build()

	body := page(t, public, "field-notes/episodes/imported")
	found := regexp.MustCompile(`(?s)<p class="podcast-description" data-podcast-description>(.*?)</p>`).FindStringSubmatch(body)
	if found == nil {
		t.Fatal("the page has no description")
	}
	equal(t, "page text", html.UnescapeString(found[1]), text)
	items := publishedFeed(t, public, "feeds/field-notes.xml")
	item := items.item(t, "guid-imported")
	equal(t, "feed text", html.UnescapeString(str(item.Description)), text)
	for where, got := range map[string]string{"page": found[1], "feed": str(item.Description), "content": str(item.Content)} {
		if strings.Contains(got, "<") {
			t.Errorf("the %s has markup: %s", where, got)
		}
	}
	if strings.Contains(body, "<script>alert") || strings.Contains(body, `href="javascript`) {
		t.Error("the page has active content")
	}

	authored := page(t, public, "field-notes/episodes/authored")
	for _, want := range []string{"<strong>Bold</strong>", `<a class="hooked" href="https://there.example.org/">there</a>`, "<em>from a shortcode</em>"} {
		if !strings.Contains(authored, want) {
			t.Errorf("the authored page lacks %s", want)
		}
	}
	if strings.Contains(authored, "NOT-SHOWN") {
		t.Error("the description is shown beside the content")
	}

	// Nothing of the interface gets into a feed.
	for _, name := range []string{"feeds/field-notes.xml", "@example-show/feed.xml"} {
		feed := readFile(t, filepath.Join(public, filepath.FromSlash(name)))
		for _, unwanted := range []string{"Technical details", "RSS feed", "Follow in the Fediverse", "Copy handle", "How to follow", "All episodes", "data-podcast", "@example_show@", `class="podcast`} {
			if strings.Contains(feed, unwanted) {
				t.Errorf("%s has %s", name, unwanted)
			}
		}
	}
}

func TestUnsafeLinksFailTheBuild(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ file, old, field string }{
		"platform":   {"content/en/@example-show/_index.md", "https://player.example.com/example-show", "podcast.platforms[1].url"},
		"social":     {"content/en/@example-show/_index.md", "https://social.example.net/@exampleshow", "podcast.social[0].url"},
		"discussion": {pilotFile, "https://social.example.net/web/threads?id=1&view=full", "podcast.discussion.url"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.replace(tc.file, "url: "+tc.old, `url: "javascript:alert(1)"`)
			s.fail(tc.field, "http")
		})
	}
}

// TestThemeWithoutHead uses the module in a theme that does not include
// podcasts/head.html, then with it and an own style, under another address.
func TestThemeWithoutHead(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("layouts/baseof.html", `<!DOCTYPE html><html lang="{{ site.Language.Locale }}"><head><title>{{ .Title }}</title></head><body><main>{{ block "main" . }}{{ end }}</main></body></html>`)
	public := s.build()
	for name, body := range htmlPages(t, public) {
		if strings.Contains(body, "<link rel=\"stylesheet\"") || strings.Contains(body, "<script") {
			t.Errorf("%s loads something by itself", name)
		}
	}
	checkPlayer(t, "dawn", page(t, public, "field-notes/episodes/dawn"), radioBase+"field-notes/dawn.mp3")

	const own = ".podcast { color: inherit; }\n"
	s.replace("layouts/baseof.html", "</title>", `</title>{{ partial "podcasts/head.html" . }}`)
	s.write("assets/podcasts/podcasts.css", own)
	o := s.options()
	o.BaseURL = "https://other.example.net/a/b/"
	public, err := Build(o)
	if err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	for _, name := range []string{"about", "ru/about"} {
		if body := page(t, public, name); strings.Contains(body, "stylesheet") || strings.Contains(body, "<script") {
			t.Errorf("the ordinary page %s has a style or script", name)
		}
	}
	body := page(t, public, "@example-show")
	style, script := moduleStyle.FindStringSubmatch(body), moduleScript.FindStringSubmatch(body)
	if style == nil || script == nil {
		t.Fatal("the show lacks the style or the script")
	}
	equal(t, "own style", integrityOf(t, public, "/a/b/", style[1], style[2]), own)
	integrityOf(t, public, "/a/b/", script[1], script[2])
}

func TestPagesWithOldStrings(t *testing.T) {
	t.Parallel()
	added := []string{
		"listen", "audio_link", "latest", "rss", "feed_address", "show_navigation", "nav_show", "nav_links", "nav_follow",
		"all_episodes", "no_episodes", "number", "explicit_badge", "duration_h", "duration_min", "duration_s",
		"size_b", "size_kb", "size_mb", "size_gb", "captions", "follow_title", "follow_profile", "follow_step_copy",
		"follow_step_paste", "follow_step_open", "follow_how", "copy", "copy_done", "copy_failed", "about", "technical",
		"player", "player_play", "player_pause", "player_replay", "player_retry", "player_back", "player_forward",
		"player_speed", "player_rate", "player_mute", "player_unmute", "player_volume", "player_seek",
		"player_position", "player_full", "player_loading", "player_slow", "player_blocked", "player_network",
		"player_failed", "player_unseekable", "player_hours", "player_minutes", "player_seconds",
	}
	s := newSite(t)
	config := strings.Replace(s.read("hugo.toml"), `defaultContentLanguage = "en"`, `defaultContentLanguage = "de"`, 1)
	s.write("hugo.toml", strings.Replace(config, "[languages.en]", "[languages.de]", 1))
	old := s.read("../i18n/en.toml")
	for _, name := range added {
		block := regexp.MustCompile(`(?m)^\[podcasts_` + name + `\]\n(?:[a-z]+ = .*\n)+`)
		if !block.MatchString(old) {
			t.Fatalf("en.toml has no podcasts_%s", name)
		}
		old = block.ReplaceAllString(old, "")
	}
	s.write("i18n/de.toml", old)
	if _, err := Build(s.options()); err == nil {
		t.Fatal("the build succeeded without the strings of the pages")
	}
	log := s.log.String()
	_, report, found := strings.Cut(log, `missing for the language "de": `)
	if !found {
		t.Fatalf("no report:\n%s", log)
	}
	report, _, _ = strings.Cut(report, ";")
	for _, name := range added {
		if !strings.Contains(report+",", "podcasts_"+name+",") {
			t.Errorf("podcasts_%s is not reported: %s", name, report)
		}
	}
}

// TestPreviewServerPages: the server serves local audio itself, and its live
// reload needs a theme without the strict policy of the example.
func TestPreviewServerPages(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	srv := s.serve("")
	_, body := srv.get(srv.base + "field-notes/episodes/dawn/")
	checkPlayer(t, "dawn", body, srv.address("field-notes/dawn.mp3"))
	if strings.Contains(body, "Content-Security-Policy") {
		t.Error("the preview has the policy, which blocks live reload")
	}
	_, body = srv.get(srv.base + "@example-show/")
	for _, m := range [][]string{moduleStyle.FindStringSubmatch(body), moduleScript.FindStringSubmatch(body)} {
		if m == nil {
			t.Fatal("the show lacks the style or the script")
		}
		address := strings.TrimSuffix(srv.base, "/radio/") + m[1]
		if response, _ := srv.get(address); response.StatusCode != 200 {
			t.Errorf("%s: %s", address, response.Status)
		}
	}
}

// TestCommentOnlyContent: what the feed treats as no content must not hide the
// description on the page. A picture alone is content. A script or style element
// without text has to stay on the page, too.
func TestCommentOnlyContent(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const script, style = `<script src="/widget.js"></script>`, `<style>.widget { color: red }</style>`
	s.write("layouts/_shortcodes/script.html", script)
	s.write("layouts/_shortcodes/style.html", style)
	cases := map[string]struct {
		body  string
		empty bool
	}{
		"comment": {"<!-- a note -->", true},
		"rawhtml": {"<div>omitted by Hugo</div>\n\n<!-- and a note -->", true},
		"blank":   {"   \n\n\t", true},
		"picture": {"![A dot](https://images.example.org/dot.png)", false},
		"script":  {"{{< script >}}\n\n{{< style >}}", true},
		"mixed":   {"{{< script >}}\n\nText.\n\n{{< style >}}", false},
	}
	for name, tc := range cases {
		s.episodePage("content/en/field-notes/episodes/"+name+".md", name, "2024-06-01T00:00:00Z",
			"description: Said by "+name+".\n", tc.body)
	}
	public := s.build()
	feed := publishedFeed(t, public, "feeds/field-notes.xml")
	for name, tc := range cases {
		body := page(t, public, "field-notes/episodes/"+name)
		text := str(feed.item(t, "guid-"+name).Description)
		onPage := strings.Contains(body, `<p class="podcast-description" data-podcast-description>Said by `+name+`.</p>`)
		if onPage != tc.empty || strings.Contains(body, "Said by") != tc.empty || (text == "Said by "+name+".") != tc.empty {
			t.Errorf("%s: description on the page %t, in the feed %q, want it %t", name, onPage, text, tc.empty)
		}
		for shortcode, element := range map[string]string{"{{< script >}}": script, "{{< style >}}": style} {
			if want := strings.Count(tc.body, shortcode); strings.Count(body, element) != want {
				t.Errorf("%s: the page has %d of %s, want %d", name, strings.Count(body, element), element, want)
			}
		}
	}
}

// TestShowWithoutTranslation has a show in English only, with a Russian archive.
func TestShowWithoutTranslation(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.page("content/ru/field-notes/all.md", "title: Все заметки\ntype: podcast-archive")
	public := s.build()
	const fallback = ` lang="en-GB" hreflang="en-GB"`
	// Hugo makes an ordinary section for the directory of the Russian page. It
	// is not the show, and nothing else of the show appears there.
	for name, body := range htmlPages(t, public) {
		if strings.HasPrefix(name, "ru/field-notes/") && name != "ru/field-notes/all/index.html" &&
			(strings.Contains(body, `class="podcast`) || strings.Contains(body, "data-podcast")) {
			t.Errorf("%s is a podcast page in a language without a translation", name)
		}
	}
	body := page(t, public, "ru/field-notes/all")
	want := `<a href="` + radioBase + `field-notes/" data-podcast-show="field-notes"` + fallback + `>Field Notes</a>`
	if !strings.Contains(body, want) {
		t.Errorf("the Russian archive lacks %s", want)
	}
	equal(t, "Russian archive", listed(body), []string{"dusk", "dawn"})
	for _, url := range []string{radioBase + "legacy/dusk.html", radioBase + "field-notes/episodes/dawn/"} {
		if !strings.Contains(body, `href="`+url+`"`+fallback+`>`) {
			t.Errorf("the Russian archive does not mark the link to %s", url)
		}
		index := page(t, public, "ru/credits")
		if strings.Contains(index, `href="`+url+`"`) && !strings.Contains(index, `href="`+url+`"`+fallback) {
			t.Errorf("the Russian index does not mark the link to %s", url)
		}
	}
	if !strings.Contains(page(t, public, "ru/credits"), `href="`+radioBase+`field-notes/episodes/dawn/"`+fallback) {
		t.Error("the Russian index does not link the episode")
	}
	equal(t, "items", len(publishedFeed(t, public, "feeds/field-notes.xml").Channel.Items), 2)
	checkLinks(t, public, s.inventory("production"))
}

// TestAddressSettings: the style, the script and the archive are found with the
// settings of Hugo that change addresses or output. The minifier drops quotes.
func TestAddressSettings(t *testing.T) {
	t.Parallel()
	published := regexp.MustCompile(`(?:href|src)="?([^" >]*/podcasts/podcasts\.[0-9a-f]+\.(?:css|js))"? integrity=(?:"([^"]*)"|([^" >]+))`)
	for name, change := range map[string]func(string) string{
		"uglyURLs":                       func(c string) string { return "uglyURLs = true\n" + c },
		"defaultContentLanguageInSubdir": func(c string) string { return "defaultContentLanguageInSubdir = true\n" + c },
		"minifyOutput":                   func(c string) string { return c + "\n[minify]\nminifyOutput = true\n" },
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.write("hugo.toml", change(s.read("hugo.toml")))
			public := s.build()
			show := s.catalog().Shows[0]
			relative := func(address string) string { return strings.TrimPrefix(address, radioBase) }
			file := relative(show.Pages["en"].URL)
			if strings.HasSuffix(file, "/") {
				file += "index.html"
			}
			body := readFile(t, filepath.Join(public, filepath.FromSlash(file)))
			found := published.FindAllStringSubmatch(body, -1)
			if len(found) != 2 {
				t.Fatalf("the show has %d of the style and the script", len(found))
			}
			for _, m := range found {
				integrityOf(t, public, "/radio/", m[1], m[2]+m[3])
			}
			archive := show.Archive.Pages["en"].URL
			if !strings.Contains(body, `href="`+archive+`"`) && !strings.Contains(body, "href="+archive+">") {
				t.Errorf("the show does not link %s", archive)
			}
			target := relative(archive)
			if strings.HasSuffix(target, "/") {
				target += "index.html"
			}
			if !exists(filepath.Join(public, filepath.FromSlash(target))) {
				t.Errorf("%s was not rendered", target)
			}
		})
	}
}

// TestSpokenLanguagesAndSizes has an episode in other languages than its show,
// with audio of more than a megabyte.
func TestSpokenLanguagesAndSizes(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const name = "@example-show/episodes/talk"
	s.episodePage("content/en/"+name+".md", "talk", "2024-06-01T00:00:00Z", "  spokenLanguages: [ru, en]\n", "")
	s.page("content/ru/"+name+".md", "title: Разговор\ntype: podcast-episode\ndate: 2024-06-01T00:00:00Z\npodcast:\n  id: talk")
	s.write("media/t/talk.mp3", strings.Repeat("x", 1_500_000))
	public := s.build()

	for name_, want := range map[string]struct{ spoken, audio string }{
		name:                                     {"Spoken languages: Russian, English", "Audio file (MP3, 1.5 MB)"},
		"ru/" + name:                             {"Языки записи: русский, английский", "Аудиофайл (MP3, 1,5 МБ)"},
		"@example-show/episodes/getting-started": {"Spoken languages: English (United Kingdom)", "Audio file (MP3, 4.1 kB)"},
		"ru/@example-show/episodes/getting-started": {"Языки записи: английский (Великобритания)", "Аудиофайл (MP3, 4,1 кБ)"},
	} {
		body := page(t, public, name_)
		header, _, _ := strings.Cut(body, "<section data-podcast-audio>")
		if !strings.Contains(header, `<p class="podcast-spoken">`+want.spoken+"</p>") {
			t.Errorf("%s does not say %q before the player", name_, want.spoken)
		}
		if !strings.Contains(body, ">"+want.audio+"</a>") {
			t.Errorf("%s has no link %q", name_, want.audio)
		}
	}
	for _, list := range []string{"@example-show", "@example-show/episodes"} {
		if strings.Contains(page(t, public, list), "podcast-spoken") {
			t.Errorf("%s repeats the languages for each episode", list)
		}
	}
}

// TestDurationsAndSizes calls the two partials with the values at their limits.
func TestDurationsAndSizes(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("layouts/home.html", `{{ define "main" -}}
{{- range slice 59 60 89 90 3599 3600 3725 }}<p data-duration="{{ . }}">{{ partial "podcasts/duration.html" . }}</p>{{ end -}}
{{- range slice 999 1000 999949 999950 12345678 999950000 }}<p data-size="{{ . }}">{{ partial "podcasts/size.html" . }}</p>{{ end -}}
{{- end }}`)
	public := s.build()
	values := regexp.MustCompile(`(?s)<p data-(duration|size)="(\d+)">(.*?)</p>`)
	tags := regexp.MustCompile(`<[^>]*>`)
	for home, want := range map[string][]string{
		"": {
			"59 s", "1 min", "1 min", "2 min", "1 h", "1 h", "1 h 2 min",
			"999 B", "1.0 kB", "999.9 kB", "1.0 MB", "12.3 MB", "1.0 GB",
		},
		"ru": {
			"59 с", "1 мин", "1 мин", "2 мин", "1 ч", "1 ч", "1 ч 2 мин",
			"999 Б", "1,0 кБ", "999,9 кБ", "1,0 МБ", "12,3 МБ", "1,0 ГБ",
		},
	} {
		var got []string
		for _, m := range values.FindAllStringSubmatch(page(t, public, home), -1) {
			got = append(got, strings.TrimSpace(html.UnescapeString(tags.ReplaceAllString(m[3], ""))))
		}
		equal(t, "values in "+home, got, want)
	}
}
