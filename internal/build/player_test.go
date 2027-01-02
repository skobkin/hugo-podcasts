package build

import (
	"encoding/json"
	"html"
	"maps"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// Tests of the server-rendered part of the player of an episode page.

var (
	playerElement  = regexp.MustCompile(`(?s)<podcast-player>.*?</podcast-player>`)
	playerTemplate = regexp.MustCompile(`(?s)<template data-podcast-strings="([^"]*)">.*?</template>`)
	audioAsset     = regexp.MustCompile(` data-podcast-asset="([^"]*)"`)
	playerStyle    = regexp.MustCompile(`<link rel="stylesheet" href="([^"]*/podcasts/player\.[0-9a-f]+\.css)" integrity="([^"]*)">`)
	playerScript   = regexp.MustCompile(`<script src="([^"]*/podcasts/player\.[0-9a-f]+\.js)" integrity="([^"]*)" defer></script>`)
	positionScript = regexp.MustCompile(`<script src="([^"]*/podcasts/position\.[0-9a-f]+\.js)" integrity="([^"]*)" data-podcast-site="([^"]*)" defer></script>`)
	rateOption     = regexp.MustCompile(`<option value="([^"]*)"( selected)?>([^<]*)</option>`)
)

// episodePages returns the pages of episodes, in every language.
func episodePages(t *testing.T, public string) map[string]string {
	t.Helper()
	pages := htmlPages(t, public)
	maps.DeleteFunc(pages, func(_, body string) bool { return !strings.Contains(body, " data-podcast-episode-page=") })
	if len(pages) == 0 {
		t.Fatal("there are no episode pages")
	}
	return pages
}

// checkNativePlayer expects the one player of a page and the link to its file.
func checkNativePlayer(t *testing.T, name, body string, assets map[string]inventory.Asset) {
	t.Helper()
	ref := audioAsset.FindStringSubmatch(audioElement.FindString(body))
	if ref == nil {
		t.Errorf("%s has no player", name)
		return
	}
	checkPlayer(t, name, body, assets[ref[1]].EffectiveURL)
}

// playerStrings reads the texts that the script gets.
func playerStrings(t *testing.T, name, body string) map[string]any {
	t.Helper()
	m := playerTemplate.FindStringSubmatch(body)
	if m == nil {
		t.Fatalf("%s has no template of the player", name)
	}
	var texts map[string]any
	if err := json.Unmarshal([]byte(html.UnescapeString(m[1])), &texts); err != nil {
		t.Fatalf("%s: %v: %s", name, err, m[1])
	}
	return texts
}

// samples is the map of one unit, with a form for each sample count.
func samples(one, few, many string) map[string]any {
	return map[string]any{"0": many, "1": one, "2": few, "3": few, "5": many, "6": many, "11": many, "20": many}
}

func TestPlayerMarkup(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	assets := s.inventory("production")

	languages := map[bool]int{}
	for name, body := range episodePages(t, public) {
		languages[strings.HasPrefix(name, "ru/")]++
		checkNativePlayer(t, name, body, assets)
		elements := playerElement.FindAllString(body, -1)
		if len(elements) != 1 || !audioElement.MatchString(elements[0]) {
			t.Errorf("%s: the player element does not hold the audio element", name)
			continue
		}
		equal(t, "templates of "+name, strings.Count(body, "<template"), 1)
		equal(t, "templates in the player of "+name, strings.Count(elements[0], "<template"), 1)
		// The link must work whatever the script does with the element.
		_, after, _ := strings.Cut(body, "</podcast-player>")
		if section, _, _ := strings.Cut(after, "</section>"); strings.Contains(elements[0], "<a ") || !strings.Contains(section, " data-podcast-asset=") {
			t.Errorf("%s: the link is not after the player element", name)
		}
		// Without the script there is nothing more to focus or to read.
		rest := playerTemplate.ReplaceAllString(body, "")
		for _, unwanted := range []string{"<button", "<input", "<select", "<svg", `role="status"`, "data-podcast-player", "data-podcast-skip"} {
			if strings.Contains(rest, unwanted) {
				t.Errorf("%s has %s outside the template", name, unwanted)
			}
		}
	}
	if languages[false] == 0 || languages[true] == 0 {
		t.Errorf("episode pages per language: %v", languages)
	}
}

func TestPlayerStrings(t *testing.T) {
	t.Parallel()
	public := newSite(t).build()

	for name, want := range map[string]struct {
		texts  map[string]any
		rates  []string
		labels []string // of the elements in the template
	}{
		"@example-show/episodes/getting-started": {
			map[string]any{
				"locale": "en-GB", "play": "Play", "pause": "Pause", "replay": "Play again", "retry": "Try again",
				"mute": "Mute", "unmute": "Unmute", "position": "{position} of {duration}", "rate": "{n}×", "loading": "Loading…",
				"slow":       "Loading is taking long. To try again, pause and then press Play.",
				"blocked":    "The browser did not start playback. Press Play again.",
				"network":    "The connection failed. Try again, or open the audio file with its link.",
				"failed":     "The recording could not be loaded, or this browser cannot play its format. Try again, or open the audio file with its link.",
				"unseekable": "Only the loaded part of the recording can be reached now.",
				"copied":     "Link copied: {position}.",
				"uncopied":   "The browser did not copy the link. Select it here and copy it by hand.",
				"hours":      samples("{n} hour", "{n} hours", "{n} hours"),
				"minutes":    samples("{n} minute", "{n} minutes", "{n} minutes"),
				"seconds":    samples("{n} second", "{n} seconds", "{n} seconds"),
			},
			[]string{"0.5×", "0.75×", "1×", "1.25×", "1.5×", "1.75×", "2×"},
			[]string{
				`aria-label="Back 15 seconds"`, `<span>15 s</span>`, `aria-label="Forward 30 seconds"`, `<span>30 s</span>`,
				`aria-label="Mute"`, `aria-label="Volume"`, `aria-label="Position"`, `<span>Speed</span>`, `<span>Show full player</span>`,
				`<span>Copy link at current time</span>`, `aria-label="Link at current time"`,
				`>You stopped at {position}. Press Play to continue.</p>`, `>Start over</button>`, `>Close</button>`,
			},
		},
		"ru/@example-show/episodes/getting-started": {
			map[string]any{
				"locale": "ru-RU", "play": "Слушать", "pause": "Пауза", "replay": "Слушать снова", "retry": "Повторить",
				"mute": "Выключить звук", "unmute": "Включить звук", "position": "{position}, всего {duration}", "rate": "{n}×", "loading": "Загрузка…",
				"slow":       "Загрузка идёт долго. Чтобы попробовать ещё раз, поставьте на паузу и снова нажмите «Слушать».",
				"blocked":    "Браузер не начал воспроизведение. Нажмите «Слушать» ещё раз.",
				"network":    "Сбой соединения. Попробуйте ещё раз или откройте аудиофайл по ссылке.",
				"failed":     "Не удалось загрузить запись, или браузер не поддерживает её формат. Попробуйте ещё раз или откройте аудиофайл по ссылке.",
				"unseekable": "Сейчас можно перейти только к загруженной части записи.",
				"copied":     "Ссылка скопирована: {position}.",
				"uncopied":   "Браузер не скопировал ссылку. Выделите её здесь и скопируйте вручную.",
				"hours":      samples("{n} час", "{n} часа", "{n} часов"),
				"minutes":    samples("{n} минута", "{n} минуты", "{n} минут"),
				"seconds":    samples("{n} секунда", "{n} секунды", "{n} секунд"),
			},
			[]string{"0,5×", "0,75×", "1×", "1,25×", "1,5×", "1,75×", "2×"},
			[]string{
				`aria-label="Назад на 15 секунд"`, `<span>15 с</span>`, `aria-label="Вперёд на 30 секунд"`, `<span>30 с</span>`,
				`aria-label="Выключить звук"`, `aria-label="Громкость"`, `aria-label="Позиция"`, `<span>Скорость</span>`, `<span>Показать полный плеер</span>`,
				`<span>Скопировать ссылку на текущий момент</span>`, `aria-label="Ссылка на текущий момент"`,
				`>Вы остановились на отметке {position}. Чтобы продолжить, нажмите «Слушать».</p>`, `>Начать сначала</button>`, `>Закрыть</button>`,
			},
		},
	} {
		body := page(t, public, name)
		equal(t, "texts of "+name, playerStrings(t, name, body), want.texts)

		var values, labels, selected []string
		for _, m := range rateOption.FindAllStringSubmatch(body, -1) {
			values, labels = append(values, m[1]), append(labels, html.UnescapeString(m[3]))
			if m[2] != "" {
				selected = append(selected, m[1])
			}
		}
		// The script reads the values, so they do not depend on the language.
		equal(t, "rates of "+name, values, []string{"0.5", "0.75", "1", "1.25", "1.5", "1.75", "2"})
		equal(t, "rate labels of "+name, labels, want.rates)
		equal(t, "selected rate of "+name, selected, []string{"1"})
		template := html.UnescapeString(playerTemplate.FindString(body))
		for _, label := range want.labels {
			if !strings.Contains(template, label) {
				t.Errorf("%s: the template lacks %s", name, label)
			}
		}
	}
}

// A site's own strings from before links and saved positions still build, and
// leave out only the parts that need the new ones.
func TestPlayerWithoutNewStrings(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	config := strings.Replace(s.read("hugo.toml"), `defaultContentLanguage = "en"`, `defaultContentLanguage = "de"`, 1)
	s.write("hugo.toml", strings.Replace(config, "[languages.en]", "[languages.de]", 1))
	old := s.read("../i18n/en.toml")
	for _, name := range []string{"copy", "copied", "uncopied", "link", "close", "saved", "restart"} {
		block := "[podcasts_player_" + name + "]\n"
		before, after, found := strings.Cut(old, block)
		_, after, ends := strings.Cut(after, "\n\n")
		if !found || !ends {
			t.Fatalf("en.toml has no %s", block)
		}
		old = before + after
	}
	s.write("i18n/de.toml", old)
	public := s.build()

	const name = "@example-show/episodes/getting-started"
	body := page(t, public, name)
	checkNativePlayer(t, name, body, s.inventory("production"))
	template := playerTemplate.FindString(body)
	for _, part := range []string{"play", "seek", "elapsed", "total", "status", "rate", "volume"} {
		if !strings.Contains(template, `data-podcast-player="`+part+`"`) {
			t.Errorf("the template lacks %s", part)
		}
	}
	for _, part := range []string{`data-podcast-player="copy"`, `data-podcast-player="link"`, `data-podcast-player="close"`, "data-podcast-saved"} {
		if strings.Contains(template, part) {
			t.Errorf("the template has %s without its text", part)
		}
	}
}

// Translations and titles are text, whatever characters they have.
func TestPlayerEscaping(t *testing.T) {
	t.Parallel()
	const (
		odd   = `"two" 'one' <b>bold</b> & &amp; <!-- c --> </template> end`
		title = `Say "no" & 'yes' <i>now</i> </template> end`
	)
	s := newSite(t)
	overrides := ""
	for _, name := range []string{"player_play", "player_mute", "player_volume", "player_blocked", "player_position", "player_rate", "duration_s"} {
		overrides += "\n[podcasts_" + name + "]\nother = " + strconv.Quote(odd) + "\n"
	}
	overrides += "\n[podcasts_player]\nother = " + strconv.Quote(odd+" {{ .Title }}") + "\n"
	overrides += "\n[podcasts_player_hours]\none = " + strconv.Quote(odd) + "\nother = " + strconv.Quote(odd) + "\n"
	s.write("i18n/en.toml", s.read("i18n/en.toml")+overrides)
	s.replace(pilotFile, "title: Getting started", "title: '"+strings.ReplaceAll(title, "'", "''")+"'")
	public := s.build()

	const name = "@example-show/episodes/getting-started"
	body := page(t, public, name)
	texts := playerStrings(t, name, body)
	for _, key := range []string{"play", "mute", "blocked", "position", "rate"} {
		equal(t, key, texts[key], any(odd))
	}
	equal(t, "hours", texts["hours"], any(samples(odd, odd, odd)))

	attribute := func(pattern string) string {
		m := regexp.MustCompile(pattern).FindStringSubmatch(body)
		if m == nil {
			t.Fatalf("no match of %s", pattern)
		}
		return html.UnescapeString(m[1])
	}
	equal(t, "region", attribute(`role="region" aria-label="([^"]*)"`), odd+" "+title)
	equal(t, "mute button", attribute(`data-podcast-player="mute" aria-label="([^"]*)"`), odd)
	equal(t, "volume", attribute(`data-podcast-player="volume" aria-label="([^"]*)"`), odd)
	equal(t, "play button", attribute(`<span>([^<]*)</span>\s*</button>`), odd)
	equal(t, "audio element", attribute(`<audio [^>]*aria-label="([^"]*)"`), "Audio file of “"+title+"”")

	equal(t, "ends of templates", strings.Count(body, "</template>"), 1)
	for _, markup := range []string{"<b>", "<i>", "<!-- c"} {
		if strings.Contains(body, markup) {
			t.Errorf("the page has the raw markup %s", markup)
		}
	}
}

// Only episode pages load the player, under any base address.
func TestPlayerFiles(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, example, baseURL, base string }{
		{"example", "exampleSite", "", "/radio/"},
		{"local example", "exampleLocalSite", "", "/show/"},
		{"other address", "exampleSite", "https://other.example.net/a/b/", "/a/b/"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			s := copySite(t, tc.example)
			o := s.options()
			o.BaseURL = tc.baseURL
			public, err := Build(o)
			if err != nil {
				t.Fatalf("%v\n%s", err, &s.log)
			}
			episodes := episodePages(t, public)
			for name, body := range htmlPages(t, public) {
				_, episode := episodes[name]
				style, script, position := playerStyle.FindStringSubmatch(body), playerScript.FindStringSubmatch(body), positionScript.FindStringSubmatch(body)
				if (style != nil) != episode || (script != nil) != episode || (position != nil) != episode {
					t.Errorf("%s: episode page %t, has the style %t and the scripts %t and %t", name, episode, style != nil, script != nil, position != nil)
					continue
				}
				equal(t, name+" has the copy script", moduleScript.MatchString(body), strings.Contains(body, "data-podcast-copy "))
				if !episode {
					if strings.Contains(body, "podcast-player") || strings.Contains(body, "<template") {
						t.Errorf("%s has parts of the player", name)
					}
					continue
				}
				equal(t, "player style", integrityOf(t, public, tc.base, style[1], style[2]), readFile(t, filepath.Join(repository, "assets/podcasts/player.css")))
				equal(t, "player script", integrityOf(t, public, tc.base, script[1], script[2]), readFile(t, filepath.Join(repository, "assets/podcasts/player.js")))
				equal(t, "position script", integrityOf(t, public, tc.base, position[1], position[2]), readFile(t, filepath.Join(repository, "assets/podcasts/position.js")))
				equal(t, "site of "+name, position[3], tc.base) // the same in every language
				// It uses the player.
				if strings.Index(body, position[0]) < strings.Index(body, script[0]) {
					t.Errorf("%s: the position script comes before the player", name)
				}
				// The rules of the player come after those of the pages.
				if module := moduleStyle.FindStringIndex(body); module == nil || module[0] > strings.Index(body, style[0]) {
					t.Errorf("%s: the player style does not follow the style of the module", name)
				}
			}
		})
	}
}

// With canonifyURLs, relURL leaves out the path of the base address.
func TestPlayerSiteWithCanonifyURLs(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("hugo.toml", "canonifyURLs = true\n"+s.read("hugo.toml"))
	site := regexp.MustCompile(` data-podcast-site="([^"]*)"`)
	for name, body := range episodePages(t, s.build()) {
		m := site.FindStringSubmatch(body)
		if m == nil {
			t.Errorf("%s does not name its site", name)
			continue
		}
		equal(t, "site of "+name, m[1], "/radio/")
	}
}

func TestPlayerFallbacks(t *testing.T) {
	t.Parallel()

	t.Run("theme without head", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		s.write("layouts/baseof.html", `<!DOCTYPE html><html lang="{{ site.Language.Locale }}"><head><title>{{ .Title }}</title></head><body><main>{{ block "main" . }}{{ end }}</main></body></html>`)
		public := s.build()
		assets := s.inventory("production")
		for name, body := range episodePages(t, public) {
			checkNativePlayer(t, name, body, assets)
			if strings.Contains(body, "<script") || strings.Contains(body, "stylesheet") {
				t.Errorf("%s loads something by itself", name)
			}
		}
	})

	// A copy of the partial as it was before the player keeps the browser's own
	// control, and the audio element is the same.
	t.Run("previous audio", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		current := episodePages(t, s.build())
		previousTemplates(t, s, "audio")
		public := s.build()
		assets := s.inventory("production")
		for name, body := range episodePages(t, public) {
			checkNativePlayer(t, name, body, assets)
			if strings.Contains(body, "<podcast-player") || strings.Contains(body, "<template") {
				t.Errorf("%s has parts of the player", name)
			}
			equal(t, "audio element of "+name, audioElement.FindString(body), audioElement.FindString(current[name]))
		}
	})

	// The older copy of the page calls no player partial and only links the file.
	t.Run("previous episode-page", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		previousTemplates(t, s, "episode-page")
		for name, body := range episodePages(t, s.build()) {
			if strings.Contains(body, "<audio") || strings.Contains(body, "<podcast-player") || strings.Contains(body, "<template") {
				t.Errorf("%s has a player", name)
			}
			if !audioAsset.MatchString(body) {
				t.Errorf("%s has no link to a file", name)
			}
		}
	})

	for name, own := range map[string]string{"empty": "", "comment": "{{/* The browser's own control. */}}"} {
		t.Run("own "+name+" player-head", func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			current := htmlPages(t, s.build())
			s.write("layouts/_partials/podcasts/player-head.html", own)
			changed := htmlPages(t, s.build())
			equal(t, "pages", slices.Sorted(maps.Keys(changed)), slices.Sorted(maps.Keys(current)))
			for page, body := range changed {
				want := current[page]
				for _, file := range []*regexp.Regexp{playerStyle, playerScript, positionScript} {
					want = file.ReplaceAllString(want, "")
				}
				if body != want {
					t.Errorf("%s differs in more than the files of the player", page)
				}
			}
		})
	}
}

func TestPlayerAddsNothingToFeeds(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	feeds := func() map[string]string {
		out := tree(t, s.build())
		maps.DeleteFunc(out, func(name, _ string) bool { return path.Ext(name) != ".xml" })
		return out
	}
	with := feeds()
	previousTemplates(t, s, "audio")
	s.write("layouts/_partials/podcasts/player-head.html", "")
	sameTree(t, "feeds", with, feeds())
}
