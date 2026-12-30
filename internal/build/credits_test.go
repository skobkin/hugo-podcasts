package build

import (
	"html"
	"io/fs"
	"maps"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// Regression tests of the credits index, the credit sections and the licenses,
// as Hugo renders them.

const (
	radioBase = "https://site.example.org/radio/"
	indexFile = "content/en/credits.md"
)

var (
	contributorSection = regexp.MustCompile(`(?s)<section id="([^"]*)" data-podcast-contributor="([^"]*)">(.*?)</section>`)
	// One token of a contributor entry below the person's own name and profiles.
	entryToken = regexp.MustCompile(`(?s)<h3([^>]*)>(.*?)</h3>` +
		`|<ul data-podcast-appearances="([^"]*)" role="list">` +
		`|<li data-podcast-appearance="([^"]*)"(?: data-podcast-episode="([^"]*)")?>` +
		`|<a href="([^"]*)"([^>]*)>(.*?)</a> <span>\(([^<]*)\)</span>` +
		`|<a ([^>]*)>` +
		`|<li data-podcast-role="([^"]*)"(?: data-podcast-group="([^"]*)")?>`)
	creditsSection = regexp.MustCompile(`(?s)<section data-podcast-credits>(.*?)</section>`)
	creditToken    = regexp.MustCompile(`<li data-podcast-person="([^"]*)">` +
		`|<li data-podcast-role="([^"]*)"(?: data-podcast-group="([^"]*)")?>` +
		`|<p><a href="([^"]*#[^"]*)"([^>]*)>([^<]*)</a></p>`)
	indexLink      = regexp.MustCompile(`<a href="([^"]*)" data-podcast-credits-link([^>]*)>`)
	licenseSection = regexp.MustCompile(`(?s)<section data-podcast-license="([^"]*)">(.*?)</section>`)
	licenseToken   = regexp.MustCompile(`(?s)<p>(.*?)</p>|<dd([^>]*)>(.*?)</dd>`)
	deepLink       = regexp.MustCompile(`<a href="([^"]*#podcast-person-[^"]*)"([^>]*)>`)
	idAttribute    = regexp.MustCompile(` id="([^"]*)"`)
	emptyText      = regexp.MustCompile(`<(?:h[1-6]|a|li|span|p)(?: [^>]*)?>[\s\x{a0}]*</(?:h[1-6]|a|li|span|p)>`)
	emptyList      = regexp.MustCompile(`<ul[^>]*>\s*</ul>`)
)

func page(t *testing.T, public, name string) string {
	t.Helper()
	b, err := os.ReadFile(filepath.Join(public, filepath.FromSlash(name), "index.html"))
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func htmlPages(t *testing.T, public string) map[string]string {
	t.Helper()
	pages := map[string]string{}
	err := fs.WalkDir(os.DirFS(public), ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || path.Ext(name) != ".html" {
			return err
		}
		b, err := os.ReadFile(filepath.Join(public, filepath.FromSlash(name)))
		pages[name] = string(b)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return pages
}

// contributorIDs lists the people of an index page in the order of the page.
func contributorIDs(t *testing.T, body string) []string {
	t.Helper()
	var ids []string
	for _, m := range contributorSection.FindAllStringSubmatch(body, -1) {
		equal(t, "fragment of "+m[2], m[1], "podcast-person-"+m[2])
		ids = append(ids, m[2])
	}
	return ids
}

// entry describes everything an index page says about the credits of a person,
// one line for each heading, list, appearance, link and role, in page order.
func entry(t *testing.T, body, person string) []string {
	t.Helper()
	for _, s := range contributorSection.FindAllStringSubmatch(body, -1) {
		if s[2] != person {
			continue
		}
		var lines []string
		for _, m := range entryToken.FindAllStringSubmatch(s[3][max(strings.Index(s[3], "<h3"), 0):], -1) {
			switch {
			case strings.HasPrefix(m[0], "<h3"):
				lines = append(lines, "heading"+m[1]+" "+m[2])
			case m[3] != "":
				lines = append(lines, "list "+m[3])
			case m[4] != "":
				lines = append(lines, strings.TrimSpace(m[4]+" "+m[5]))
			case m[6] != "":
				lines = append(lines, "link "+m[6]+m[7]+" "+m[8]+" ("+m[9]+")")
			case m[10] != "":
				lines = append(lines, "other link "+m[10])
			default:
				lines = append(lines, "role "+m[11]+"/"+m[12])
			}
		}
		return lines
	}
	t.Errorf("the index has no entry for %s", person)
	return nil
}

// credits describes the credit section of a show or episode page.
func credits(t *testing.T, body string) []string {
	t.Helper()
	sections := creditsSection.FindAllString(body, -1)
	if len(sections) > 1 {
		t.Errorf("%d credit sections", len(sections))
	}
	var lines []string
	for _, m := range creditToken.FindAllStringSubmatch(strings.Join(sections, ""), -1) {
		switch {
		case m[1] != "":
			lines = append(lines, "person "+m[1])
		case m[2] != "":
			lines = append(lines, "role "+m[2]+"/"+m[3])
		default:
			lines = append(lines, "deep "+m[4]+m[5]+" "+html.UnescapeString(m[6]))
		}
	}
	return lines
}

// indexLinks returns the addresses of the links to the whole index.
func indexLinks(body string) []string {
	var links []string
	for _, m := range indexLink.FindAllStringSubmatch(body, -1) {
		links = append(links, m[1]+m[2])
	}
	return links
}

// checkLinks follows every link of every HTML file, as far as it stays on the
// site. Fragments must name exactly one element.
func checkLinks(t *testing.T, public string, assets map[string]inventory.Asset) {
	t.Helper()
	legacy := map[string]bool{} // only the hosting can provide these
	for _, a := range assets {
		if a.LegacyURL != "" {
			legacy[a.LegacyURL] = true
		}
	}
	pages := htmlPages(t, public)
	ids := map[string]map[string]int{}
	for name, body := range pages {
		ids[name] = map[string]int{}
		for _, m := range idAttribute.FindAllStringSubmatch(body, -1) {
			id := html.UnescapeString(m[1])
			if ids[name][id]++; ids[name][id] == 2 {
				t.Errorf("%s has the id %q twice", name, id)
			}
		}
	}
	base, err := url.Parse(radioBase)
	if err != nil {
		t.Fatal(err)
	}
	fragments := 0
	for name, body := range pages {
		from := base.ResolveReference(&url.URL{Path: name})
		for _, m := range linkTarget.FindAllStringSubmatch(body, -1) {
			ref, err := url.Parse(html.UnescapeString(m[1]))
			if err != nil {
				t.Errorf("%s links to %q: %v", name, m[1], err)
				continue
			}
			target := from.ResolveReference(ref)
			fragment := target.Fragment
			target.Fragment, target.RawFragment = "", ""
			if target.Host != base.Host || legacy[target.String()] {
				continue
			}
			file, ok := strings.CutPrefix(target.Path, base.Path)
			if !ok {
				t.Errorf("%s links outside the base path: %s", name, m[1])
				continue
			}
			if file == "" || strings.HasSuffix(file, "/") {
				file += "index.html"
			}
			if !exists(filepath.Join(public, filepath.FromSlash(file))) {
				t.Errorf("%s links to %s, which is not there", name, m[1])
			} else if fragment != "" {
				// The skip link of the example theme has a fragment too.
				if strings.HasPrefix(fragment, "podcast-person-") {
					fragments++
				}
				if ids[file][fragment] != 1 {
					t.Errorf("%s: %s has %d elements %q", name, file, ids[file][fragment], fragment)
				}
			}
		}
	}
	if len(indexLinks(strings.Join(slices.Collect(maps.Values(pages)), ""))) > 0 && fragments == 0 {
		t.Error("there are links to the index but none to a person")
	}
}

// bareCreditsSite is the example site without its shows, so that a test states
// every credit there is. It keeps the index pages.
func bareCreditsSite(t *testing.T, people string) *site {
	t.Helper()
	s := newSite(t)
	for _, name := range []string{"content/en/@example-show", "content/en/field-notes", "content/ru/@example-show"} {
		if err := os.RemoveAll(s.path(name)); err != nil {
			t.Fatal(err)
		}
	}
	s.write("data/podcasts/people.yaml", people)
	return s
}

const overlapPeople = `
ada:
  name: Ada Example
  names:
    ru: Яна Пример
  url: https://ada.example.net/
  avatar: images/ada.png
  social:
    - name: Example Social
      url: https://social.example.net/@ada
bo:
  name: bo Lowercase
sam-a:
  name: Sam Twin
  avatar:
    source: images/field-notes-cover.png
    mode: s3
sam-b:
  name: Sam Twin
yuri:
  name: Yuri Example
  names:
    ru: Алексей Пример
  url: ""
unused:
  name: UNUSED-PERSON
  url: https://unused.example.net/
  avatar: images/example-show-banner.png
`

func TestCreditsIndexAndSections(t *testing.T) {
	t.Parallel()
	s := bareCreditsSite(t, overlapPeople)
	s.page("content/en/a/_index.md", `
title: Show A
type: podcast-show
podcast:
  id: a
  credits:
    - {person: ada, group: cast, roles: [host]}
    - {person: sam-b, roles: [host]}`)
	s.page("content/ru/a/_index.md", "title: Шоу А\ntype: podcast-show\npodcast:\n  id: a")
	// Exact repeats, one role in two groups and a role without a group.
	s.episodePage("content/en/a/a1.md", "a1", "2024-01-01T00:00:00Z", `  credits:
    - {person: yuri, roles: [guest]}
    - {person: ada, group: cast, roles: [editor, guest]}
    - {person: bo, roles: [host]}
    - {person: ada, group: cast, roles: [editor]}
    - {person: ada, group: crew, roles: [editor]}
    - {person: yuri, roles: [guest, guest]}
    - {person: ada, roles: [composer]}
`, "")
	s.page("content/ru/a/a1.md", "title: Выпуск один\ntype: podcast-episode\ndate: 2024-01-01T00:00:00Z\npodcast:\n  id: a1")
	s.episodePage("content/en/a/a2.md", "a2", "2024-01-02T00:00:00Z", "  credits:\n    - {person: bo, roles: [host]}\n", "")
	s.page("content/en/b/_index.md", "title: Show B\ntype: podcast-show\npodcast:\n  id: b")
	s.episodePage("content/en/b/b1.md", "b1", "2024-02-01T00:00:00Z", `  credits:
    - {person: ada, roles: [guest]}
    - {person: sam-b, roles: [guest]}
    - {person: sam-a, roles: [guest]}
`, "")
	s.episodePage("content/en/b/b2.md", "b2", "2024-02-02T00:00:00Z", "  credits:\n    - {person: ada, roles: [host]}\n", "")
	public := s.build()
	assets := s.inventory("production")
	en, ru := page(t, public, "credits"), page(t, public, "ru/credits")

	t.Run("people and order", func(t *testing.T) {
		// The language sorts the names, so case does not decide, and each
		// language uses its own names. Equal names are ordered by ID.
		equal(t, "en", contributorIDs(t, en), []string{"ada", "bo", "sam-a", "sam-b", "yuri"})
		equal(t, "ru", contributorIDs(t, ru), []string{"bo", "sam-a", "sam-b", "yuri", "ada"})
		for name, body := range htmlPages(t, public) {
			if strings.Contains(body, "unused") || strings.Contains(body, "UNUSED-PERSON") {
				t.Errorf("%s mentions the person without credits", name)
			}
		}
		for _, name := range []string{"catalog.json", "inventory.json"} {
			body := s.read("build/podcasts/production/" + name)
			if strings.Contains(body, "UNUSED-PERSON") || strings.Contains(body, "person/unused") {
				t.Errorf("%s mentions the person without credits", name)
			}
		}
	})

	t.Run("appearances in English", func(t *testing.T) {
		equal(t, "ada", entry(t, en, "ada"), []string{
			"heading Show A", "list a",
			"show", "link " + radioBase + "a/ Show A (show)", "role host/cast",
			"episode a1", "link " + radioBase + "a/a1/ a1 (episode)",
			"role editor/cast", "role guest/cast", "role editor/crew", "role composer/",
			"heading Show B", "list b",
			"episode b2", "link " + radioBase + "b/b2/ b2 (episode)", "role host/",
			"episode b1", "link " + radioBase + "b/b1/ b1 (episode)", "role guest/",
		})
		equal(t, "sam-a", entry(t, en, "sam-a"), []string{
			"heading Show B", "list b",
			"episode b1", "link " + radioBase + "b/b1/ b1 (episode)", "role guest/",
		})
		equal(t, "sam-b", entry(t, en, "sam-b"), []string{
			"heading Show A", "list a",
			"show", "link " + radioBase + "a/ Show A (show)", "role host/",
			"heading Show B", "list b",
			"episode b1", "link " + radioBase + "b/b1/ b1 (episode)", "role guest/",
		})
	})

	t.Run("partial translations", func(t *testing.T) {
		const fallback = ` lang="en-GB" hreflang="en-GB"`
		equal(t, "ada", entry(t, ru, "ada"), []string{
			"heading Шоу А", "list a",
			"show", "link " + radioBase + "ru/a/ Шоу А (подкаст)", "role host/cast",
			"episode a1", "link " + radioBase + "ru/a/a1/ Выпуск один (выпуск)",
			"role editor/cast", "role guest/cast", "role editor/crew", "role composer/",
			`heading lang="en-GB" Show B`, "list b",
			"episode b2", "link " + radioBase + "b/b2/" + fallback + " b2 (выпуск)", "role host/",
			"episode b1", "link " + radioBase + "b/b1/" + fallback + " b1 (выпуск)", "role guest/",
		})
		for _, want := range []string{">Яна Пример</a></h2>", ">Алексей Пример</h2>", ">bo Lowercase</h2>"} {
			if !strings.Contains(ru, want) {
				t.Errorf("the Russian index lacks %s", want)
			}
		}
	})

	t.Run("credit sections", func(t *testing.T) {
		deep := func(id, name string) string {
			return "deep " + radioBase + "credits/#podcast-person-" + id + " All credits of " + name
		}
		equal(t, "show A", credits(t, page(t, public, "a")), []string{
			"person ada", "role host/cast", deep("ada", "Ada Example"),
			"person sam-b", "role host/", deep("sam-b", "Sam Twin"),
		})
		// First credits decide the order. Show credits are not repeated here.
		equal(t, "episode a1", credits(t, page(t, public, "a/a1")), []string{
			"person yuri", "role guest/", deep("yuri", "Yuri Example"),
			"person ada", "role editor/cast", "role guest/cast", "role editor/crew", "role composer/", deep("ada", "Ada Example"),
			"person bo", "role host/", deep("bo", "bo Lowercase"),
		})
		equal(t, "episode a2", credits(t, page(t, public, "a/a2")), []string{
			"person bo", "role host/", deep("bo", "bo Lowercase"),
		})
		equal(t, "show B", credits(t, page(t, public, "b")), []string(nil))
		for _, name := range []string{"a", "a/a1", "a/a2", "b", "b/b1"} {
			equal(t, "index link of "+name, indexLinks(page(t, public, name)), []string{radioBase + "credits/"})
		}
		equal(t, "index link of ru a1", indexLinks(page(t, public, "ru/a/a1")), []string{radioBase + "ru/credits/"})
	})

	t.Run("profiles and labels", func(t *testing.T) {
		for name, want := range map[string][]string{
			"credits": {
				`<h2><a href="https://ada.example.net/">Ada Example</a></h2>`,
				`<li><a href="https://social.example.net/@ada">Ada Example on Example Social</a></li>`,
				">Host (Cast)</li>", ">Editor (Crew)</li>", ">Composer</li>",
			},
			"a/a1": {
				`<a href="https://ada.example.net/">Ada Example</a>`,
				`<li><a href="https://social.example.net/@ada">Ada Example on Example Social</a></li>`,
				">Editor (Crew)</li>", ">Composer</li>",
			},
			"ru/credits": {
				`<h2><a href="https://ada.example.net/">Яна Пример</a></h2>`,
				`<li><a href="https://social.example.net/@ada">Яна Пример: профиль в Example Social</a></li>`,
				">Ведущий (В эфире)</li>", ">Редактор (Команда)</li>",
			},
			"ru/a/a1": {
				`<a href="https://ada.example.net/">Яна Пример</a>`,
				">Редактор (Команда)</li>", ">Яна Пример: участие во всех подкастах</a>", ">Все участники</a>",
			},
		} {
			body := page(t, public, name)
			for _, text := range want {
				if !strings.Contains(body, text) {
					t.Errorf("%s lacks %s", name, text)
				}
			}
		}
	})

	t.Run("missing details", func(t *testing.T) {
		for name, body := range htmlPages(t, public) {
			for _, empty := range []string{`href=""`, `src=""`} {
				if strings.Contains(body, empty) {
					t.Errorf("%s has %s", name, empty)
				}
			}
			if found := emptyList.FindString(body); found != "" {
				t.Errorf("%s has an empty list %q", name, found)
			}
		}
		a1 := page(t, public, "a/a1")
		for body, names := range map[string][]string{
			a1: {"<span>Yuri Example</span>", "<span>bo Lowercase</span>"},
			en: {"<h2>Yuri Example</h2>", "<h2>bo Lowercase</h2>", "<h2>Sam Twin</h2>"},
		} {
			for _, want := range names {
				if !strings.Contains(body, want) {
					t.Errorf("a name is not plain text: %s", want)
				}
			}
		}
		image := func(ref string) string {
			return `<img src="` + assets[ref].EffectiveURL + `" alt="" width="48" height="48" data-podcast-asset="` + ref + `">`
		}
		if got := assets["person/sam-a/avatar"].EffectiveURL; !strings.HasPrefix(got, "https://media.example.org/shows/") {
			t.Errorf("the s3 avatar is at %q", got)
		}
		images := regexp.MustCompile(`<img [^>]*>`)
		// The index has the avatars in the order of its people.
		equal(t, "index avatars", images.FindAllString(en, -1), []string{image("person/ada/avatar"), image("person/sam-a/avatar")})
		equal(t, "episode avatars", images.FindAllString(page(t, public, "b/b1"), -1), []string{image("person/ada/avatar"), image("person/sam-a/avatar")})
	})

	t.Run("links", func(t *testing.T) { checkLinks(t, public, assets) })
}

func TestCreditsAndLicenseEscaping(t *testing.T) {
	t.Parallel()
	const odd = `<b>&"'<script>x</script>`
	q := strconv.Quote
	s := bareCreditsSite(t, "odd:\n  name: "+q(odd+" name")+"\n")
	credit := "  credits:\n    - {person: odd, group: " + q(odd+" group") + ", roles: [" + q(odd+" role") + "]}\n"
	s.page("content/en/a/_index.md", "title: "+q(odd+" show")+"\ntype: podcast-show\npodcast:\n  id: a\n"+
		"  license: {id: cc-by-4-0, attribution: "+q(odd+" attribution")+"}\n"+credit)
	s.write("media/t/a1.mp3", "synthetic")
	s.page("content/en/a/a1.md", "title: "+q(odd+" episode")+"\ntype: podcast-episode\ndate: 2024-01-01T00:00:00Z\n"+
		"podcast:\n  id: a1\n  guid: guid-a1\n  audio: t/a1.mp3\n"+credit)
	public := s.build()

	for name, body := range htmlPages(t, public) {
		// Episode pages have the script of the player, which names a source.
		if strings.Contains(body, "<script>") || strings.Contains(body, "<b>") {
			t.Errorf("%s contains an unescaped text", name)
		}
	}
	// texts returns what a reader sees in the elements that a pattern selects.
	texts := func(body, pattern string) []string {
		var out []string
		for _, m := range regexp.MustCompile(pattern).FindAllStringSubmatch(body, -1) {
			out = append(out, html.UnescapeString(strings.TrimSpace(m[1])))
		}
		return out
	}
	label := odd + " role (" + odd + " group)"
	index := page(t, public, "credits")
	equal(t, "index name", texts(index, `<h2>([^<]*)</h2>`), []string{odd + " name"})
	equal(t, "index show", texts(index, `<h3>([^<]*)</h3>`), []string{odd + " show"})
	equal(t, "index links", texts(index, `<a href="[^"]*/a/[^"]*">([^<]*)</a>`), []string{odd + " show", odd + " episode"})
	equal(t, "index roles", texts(index, `<li data-podcast-role[^>]*>([^<]*)</li>`), []string{label, label})
	equal(t, "role attribute", texts(index, `data-podcast-role="([^"]*)"`), []string{odd + " role", odd + " role"})
	equal(t, "group attribute", texts(index, `data-podcast-group="([^"]*)"`), []string{odd + " group", odd + " group"})
	for _, name := range []string{"a", "a/a1"} {
		body := page(t, public, name)
		section := creditsSection.FindString(body)
		equal(t, name+" name", texts(section, `<span>([^<]*)</span>`), []string{odd + " name"})
		equal(t, name+" role", texts(section, `<li data-podcast-role[^>]*>([^<]*)</li>`), []string{label})
		equal(t, name+" deep link", texts(section, `<p><a [^>]*>([^<]*)</a></p>`), []string{"All credits of " + odd + " name"})
		equal(t, name+" attribution", texts(licenseSection.FindString(body), `<dd>([^<]*)</dd>`), []string{odd + " attribution"})
	}
}

// TestLocalizedNames renders a language key in mixed case and a blank name, which
// must not hide the default one.
func TestLocalizedNames(t *testing.T) {
	t.Parallel()
	s := bareCreditsSite(t, `
ada:
  name: Ada Example
  names:
    pt-BR: Ada Exemplo
    ru: " "
  url: https://ada.example.net/
  social:
    - name: Example Social
      url: https://social.example.net/@ada
`)
	s.replace("hugo.toml", "[languages.ru]", "[languages.pt-BR]\nweight = 3\ncontentDir = \"content/pt\"\nlocale = \"pt-BR\"\n\n[languages.ru]")
	for language, title := range map[string]string{"en": "Show A", "ru": "Show A ru", "pt": "Show A pt"} {
		fields := "\n  credits:\n    - {person: ada, group: cast, roles: [host]}"
		if language != "en" {
			fields = ""
		}
		s.page("content/"+language+"/a/_index.md", "title: "+title+"\ntype: podcast-show\npodcast:\n  id: a"+fields)
	}
	s.page("content/pt/credits.md", "title: Créditos\ntype: podcast-credits")
	s.write("i18n/pt-br.toml", s.read("../i18n/en.toml"))
	public := s.build()

	for prefix, name := range map[string]string{"": "Ada Example", "ru/": "Ada Example", "pt-br/": "Ada Exemplo"} {
		index, show := page(t, public, prefix+"credits"), creditsSection.FindString(page(t, public, prefix+"a"))
		link := `<a href="https://ada.example.net/">` + name + `</a>`
		if !strings.Contains(index, "<h2>"+link+"</h2>") {
			t.Errorf("%scredits lacks the heading %s", prefix, name)
		}
		if !strings.Contains(show, link) {
			t.Errorf("%sa lacks the name %s", prefix, name)
		}
		for where, body := range map[string]string{"credits": index, "a": show} {
			if found := emptyText.FindString(body); found != "" {
				t.Errorf("%s%s has an empty element %q", prefix, where, found)
			}
		}
	}
}

// TestInvalidCreditNames: what would be empty or random on a page stops the build.
func TestInvalidCreditNames(t *testing.T) {
	t.Parallel()
	s := bareCreditsSite(t, `
ada:
  name: " "
  social:
    - {name: " ", url: "https://social.example.net/@ada"}
brook:
  name: Brook Sample
  names: {pt-BR: One, pt-br: Two}
`)
	s.write("data/podcasts/licenses.yaml", "cc-by-4-0:\n  name: \"\\u00a0\"\n")
	s.page("content/en/a/_index.md", "title: Show A\ntype: podcast-show\npodcast:\n  id: a\n  credits:\n    - {person: brook, group: \" \", roles: [\" \"]}")
	s.fail(`people "ada": name: is required`, `people "ada": social[0].name: is required`, `people "brook": names: the language keys "pt-BR" and "pt-br"`,
		"podcast.credits[0].roles:", "podcast.credits[0].group:", `licenses "cc-by-4-0": name: is required`)
}

func TestCreditsIndexInOneLanguage(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		removed, index, locale, linking, own string
	}{
		"default language": {"content/ru/credits.md", radioBase + "credits/", "en-GB", "ru/@example-show", "@example-show"},
		"other language":   {indexFile, radioBase + "ru/credits/", "ru-RU", "@example-show", "ru/@example-show"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			if err := os.Remove(s.path(tc.removed)); err != nil {
				t.Fatal(err)
			}
			public := s.build()
			for name, attribute := range map[string]string{tc.linking: ` hreflang="` + tc.locale + `"`, tc.own: ""} {
				body := page(t, public, name)
				equal(t, "index link of "+name, indexLinks(body), []string{tc.index + attribute})
				var deep []string
				for _, m := range deepLink.FindAllStringSubmatch(body, -1) {
					deep = append(deep, m[1]+m[2])
				}
				equal(t, "deep links of "+name, deep, []string{
					tc.index + "#podcast-person-ada" + attribute,
					tc.index + "#podcast-person-brook" + attribute,
				})
			}
			checkLinks(t, public, s.inventory("production"))
		})
	}
}

func TestSiteWithoutCreditsIndex(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if err := os.Remove(s.path("content/ru/credits.md")); err != nil {
		t.Fatal(err)
	}
	// The same path, but without the type, is the site's own page.
	s.write(indexFile, "---\ntitle: Our own credits\n---\nOWN-PAGE\n")
	public := s.build()
	for name, body := range htmlPages(t, public) {
		for _, trace := range []string{"data-podcast-credits-link", "#podcast-person-", "data-podcast-credits-index", "data-podcast-contributor"} {
			if strings.Contains(body, trace) {
				t.Errorf("%s contains %s", name, trace)
			}
		}
	}
	own := page(t, public, "credits")
	for _, want := range []string{"<h1>Our own credits</h1>", "OWN-PAGE"} {
		if !strings.Contains(own, want) {
			t.Errorf("the site's own page lacks %s", want)
		}
	}
	if creditsSection.FindString(page(t, public, "@example-show")) == "" {
		t.Error("the show has no credits")
	}
}

func TestCreditsIndexPaths(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for _, name := range []string{indexFile, "content/ru/credits.md"} {
		if err := os.Remove(s.path(name)); err != nil {
			t.Fatal(err)
		}
	}
	// A section with its own address in one language, a page in the other.
	s.page("content/en/people/_index.md", "title: People\ntype: podcast-credits\nurl: /team/everyone/")
	s.page("content/ru/uchastniki.md", "title: Участники\ntype: podcast-credits")
	public := s.build()
	for prefix, tc := range map[string]struct {
		index  string
		people []string
	}{
		"": {"team/everyone/", []string{"ada", "brook", "casey"}},
		// Ada has a Russian name, which sorts after the Latin ones.
		"ru/": {"ru/uchastniki/", []string{"brook", "casey", "ada"}},
	} {
		index := tc.index
		equal(t, "people of "+index, contributorIDs(t, page(t, public, index)), tc.people)
		for _, name := range []string{prefix + "@example-show", prefix + "@example-show/episodes/getting-started"} {
			body := page(t, public, name)
			equal(t, "index link of "+name, indexLinks(body), []string{radioBase + index})
			if !strings.Contains(body, `<a href="`+radioBase+index+`#podcast-person-ada">`) {
				t.Errorf("%s does not link to the entry in %s", name, index)
			}
		}
	}
	checkLinks(t, public, s.inventory("production"))
}

// trace lists the files below dir that mention one of the texts, in any case.
func trace(t *testing.T, dir string, texts ...string) map[string][]string {
	t.Helper()
	found := map[string][]string{}
	for name, body := range tree(t, dir) {
		for _, text := range texts {
			if strings.Contains(strings.ToLower(body), strings.ToLower(text)) || strings.Contains(strings.ToLower(name), strings.ToLower(text)) {
				found[text] = append(found[text], name)
			}
		}
	}
	return found
}

func TestDraftCredits(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("data/podcasts/people.yaml", s.read("data/podcasts/people.yaml")+`concealed:
  name: CONCEALED-PERSON
  url: https://concealed.example.net/
  avatar: images/concealed.png
`)
	s.write("media/images/concealed.png", s.read("media/images/ada.png")+"concealed")
	// "draft" belongs to the front matter, not to the podcast fields.
	s.episodePage("content/en/field-notes/episodes/secret.md", "secretepisode", "2024-04-01T00:00:00Z", `  credits:
    - {person: concealed, roles: [guest]}
    - {person: ada, roles: [secretrole]}
draft: true
`, "")
	texts := []string{"concealed", "secretepisode", "secretrole"}

	public := s.build()
	for _, dir := range []string{public, s.path("build/podcasts/production")} {
		if found := trace(t, dir, texts...); len(found) > 0 {
			t.Errorf("production output has traces of a draft: %v", found)
		}
	}

	o := s.options()
	o.Preview = true
	preview, err := Build(o)
	if err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	equal(t, "preview people", contributorIDs(t, page(t, preview, "credits")), []string{"ada", "brook", "casey", "concealed"})
	if got := entry(t, page(t, preview, "credits"), "ada"); !slices.Contains(got, "episode secretepisode") || !slices.Contains(got, "role secretrole/") {
		t.Errorf("preview entry of ada lacks the draft: %q", got)
	}
	for _, name := range []string{"catalog.json", "inventory.json"} {
		if !strings.Contains(s.read("build/podcasts/preview/"+name), "concealed") {
			t.Errorf("preview %s lacks the draft's person", name)
		}
	}
	if _, ok := s.inventory("preview")["person/concealed/avatar"]; !ok {
		t.Error("the preview inventory lacks the avatar")
	}
}

func TestDraftCreditsIndex(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for _, name := range []string{indexFile, "content/ru/credits.md"} {
		s.replace(name, "type: podcast-credits", "type: podcast-credits\ndraft: true")
	}
	public := s.build()
	for name, body := range htmlPages(t, public) {
		if len(indexLinks(body)) > 0 || strings.Contains(body, "#podcast-person-") {
			t.Errorf("%s links to the draft index", name)
		}
	}
	o := s.options()
	o.Preview = true
	preview, err := Build(o)
	if err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	equal(t, "preview link", indexLinks(page(t, preview, "@example-show")), []string{radioBase + "credits/"})
	checkLinks(t, preview, s.inventory("preview"))
}

// license describes the license section of a page, or nil if there is none.
func license(t *testing.T, body string) []string {
	t.Helper()
	var lines []string
	sections := licenseSection.FindAllStringSubmatch(body, -1)
	if len(sections) > 1 {
		t.Errorf("%d license sections", len(sections))
	}
	for _, s := range sections {
		lines = append(lines, "license "+s[1])
		for _, m := range licenseToken.FindAllStringSubmatch(s[2], -1) {
			if strings.HasPrefix(m[0], "<p>") {
				lines = append(lines, m[1])
			} else {
				lines = append(lines, "text"+m[2]+" "+m[3])
			}
		}
	}
	// No other place of the page may claim a license.
	if n := strings.Count(body, `rel="license"`); n != strings.Count(strings.Join(lines, "\n"), `rel="license"`) {
		t.Errorf("%d links with rel=license, not all in the section: %q", n, lines)
	}
	return lines
}

func TestRenderedLicenses(t *testing.T) {
	t.Parallel()
	s := bareCreditsSite(t, "{}\n")
	s.replace("hugo.toml", `id = "cc-by-4-0"`, "id = \"cc-by-4-0\"\nattribution = \"Site attribution\"\nexceptions = \"Site exceptions\"")
	s.write("data/podcasts/licenses.yaml", s.read("data/podcasts/licenses.yaml")+
		"cc-by-sa-4-0:\n  name: CC BY-SA 4.0\n  url: https://creativecommons.org/licenses/by-sa/4.0/\n")
	show := func(id, license string) {
		s.page("content/en/"+id+"/_index.md", "title: "+id+"\ntype: podcast-show\npodcast:\n  id: "+id+"\n"+license)
		s.page("content/ru/"+id+"/_index.md", "title: "+id+" ru\ntype: podcast-show\npodcast:\n  id: "+id)
	}
	show("plain", "")
	show("own", "  license: {id: all-rights-reserved, attribution: Show attribution, exceptions: Show exceptions}")
	show("off", "  license: {optOut: true}")
	const override = "  license: {id: cc-by-sa-4-0}\n"
	// Each episode is written in one language; those in Russian end in "-ru".
	for name, extra := range map[string]string{
		"en/plain/inherits":   "",
		"en/plain/override":   override,
		"en/plain/none":       "  license: {optOut: true}\n",
		"en/plain/reserved":   "  license: {id: all-rights-reserved}\n",
		"ru/plain/plain-ru":   "",
		"en/own/own-inherits": "",
		"en/own/own-override": override,
		"ru/own/own-ru":       "",
		"ru/own/override-ru":  "  license: {id: cc-by-sa-4-0, attribution: Episode attribution}\n",
		"en/off/off-inherits": "",
		"en/off/selects":      override,
	} {
		s.episodePage("content/"+name+".md", path.Base(name), "2024-01-01T00:00:00Z", extra, "")
	}
	public := s.build()

	const (
		by       = `<a href="https://creativecommons.org/licenses/by/4.0/" rel="license">CC BY 4.0</a>`
		sa       = `<a href="https://creativecommons.org/licenses/by-sa/4.0/" rel="license">CC BY-SA 4.0</a>`
		reserved = "All rights reserved"
		en       = ` lang="en-GB"`
	)
	site := func(lang string) []string {
		return []string{"license cc-by-4-0", by, "text" + lang + " Site attribution", "text" + lang + " Site exceptions"}
	}
	own := func(lang string) []string {
		return []string{"license all-rights-reserved", reserved, "text" + lang + " Show attribution", "text" + lang + " Show exceptions"}
	}
	saOnly := []string{"license cc-by-sa-4-0", sa}
	for name, want := range map[string][]string{
		"plain":             site(""),
		"plain/inherits":    site(""),
		"plain/override":    saOnly,
		"plain/none":        nil,
		"plain/reserved":    {"license all-rights-reserved", reserved},
		"ru/plain":          site(en),
		"ru/plain/plain-ru": site(en),
		"own":               own(""),
		"own/own-inherits":  own(""),
		"own/own-override":  saOnly,
		"ru/own":            own(en),
		"ru/own/own-ru":     own(en),
		// Its own text is in the language of the page.
		"ru/own/override-ru": {"license cc-by-sa-4-0", sa, "text Episode attribution"},
		"off":                nil,
		"off/off-inherits":   nil,
		"off/selects":        saOnly,
	} {
		equal(t, name, license(t, page(t, public, name)), want)
	}
}

func TestVerifyMissingCreditsIndex(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	if err := os.Remove(filepath.Join(public, "credits/index.html")); err != nil {
		t.Fatal(err)
	}
	wantError(t, "Verify", Verify(s.options(), public), "the credits index", "was not rendered")
}

func TestPlainHugoWithCreditsIndex(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if err := Prepare(s.options()); err != nil {
		t.Fatal(err)
	}
	hugo := func() (string, error) {
		cmd := exec.Command(hugoPath, "--noBuildLock")
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "HUGO_MODULE_PROXY=off")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	// The introduction is not in the catalog or a feed, so it may change.
	s.replace(indexFile, "None of them exist.", "A NEW INTRODUCTION.")
	if out, err := hugo(); err != nil {
		t.Fatalf("hugo after a new introduction: %v\n%s", err, out)
	}
	if !strings.Contains(s.read("public/credits/index.html"), "A NEW INTRODUCTION.") {
		t.Error("the new introduction was not rendered")
	}
	s.replace(indexFile, "title: Contributors", "title: Everyone")
	if out, err := hugo(); err == nil || !strings.Contains(out, "has changed since the catalog was prepared") {
		t.Errorf("hugo after a new title: %v\n%s", err, out)
	}
}

// TestCreditsIndexWithOldStrings has a site with its own copy of the interface strings,
// made before there was a credits index. Its links must not be empty.
func TestCreditsIndexWithOldStrings(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	config := strings.Replace(s.read("hugo.toml"), `defaultContentLanguage = "en"`, `defaultContentLanguage = "de"`, 1)
	s.write("hugo.toml", strings.Replace(config, "[languages.en]", "[languages.de]", 1))
	current := s.read("../i18n/en.toml")
	added := regexp.MustCompile(`(?m)^\[podcasts_(all_contributors|credits_of|appearance_show|appearance_episode)\]\nother = .*\n`)
	equal(t, "strings of the index", len(added.FindAllString(current, -1)), 4)
	s.write("i18n/de.toml", added.ReplaceAllString(current, ""))
	if _, err := Build(s.options()); err == nil {
		t.Error("the build succeeded without the strings of the index")
	}
	const want = `missing for the language "de": podcasts_all_contributors, podcasts_credits_of, podcasts_appearance_show, podcasts_appearance_episode; `
	if !strings.Contains(s.log.String(), want) {
		t.Errorf("the log lacks %s:\n%s", want, &s.log)
	}
	// Without an index the old copy is enough.
	for _, name := range []string{indexFile, "content/ru/credits.md"} {
		if err := os.Remove(s.path(name)); err != nil {
			t.Fatal(err)
		}
	}
	s.build()
}
