package build

import (
	"html"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// Tests of what a theme with copies of earlier templates gets, of the semantics
// of the lists, and of wide content in texts.

var (
	linkElement = regexp.MustCompile(`<a ([^>]*)>([^<]*)</a>`)
	emptyTerm   = regexp.MustCompile(`<d[td](?: [^>]*)?>\s*</d[td]>`)
	listElement = regexp.MustCompile(`<ul[^>]*>`)
	authored    = regexp.MustCompile(`(?s)<div class="podcast-text[^"]*"[^>]*>.*?</div>`)
	tableMarkup = regexp.MustCompile(`(?s)<table>.*?</table>`)
)

// mediaSite has artwork and a banner on the pilot episode too, so that it has a
// file of every kind.
func mediaSite(t *testing.T) *site {
	t.Helper()
	s := newSite(t)
	for _, name := range []string{"pilot-art.png", "pilot-banner.png"} {
		s.write("media/images/"+name, s.read("media/images/ada.png"))
	}
	s.replace(pilotFile, "  season: 1\n", "  artwork: images/pilot-art.png\n  banner: images/pilot-banner.png\n  season: 1\n")
	return s
}

// previousTemplates puts verbatim copies of earlier templates into the site.
func previousTemplates(t *testing.T, s *site, names ...string) {
	t.Helper()
	for _, name := range names {
		s.write("layouts/_partials/podcasts/"+name+".html", readFile(t, filepath.Join("testdata/previous-templates", name+".html")))
	}
}

// mediaPages names the pages of the pilot episode and of its show with the files
// that each of them links.
func mediaPages(t *testing.T, assets map[string]inventory.Asset) map[string][]inventory.Asset {
	t.Helper()
	pages := map[string][]inventory.Asset{}
	for _, m := range []struct {
		page, prefix string
		files        int
	}{
		{"@example-show", "show/example-show/", 2},
		{"@example-show/episodes/getting-started", "episode/example-show/pilot/", 6},
	} {
		var files []inventory.Asset
		for ref, asset := range assets {
			// The trailer of the show is no file of its page.
			if strings.HasPrefix(ref, m.prefix) && !strings.Contains(ref, "/trailer/") {
				files = append(files, asset)
			}
		}
		if len(files) != m.files {
			t.Fatalf("%s has %d files, want %d", m.page, len(files), m.files)
		}
		pages[m.page], pages["ru/"+m.page] = files, files
	}
	return pages
}

// linksTo returns the attributes and texts of the links to an address.
func linksTo(body, address string) [][2]string {
	var links [][2]string
	for _, m := range linkElement.FindAllStringSubmatch(body, -1) {
		if attributes := html.UnescapeString(m[1]); strings.Contains(attributes, `href="`+address+`"`) {
			links = append(links, [2]string{attributes, strings.TrimSpace(m[2])})
		}
	}
	return links
}

func TestPreviousPageTemplates(t *testing.T) {
	t.Parallel()
	s := mediaSite(t)
	previousTemplates(t, s, "show-page", "episode-page")
	public := s.build()

	for name, files := range mediaPages(t, s.inventory("production")) {
		body := page(t, public, name)
		for _, file := range files {
			links := linksTo(body, file.EffectiveURL)
			if len(links) == 0 {
				t.Errorf("%s has no link to %s", name, file.Ref)
			}
			for _, link := range links {
				if link[1] == "" {
					t.Errorf("%s: the link to %s has no text", name, file.Ref)
				}
			}
			// The link with the data of the file has the type, and a transcript
			// its language.
			want := []string{` type="` + file.MIMEType + `"`}
			for _, language := range []string{"en", "ru"} {
				if strings.HasSuffix(file.Source, "."+language+".srt") {
					want = append(want, ` hreflang="`+language+`"`)
				}
			}
			for _, link := range links {
				for _, attribute := range want {
					if !strings.Contains(link[0], attribute) {
						t.Errorf("%s: the link to %s lacks%s: %s", name, file.Ref, attribute, link[0])
					}
				}
			}
		}
		for _, found := range []string{emptyText.FindString(body), emptyTerm.FindString(body), emptyList.FindString(body)} {
			if found != "" {
				t.Errorf("%s has an empty element %q", name, found)
			}
		}
		if strings.Contains(body, `class=""`) {
			t.Errorf("%s has an empty class", name)
		}
	}

	for name, labels := range map[string][]string{
		"@example-show/episodes/getting-started": {
			">All episodes of <", ">Kind of episode<", ">Episode number<", ">Duration in seconds<", ">Audio</h2>",
		},
		"ru/@example-show/episodes/getting-started": {
			">Все выпуски подкаста <", ">Вид выпуска<", ">Номер выпуска<", ">Длительность в секундах<", ">Аудио</h2>",
		},
	} {
		body := page(t, public, name)
		for _, label := range labels {
			if !strings.Contains(body, label) {
				t.Errorf("%s lacks the label %s", name, label)
			}
		}
	}
}

func TestPreviousFileTemplates(t *testing.T) {
	t.Parallel()
	s := mediaSite(t)
	previousTemplates(t, s, "image", "asset-details")
	public := s.build()

	for name, files := range mediaPages(t, s.inventory("production")) {
		body := page(t, public, name)
		for _, file := range files {
			if len(linksTo(body, file.EffectiveURL)) == 0 {
				t.Errorf("%s has no link to %s", name, file.Ref)
			}
		}
		if found := emptyText.FindString(body); found != "" {
			t.Errorf("%s has an empty element %q", name, found)
		}
		want := 0
		if strings.Contains(name, "episodes/") {
			want = 1
		}
		equal(t, "players of "+name, len(audioElement.FindAllString(body, -1)), want)
	}
}

// Copies of earlier list templates have no role, and so keep their markers.
func TestPreviousListTemplates(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	previousTemplates(t, s, "credits", "roles", "profiles", "languages", "links")
	public := s.build()

	noEmptyParts(t, public)
	body := page(t, public, "@example-show")
	for _, want := range []string{"data-podcast-credits", "data-podcast-role=", "data-podcast-links="} {
		if !strings.Contains(body, want) {
			t.Errorf("the show lacks %s", want)
		}
	}
}

func TestDefaultPagesLinkEachFileOnce(t *testing.T) {
	t.Parallel()
	s := mediaSite(t)
	public := s.build()

	for name, files := range mediaPages(t, s.inventory("production")) {
		body := page(t, public, name)
		for _, file := range files {
			equal(t, name+": links to "+file.Ref, len(linksTo(body, file.EffectiveURL)), 1)
		}
		want := 0
		if strings.Contains(name, "episodes/") {
			want = 1
		}
		equal(t, "players of "+name, len(audioElement.FindAllString(body, -1)), want)
	}
}

func TestListsKeepTheirSemantics(t *testing.T) {
	t.Parallel()
	public := newSite(t).build()

	all := ""
	for name, body := range htmlPages(t, public) {
		if !strings.Contains(body, `<article class="podcast"`) {
			continue
		}
		_, article, _ := strings.Cut(body, `<article class="podcast"`)
		article, _, _ = strings.Cut(article, "</article>")
		article = authored.ReplaceAllString(article, "")
		for _, list := range listElement.FindAllString(article, -1) {
			if !strings.Contains(list, ` role="list"`) {
				t.Errorf("%s has a list without the role: %s", name, list)
			}
		}
		all += article
	}
	for what, markup := range map[string]string{
		"contributors":      `<section data-podcast-credits>\s*<h2>[^<]*</h2>\s*<ul role="list">`,
		"roles":             `<ul role="list">\s*<li data-podcast-role=`,
		"appearances":       `<ul data-podcast-appearances="[^"]*" role="list">`,
		"person profiles":   `<ul role="list">\s*<li><a href="https://social\.example\.net/@ada">`,
		"spoken languages":  `<dd><ul role="list">`,
		"categories":        `<ul lang="en" role="list">`,
		"nested categories": `<ul role="list">\s*<li>Documentary</li>`,
		"navigation":        `<nav class="podcast-nav"[^>]*>\s*<ul role="list">`,
	} {
		if !regexp.MustCompile(markup).MatchString(all) {
			t.Errorf("no list of %s has been checked", what)
		}
	}
}

func TestWideContent(t *testing.T) {
	t.Parallel()
	line := "echo " + strings.Repeat("abcdefghij", 40)
	address := "https://files.example.org/" + strings.Repeat("segment/", 40)
	code := "```sh\n" + line + "\n```\n\n```\n" + line + "\n```\n\nText.\n\n    " + line + "\n\n" + address + "\n"
	const columns = 12
	table := "\n|" + strings.Repeat(" Column |", columns) + "\n|" + strings.Repeat("---|", columns) +
		"\n| " + address + " | `" + line + "` |" + strings.Repeat(" value |", columns-2) + "\n"

	s := newSite(t)
	s.episodePage("content/en/field-notes/episodes/wide.md", "wide", "2024-06-01T00:00:00Z", "", code+table)
	s.episodePage("content/en/field-notes/episodes/narrow.md", "narrow", "2024-06-02T00:00:00Z", "", code)
	texts := map[string]string{
		"field-notes/episodes/wide": "",
		"field-notes":               "content/en/field-notes/_index.md",
		"@example-show/links":       "content/en/@example-show/links.md",
		"credits":                   indexFile,
	}
	for _, file := range texts {
		if file != "" {
			s.write(file, s.read(file)+"\n"+code+table)
		}
	}
	public := s.build()

	for name := range texts {
		body := page(t, public, name)
		container := regexp.MustCompile(`<div class="podcast-text"><div class="podcast-scroll" tabindex="0" role="group" aria-label="[^"]+">`)
		equal(t, "scroll containers of "+name, len(container.FindAllString(body, -1)), 1)
		if found := tableMarkup.FindString(body); !strings.HasPrefix(found, "<table>") || !strings.Contains(found, "<thead>") || strings.Count(found, "<th>") != columns {
			t.Errorf("%s: the table has changed: %.80s", name, found)
		}
		for _, want := range []string{`<pre tabindex="0"`, "<pre><code>" + line, `<a href="` + address + `">`} {
			if !strings.Contains(body, want) {
				t.Errorf("%s lacks %.40s", name, want)
			}
		}
	}

	body := page(t, public, "field-notes/episodes/narrow")
	if !strings.Contains(body, `<div class="podcast-text"><div>`) || strings.Contains(body, "podcast-scroll") {
		t.Error("the text without a table scrolls as a whole")
	}

	// The container is of the page only. The table is the same in the feed.
	items := publishedFeed(t, public, "feeds/field-notes.xml")
	item := items.item(t, "guid-wide")
	equal(t, "table of the feed", tableMarkup.FindString(str(item.Content)), tableMarkup.FindString(page(t, public, "field-notes/episodes/wide")))
	feed, err := os.ReadFile(filepath.Join(public, "feeds", "field-notes.xml"))
	if err != nil {
		t.Fatal(err)
	}
	for _, unwanted := range []string{"podcast-text", "podcast-scroll", "tabindex=&#34;0&#34; role", `role="group"`} {
		if strings.Contains(string(feed), unwanted) {
			t.Errorf("the feed has %s", unwanted)
		}
	}

	style := moduleStyle.FindStringSubmatch(page(t, public, "field-notes/episodes/wide"))
	if style == nil {
		t.Fatal("the page has no style")
	}
	css := integrityOf(t, public, "/radio/", style[1], style[2])
	// Markers are removed only from lists that keep their semantics without.
	rules := regexp.MustCompile(`(?s)/\*.*?\*/`).ReplaceAllString(css, "")
	equal(t, "rules without markers", strings.Count(rules, "list-style: none"), 1)
	if !regexp.MustCompile(`\.podcast ul\[role="list"\][^{}]*\{[^}]*list-style: none;`).MatchString(rules) {
		t.Error("markers are removed from lists without the role")
	}
	for _, rule := range []string{
		".podcast-text {\n  display: grid;\n  grid-template-columns: minmax(0, 1fr);",
		".podcast pre {\n  overflow-x: auto;\n  max-inline-size: 100%;\n}",
		".podcast pre:not([tabindex]) {\n  white-space: pre-wrap;\n  overflow-wrap: anywhere;\n}",
		".podcast-scroll {\n  overflow-x: auto;\n  margin-block: -5px;\n  margin-inline-start: -5px;\n  padding: 5px;\n}",
		".podcast th code {\n  overflow-wrap: break-word;\n}",
	} {
		if !strings.Contains(css, rule) {
			t.Errorf("the style lacks %s", rule)
		}
	}
}
