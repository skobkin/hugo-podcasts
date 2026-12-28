package content_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
)

const base = "https://site.example.org/radio/"

// site builds a source document the way the catalog template writes it.
type site struct {
	t *testing.T
	content.Source
}

func newSite(t *testing.T) *site {
	s := &site{t: t}
	s.BaseURL = base
	s.Languages = []content.Language{
		{Key: "en", Locale: "en-GB", BaseURL: base, Default: true},
		{Key: "ru", Locale: "ru-RU", BaseURL: base},
	}
	s.Data.People = map[string]json.RawMessage{
		"ada":   json.RawMessage(`{"name": "Ada Example", "avatar": "images/ada.png"}`),
		"brook": json.RawMessage(`{"name": "Brook Sample"}`),
	}
	s.Data.Licenses = map[string]json.RawMessage{
		"cc-by":    json.RawMessage(`{"name": "CC BY 4.0", "url": "https://creativecommons.org/licenses/by/4.0/"}`),
		"reserved": json.RawMessage(`{"name": "All rights reserved"}`),
	}
	s.Data.Assets = map[string]json.RawMessage{}
	return s
}

// add appends a page. The path is a Hugo page path; translations share it.
func (s *site) add(pagePath, language, kind, pageType, podcast string) *content.SourcePage {
	s.t.Helper()
	prefix := ""
	if language != "en" {
		prefix = language + "/"
	}
	outputs, err := json.Marshal(map[string]any{"outputs": []map[string]string{
		{"format": "html", "url": base + prefix + strings.TrimPrefix(pagePath, "/") + "/"},
	}})
	if err != nil {
		s.t.Fatal(err)
	}
	var p content.SourcePage
	if err := json.Unmarshal(outputs, &p); err != nil {
		s.t.Fatal(err)
	}
	p.Path, p.Language, p.Kind, p.Type = pagePath, language, kind, pageType
	p.File = language + pagePath + ".md"
	p.Title = "Title of " + p.File
	p.TranslationKey = pagePath
	p.Digest = "digest of " + p.File
	p.PublishDate = date("2024-01-01T00:00:00Z")
	if podcast != "" {
		p.Podcast = json.RawMessage(podcast)
	}
	s.Pages = append(s.Pages, p)
	return &s.Pages[len(s.Pages)-1]
}

func (s *site) show(pagePath, language, podcast string) *content.SourcePage {
	s.t.Helper()
	return s.add(pagePath, language, "section", content.ShowPageType, podcast)
}

func (s *site) episode(pagePath, language, podcast string) *content.SourcePage {
	s.t.Helper()
	return s.add(pagePath, language, "page", content.EpisodePageType, podcast)
}

func date(v string) time.Time {
	d, err := time.Parse(time.RFC3339, v)
	if err != nil {
		panic(err)
	}
	return d
}

// ep returns valid episode metadata; extra is appended as further fields.
func ep(id, extra string) string {
	m := `{"id": "` + id + `", "guid": "urn:example:` + id + `", "audio": "audio/` + id + `.mp3"`
	if extra != "" {
		m += ", " + extra
	}
	return m + "}"
}

func (s *site) resolve() *content.Result {
	s.t.Helper()
	r, err := content.Resolve(&s.Source, false)
	if err != nil {
		s.t.Fatalf("Resolve: %v", err)
	}
	return r
}

// fails expects one diagnostic line that contains all the given parts.
func (s *site) fails(parts ...string) {
	s.t.Helper()
	r, err := content.Resolve(&s.Source, false)
	if err == nil {
		s.t.Fatalf("Resolve succeeded with %d shows; want a diagnostic with %q", len(r.Catalog.Shows), parts)
	}
	for line := range strings.SplitSeq(err.Error(), "\n") {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) }) {
			return
		}
	}
	s.t.Errorf("no diagnostic contains all of %q:\n%v", parts, err)
}

// one is a site with a show "s" and an episode "a".
func one(t *testing.T, showExtra, episodeExtra string) *site {
	t.Helper()
	s := newSite(t)
	showMeta := `{"id": "s", "author": "Example"`
	if showExtra != "" {
		showMeta += ", " + showExtra
	}
	s.show("/s", "en", showMeta+"}")
	s.episode("/s/episodes/a", "en", ep("a", episodeExtra))
	return s
}

func TestDefaults(t *testing.T) {
	r := one(t, "", "").resolve()
	c := r.Catalog
	if c.Schema != content.CatalogSchema || c.Version != content.CatalogVersion || c.Profile != "production" || c.MediaRoot != "media" {
		t.Errorf("catalog header = %q %d %q %q", c.Schema, c.Version, c.Profile, c.MediaRoot)
	}
	if r.Settings.Media.Mode != "local" {
		t.Errorf("default mode = %q", r.Settings.Media.Mode)
	}
	show := c.Shows[0]
	if show.ShowType != "episodic" || show.InlineChapters != "off" || show.FeedLanguage != "en-GB" ||
		!slices.Equal(show.SpokenLanguages, []string{"en-GB"}) || show.PrimaryLanguage != "en" ||
		show.Explicit != nil || show.License != nil || show.Feed.Path != "s/feed.xml" {
		t.Errorf("show defaults = %+v", show)
	}
	e := show.Episodes[0]
	if e.EpisodeType != "full" || e.InlineChapters != "off" || e.Audio != "episode/s/a/audio" ||
		e.Explicit != nil || e.EffectiveExplicit != nil || e.Season != nil || e.Episode != nil ||
		e.Duration != nil || !slices.Equal(e.SpokenLanguages, show.SpokenLanguages) {
		t.Errorf("episode defaults = %+v", e)
	}
	want := content.PageRef{Show: "s", Episode: "a", Digest: "digest of en/s/episodes/a.md"}
	if got := c.Pages["en:/s/episodes/a"]; got != want {
		t.Errorf("page ref = %+v, want %+v", got, want)
	}
}

func TestExplicit(t *testing.T) {
	show := func(v *bool) string {
		switch {
		case v == nil:
			return "null"
		case *v:
			return "true"
		}
		return "false"
	}
	yes, no := true, false
	for _, showValue := range []*bool{nil, &yes, &no} {
		for _, own := range []*bool{nil, &yes, &no} {
			showExtra, extra := "", ""
			if showValue != nil {
				showExtra = `"explicit": ` + show(showValue)
			}
			if own != nil {
				extra = `"explicit": ` + show(own)
			}
			e := one(t, showExtra, extra).resolve().Catalog.Shows[0].Episodes[0]
			effective := own
			if effective == nil {
				effective = showValue
			}
			if show(e.Explicit) != show(own) || show(e.EffectiveExplicit) != show(effective) {
				t.Errorf("show %s, episode %s: explicit %s, effective %s; want %s, %s", show(showValue), show(own),
					show(e.Explicit), show(e.EffectiveExplicit), show(own), show(effective))
			}
		}
	}
}

func TestGUID(t *testing.T) {
	for _, tc := range []struct{ name, guid, value, flag string }{
		{"string", `"http://Old.Example.net/?p=12&x=%7e "`, "http://Old.Example.net/?p=12&x=%7e ", "omitted"},
		{"omitted", `{"value": "urn:example:1"}`, "urn:example:1", "omitted"},
		{"false", `{"value": "urn:example:1", "isPermaLink": false}`, "urn:example:1", "false"},
		{"true", `{"value": "https://site.example.org/a/", "isPermaLink": true}`, "https://site.example.org/a/", "true"},
	} {
		s := newSite(t)
		s.show("/s", "en", `{"id": "s", "author": "Example"}`)
		s.episode("/s/a", "en", `{"id": "a", "audio": "a.mp3", "guid": `+tc.guid+`}`)
		g := s.resolve().Catalog.Shows[0].Episodes[0].GUID
		flag := "omitted"
		if g.IsPermaLink != nil {
			flag = map[bool]string{true: "true", false: "false"}[*g.IsPermaLink]
		}
		if g.Value != tc.value || flag != tc.flag {
			t.Errorf("%s: GUID = %q, isPermaLink %s; want %q, %s", tc.name, g.Value, flag, tc.value, tc.flag)
		}
	}
}

// TestPermalinkNeedsAHost checks the errors for a flag that is wrong, and that
// the value is accepted without it.
func TestPermalinkNeedsAHost(t *testing.T) {
	for _, value := range []string{"https://?p=1", "https:///episode", "https://#fragment", "urn:example:1"} {
		for flag, valid := range map[string]bool{`, "isPermaLink": true`: false, `, "isPermaLink": false`: true, ``: true} {
			s := newSite(t)
			s.show("/s", "en", `{"id": "s", "author": "Example"}`)
			s.episode("/s/a", "en", `{"id": "a", "audio": "a.mp3", "guid": {"value": "`+value+`"`+flag+`}}`)
			if !valid {
				s.fails("en/s/a.md", "podcast.guid", "isPermaLink is true", "host name")
			} else if got := s.resolve().Catalog.Shows[0].Episodes[0].GUID.Value; got != value {
				t.Errorf("GUID = %q, want %q", got, value)
			}
		}
	}
}

func TestMissingGUID(t *testing.T) {
	for _, guid := range []string{``, `"guid": "",`} {
		s := newSite(t)
		s.show("/s", "en", `{"id": "s", "author": "Example"}`)
		s.episode("/s/a", "en", `{"id": "a", `+guid+` "audio": "a.mp3"}`)
		s.fails("en/s/a.md", "podcast.guid", `guid: "`+base+`s/a/"`)

		r, err := content.Resolve(&s.Source, true)
		if err != nil {
			t.Fatalf("preview: %v", err)
		}
		if r.Catalog.Profile != "preview" || r.Catalog.Shows[0].Episodes[0].GUID != nil {
			t.Errorf("preview must keep the GUID absent, got %+v", r.Catalog.Shows[0].Episodes[0].GUID)
		}
		if w := strings.Join(r.Warnings, "\n"); !strings.Contains(w, "en/s/a.md") || !strings.Contains(w, "podcast.guid") || strings.Contains(w, base) {
			t.Errorf("warnings = %q", w)
		}
	}
}

func TestNumericIdentifiers(t *testing.T) {
	for _, tc := range []struct{ name, show, episode, file, field string }{
		{"show ID", `{"id": 7}`, ep("a", ""), "en/s.md", "podcast.id"},
		{"episode ID", `{"id": "s", "author": "Example"}`, `{"id": 7, "guid": "g", "audio": "a.mp3"}`, "en/s/a.md", "podcast.id"},
		{"episode GUID", `{"id": "s", "author": "Example"}`, `{"id": "a", "guid": 12, "audio": "a.mp3"}`, "en/s/a.md", "guid"},
		{"show GUID", `{"id": "s", "guid": 12}`, ep("a", ""), "en/s.md", "guid"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSite(t)
			s.show("/s", "en", tc.show)
			s.episode("/s/a", "en", tc.episode)
			s.fails(tc.file, tc.field, "quote")
		})
	}
}

func TestDuplicates(t *testing.T) {
	t.Run("show ID", func(t *testing.T) {
		s := newSite(t)
		s.show("/one", "en", `{"id": "s", "author": "Example"}`)
		s.show("/two", "en", `{"id": "s", "author": "Example"}`)
		s.fails("en/two.md", "podcast.id", `duplicate show ID "s"`, "en/one.md")
	})
	t.Run("episode ID", func(t *testing.T) {
		s := one(t, "", "")
		s.episode("/s/episodes/b", "en", `{"id": "a", "guid": "other", "audio": "b.mp3"}`)
		s.fails("en/s/episodes/b.md", "podcast.id", `duplicate episode ID "a"`, "en/s/episodes/a.md")
	})
	t.Run("episode GUID", func(t *testing.T) {
		s := one(t, "", "")
		s.episode("/s/episodes/b", "en", `{"id": "b", "guid": "urn:example:a", "audio": "b.mp3"}`)
		s.fails("en/s/episodes/b.md", "podcast.guid", `episode "a"`)
	})
	t.Run("show GUID", func(t *testing.T) {
		s := newSite(t)
		s.show("/one", "en", `{"id": "one", "guid": "g"}`)
		s.show("/two", "en", `{"id": "two", "guid": "g"}`)
		s.fails("en/two.md", "podcast.guid", `show "one"`)
	})
	t.Run("same ID and GUID in two shows", func(t *testing.T) {
		s := one(t, "", "")
		s.show("/t", "en", `{"id": "t", "author": "Example"}`)
		s.episode("/t/a", "en", ep("a", ""))
		shows := s.resolve().Catalog.Shows
		if len(shows) != 2 || len(shows[0].Episodes) != 1 || len(shows[1].Episodes) != 1 {
			t.Errorf("shows = %+v", shows)
		}
	})
}

func TestTranslations(t *testing.T) {
	s := one(t, "", "")
	s.show("/s", "ru", `{"id": "s"}`)
	s.episode("/s/episodes/a", "ru", `{"id": "a"}`)
	// The translation comes first to show that order does not select the primary page.
	slices.Reverse(s.Pages)
	r := s.resolve()
	show := r.Catalog.Shows[0]
	if len(r.Catalog.Shows) != 1 || len(show.Episodes) != 1 {
		t.Fatalf("translations must merge: %+v", r.Catalog.Shows)
	}
	e := show.Episodes[0]
	if e.PrimaryLanguage != "en" || !slices.Equal(slices.Sorted(maps.Keys(e.Pages)), []string{"en", "ru"}) ||
		e.Pages["ru"].Title != "Title of ru/s/episodes/a.md" {
		t.Errorf("episode = %+v", e)
	}
	if len(r.Assets) != 1 {
		t.Errorf("a translation must not duplicate media: %+v", r.Assets)
	}
}

func TestTranslatedEpisodeBelowUntranslatedShow(t *testing.T) {
	s := one(t, "", "")
	s.episode("/s/episodes/a", "ru", `{"id": "a"}`)
	show := s.resolve().Catalog.Shows[0]
	if len(show.Pages) != 1 || len(show.Episodes) != 1 || len(show.Episodes[0].Pages) != 2 {
		t.Errorf("show = %+v", show)
	}
}

func TestTranslationErrors(t *testing.T) {
	t.Run("two translations with metadata", func(t *testing.T) {
		s := one(t, "", "")
		s.episode("/s/episodes/a", "ru", ep("a", ""))
		s.fails("ru/s/episodes/a.md", "podcast", "en/s/episodes/a.md", "only one translation")
	})
	t.Run("primary page missing", func(t *testing.T) {
		s := newSite(t)
		s.show("/s", "en", `{"id": "s", "author": "Example"}`)
		s.episode("/s/a", "ru", `{"id": "a"}`)
		s.fails("ru/s/a.md", "podcast", "only an ID", "missing")
	})
	t.Run("show with only an ID in another language", func(t *testing.T) {
		s := newSite(t)
		s.show("/s", "ru", `{"id": "s"}`)
		s.fails("ru/s.md", "podcast", "only an ID", "missing")
	})
	t.Run("same ID without translation link", func(t *testing.T) {
		s := one(t, "", "")
		s.episode("/s/episodes/b", "ru", `{"id": "a"}`)
		s.fails("ru/s/episodes/b.md", "podcast.id", `"a"`, "en/s/episodes/a.md", "translation")
	})
	t.Run("linked translations with different IDs", func(t *testing.T) {
		s := one(t, "", "")
		s.episode("/s/episodes/a", "ru", ep("b", ""))
		// Groups are visited by ID, so the Russian page "b" is reported.
		s.fails("ru/s/episodes/a.md", "podcast.id", "en/s/episodes/a.md", `"a"`)
	})
}

func TestOrder(t *testing.T) {
	s := newSite(t)
	s.show("/s", "en", `{"id": "s", "author": "Example"}`)
	for _, e := range [][2]string{
		{"old", "2024-01-01T00:00:00Z"},
		{"tie-b", "2024-03-15T08:00:00Z"},
		// Lexically later than the tie, but an earlier instant.
		{"middle", "2024-03-15T09:30:00+02:00"},
		{"tie-a", "2024-03-15T09:00:00+01:00"},
		{"new", "2024-03-15T07:30:00-01:00"},
	} {
		s.episode("/s/"+e[0], "en", ep(e[0], "")).PublishDate = date(e[1])
	}
	var got []string
	for _, e := range s.resolve().Catalog.Shows[0].Episodes {
		got = append(got, e.ID)
	}
	if want := []string{"new", "tie-a", "tie-b", "middle", "old"}; !slices.Equal(got, want) {
		t.Errorf("order = %q, want %q", got, want)
	}
}

func TestMissingDate(t *testing.T) {
	s := one(t, "", "")
	s.Pages[1].PublishDate = time.Time{}
	s.fails("en/s/episodes/a.md", "date", "required")
}

func TestMissingTitle(t *testing.T) {
	for i, file := range []string{"en/s.md", "en/s/episodes/a.md"} {
		s := one(t, "", "")
		s.Pages[i].Title = " "
		s.fails(file, "title", "is required")
	}
}

func TestMissingReferences(t *testing.T) {
	for _, tc := range []struct{ name, extra, field, value string }{
		{"person", `"credits": [{"person": "nobody", "roles": ["host"]}]`, "podcast.credits[0].person", `"nobody"`},
		{"license", `"license": {"id": "gone"}`, "podcast.license.id", `"gone"`},
		{"shared asset", `"artwork": {"ref": "gone"}`, "podcast.artwork.ref", `"gone"`},
		{"shared transcript", `"transcripts": [{"ref": "gone"}]`, "podcast.transcripts[0].ref", `"gone"`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			one(t, "", tc.extra).fails("en/s/episodes/a.md", tc.field, tc.value)
		})
	}
	t.Run("no audio", func(t *testing.T) {
		s := newSite(t)
		s.show("/s", "en", `{"id": "s", "author": "Example"}`)
		s.episode("/s/a", "en", `{"id": "a", "guid": "g"}`)
		s.fails("en/s/a.md", "podcast.audio", "required")
	})
}

func TestCredits(t *testing.T) {
	s := one(t, "", `"credits": [
		{"person": "ada", "group": "cast", "roles": ["host", "host"]},
		{"person": "ada", "group": "crew", "roles": ["composer", "host"]},
		{"person": "ada", "group": "cast", "roles": ["host"]}
	]`)
	r := s.resolve()
	want := []content.Credit{
		{Person: "ada", Group: "cast", Role: "host"},
		{Person: "ada", Group: "crew", Role: "composer"},
		{Person: "ada", Group: "crew", Role: "host"},
	}
	if got := r.Catalog.Shows[0].Episodes[0].Credits; !slices.Equal(got, want) {
		t.Errorf("credits = %+v, want %+v", got, want)
	}
	if got := slices.Collect(maps.Keys(r.Catalog.People)); !slices.Equal(got, []string{"ada"}) {
		t.Errorf("only credited people belong in the catalog, got %q", got)
	}
	if r.Catalog.People["ada"].Avatar != "person/ada/avatar" {
		t.Errorf("avatar = %q", r.Catalog.People["ada"].Avatar)
	}
}

func TestLicense(t *testing.T) {
	for _, tc := range []struct {
		name, site, show, episode string
		wantShow, wantEpisode     string
	}{
		{name: "none"},
		{name: "site", site: `{"id": "cc-by"}`, wantShow: "cc-by", wantEpisode: "cc-by"},
		{name: "show", site: `{"id": "cc-by"}`, show: `{"id": "reserved"}`, wantShow: "reserved", wantEpisode: "reserved"},
		{name: "episode", show: `{"id": "reserved"}`, episode: `{"id": "cc-by"}`, wantShow: "reserved", wantEpisode: "cc-by"},
		{name: "show opts out", site: `{"id": "cc-by"}`, show: `{"optOut": true}`},
		{name: "episode opts out", site: `{"id": "cc-by"}`, episode: `{"optOut": true}`, wantShow: "cc-by"},
		{name: "episode under opted out show", show: `{"optOut": true}`, episode: `{"id": "cc-by"}`, wantEpisode: "cc-by"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			field := func(v string) string {
				if v == "" {
					return ""
				}
				return `"license": ` + v
			}
			s := one(t, field(tc.show), field(tc.episode))
			if tc.site != "" {
				s.Settings = json.RawMessage(`{` + field(tc.site) + `}`)
			}
			show := s.resolve().Catalog.Shows[0]
			id := func(l *content.License) string {
				if l == nil {
					return ""
				}
				return l.ID
			}
			if id(show.License) != tc.wantShow || id(show.Episodes[0].License) != tc.wantEpisode {
				t.Errorf("licenses = %q, %q; want %q, %q", id(show.License), id(show.Episodes[0].License), tc.wantShow, tc.wantEpisode)
			}
		})
	}
	t.Run("override replaces attribution", func(t *testing.T) {
		show := one(t, `"license": {"id": "cc-by", "attribution": "Show", "exceptions": "Music"}`,
			`"license": {"id": "cc-by"}`).resolve().Catalog.Shows[0]
		if l := show.Episodes[0].License; l.Attribution != "" || l.Exceptions != "" || l.Name != "CC BY 4.0" {
			t.Errorf("episode license = %+v", l)
		}
	})
	t.Run("opt out with other fields", func(t *testing.T) {
		one(t, "", `"license": {"optOut": true, "id": "cc-by"}`).fails("en/s/episodes/a.md", "podcast.license", "optOut")
	})
}

func TestInvalidMetadata(t *testing.T) {
	t.Run("unknown episode field", func(t *testing.T) {
		one(t, "", `"sesaon": 1`).fails("en/s/episodes/a.md", "podcast", `"sesaon"`)
	})
	t.Run("unknown show field", func(t *testing.T) {
		one(t, `"autor": "x"`, "").fails("en/s.md", "podcast", `"autor"`)
	})
	t.Run("unknown setting", func(t *testing.T) {
		s := one(t, "", "")
		s.Settings = json.RawMessage(`{"medai": {}}`)
		s.fails("site configuration", "params.podcasts", `"medai"`)
	})
	t.Run("other page type", func(t *testing.T) {
		s := one(t, "", "")
		s.add("/about", "en", "page", "page", `{"id": "about"}`)
		s.fails("en/about.md", "type", content.ShowPageType, content.EpisodePageType)
	})
	t.Run("episode outside a show", func(t *testing.T) {
		s := one(t, "", "")
		s.episode("/elsewhere/b", "en", ep("b", ""))
		s.fails("en/elsewhere/b.md", "below a section", content.ShowPageType)
	})
}

func TestOrdinaryPagesAreAccepted(t *testing.T) {
	s := one(t, "", "")
	s.add("/about", "en", "page", "page", "")
	s.add("/contact", "en", "page", "page", "null")
	if pages := s.resolve().Catalog.Pages; len(pages) != 2 {
		t.Errorf("only podcast pages belong in the catalog: %v", pages)
	}
}

func TestTranscripts(t *testing.T) {
	s := one(t, "", "")
	s.Pages[1].Podcast = json.RawMessage(ep("a", `"spokenLanguages": ["de", "en"], "transcripts": [
		{"source": "texts/a.SRT"},
		{"source": "texts/a.ru.vtt", "language": "ru"},
		{"source": "texts/a.txt", "format": "HTML"},
		{"ref": "notes"}
	]`))
	s.Data.Assets["notes"] = json.RawMessage(`{"source": "texts/notes.json"}`)
	got := s.resolve().Catalog.Shows[0].Episodes[0].Transcripts
	want := []content.Transcript{
		{Asset: "episode/s/a/transcript/de.srt", Language: "de", Format: "srt"},
		{Asset: "episode/s/a/transcript/ru.vtt", Language: "ru", Format: "vtt"},
		{Asset: "episode/s/a/transcript/de.html", Language: "de", Format: "html"},
		{Asset: "shared/notes", Language: "de", Format: "json"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("transcripts = %+v, want %+v", got, want)
	}

	one(t, "", `"transcripts": [{"source": "a.srt"}, {"source": "b.srt", "language": "en-GB"}]`).
		fails("en/s/episodes/a.md", "podcast.transcripts[1]", `"en-GB"`, `"srt"`)
}

func TestTranscriptRel(t *testing.T) {
	s := one(t, "", `"spokenLanguages": ["de"], "transcripts": [
		{"source": "a.srt", "rel": "captions"},
		{"source": "a.vtt", "language": "en-GB", "rel": "captions"},
		{"source": "a.json", "rel": "captions"},
		{"source": "a.html"}
	]`)
	got := s.resolve().Catalog.Shows[0].Episodes[0].Transcripts
	want := []content.Transcript{
		{Asset: "episode/s/a/transcript/de.srt", Language: "de", Format: "srt", Rel: "captions"},
		{Asset: "episode/s/a/transcript/en-GB.vtt", Language: "en-GB", Format: "vtt", Rel: "captions"},
		{Asset: "episode/s/a/transcript/de.json", Language: "de", Format: "json", Rel: "captions"},
		{Asset: "episode/s/a/transcript/de.html", Language: "de", Format: "html"},
	}
	if !slices.Equal(got, want) {
		t.Errorf("transcripts = %+v, want %+v", got, want)
	}

	for name, tc := range map[string]struct{ transcript, message string }{
		"other relation": {`{"source": "a.srt", "rel": "private-value"}`, `only "captions" is supported`},
		"letter case":    {`{"source": "a.srt", "rel": "Captions"}`, `only "captions" is supported`},
		"untimed":        {`{"source": "a.html", "rel": "captions"}`, `needs a timed format`},
		"stated untimed": {`{"source": "a.srt", "format": "HTML", "rel": "captions"}`, `needs a timed format`},
	} {
		t.Run(name, func(t *testing.T) {
			s := one(t, "", `"transcripts": [`+tc.transcript+`]`)
			s.fails("en/s/episodes/a.md", "podcast.transcripts[0].rel", tc.message)
			if _, err := content.Resolve(&s.Source, false); strings.Contains(err.Error(), "private-value") {
				t.Errorf("the value is repeated: %v", err)
			}
		})
	}
}

func TestTranscriptPairIgnoresLetterCase(t *testing.T) {
	one(t, "", `"transcripts": [{"source": "a.srt", "language": "en-GB"}, {"source": "b.srt", "language": "en-gb"}]`).
		fails("en/s/episodes/a.md", "podcast.transcripts[1]", `"en-gb"`, `"srt"`)
	// Another format is another pair.
	one(t, "", `"transcripts": [{"source": "a.srt", "language": "en-GB"}, {"source": "b.vtt", "language": "en-gb"}]`).resolve()
}

func TestFeedPath(t *testing.T) {
	for _, tc := range []struct{ feedPath, want string }{
		{"", "@s/feed.xml"},
		{"rss/all.xml", "@s/rss/all.xml"},
		{"/feeds/s.xml", "feeds/s.xml"},
	} {
		s := newSite(t)
		s.show("/@s", "en", `{"id": "s", "feedPath": "`+tc.feedPath+`"}`)
		feed := s.resolve().Catalog.Shows[0].Feed
		if feed.Path != tc.want || feed.URL != base+tc.want {
			t.Errorf("feedPath %q: %+v, want path %q", tc.feedPath, feed, tc.want)
		}
	}
	for _, unsafe := range []string{"../feed.xml", "a/../feed.xml", "//feed.xml", "feeds/", "/", `a\\feed.xml`} {
		s := newSite(t)
		s.show("/s", "en", `{"id": "s", "feedPath": "`+unsafe+`"}`)
		s.fails("en/s.md", "podcast.feedPath")
	}
}

func TestBundledAudio(t *testing.T) {
	for _, kind := range []string{"audio", "video"} {
		s := one(t, "", "")
		if err := json.Unmarshal([]byte(`{"resources": [{"name": "clip.bin", "type": "`+kind+`"}]}`), &s.Pages[1]); err != nil {
			t.Fatal(err)
		}
		s.fails("en/s/episodes/a.md", `"clip.bin"`, "media root")
	}
}

func TestClaims(t *testing.T) {
	s := one(t, "", "")
	p := &s.Pages[1]
	// Hugo includes the base path in aliases.
	p.Aliases = []string{"/radio/old/a/", "/radio/old.html", "/radio/bare"}
	s.add("/about", "en", "page", "page", "")
	got := map[string]bool{}
	for _, c := range s.resolve().Claims {
		if _, ok := got[c.Path]; ok {
			t.Errorf("path %q claimed twice", c.Path)
		}
		got[c.Path] = c.Podcast
	}
	want := map[string]bool{
		"s/index.html":            true,
		"s/feed.xml":              true,
		"s/episodes/a/index.html": true,
		"old/a/index.html":        true,
		"old.html":                true,
		"bare/index.html":         true,
		"about/index.html":        false,
	}
	if !maps.Equal(got, want) {
		t.Errorf("claims = %v, want %v", got, want)
	}
}

func TestShowWithOnlyAnID(t *testing.T) {
	s := newSite(t)
	s.show("/s", "ru", `{"id": "s"}`)
	s.show("/s", "en", `{"id": "s"}`)
	if show := s.resolve().Catalog.Shows[0]; show.PrimaryLanguage != "en" || len(show.Pages) != 2 {
		t.Errorf("primary language = %q with %d pages, want en with 2", show.PrimaryLanguage, len(show.Pages))
	}
}

func TestArtworkInheritance(t *testing.T) {
	s := one(t, `"artwork": "show.png"`, "")
	s.episode("/s/episodes/b", "en", ep("b", `"artwork": "own.png"`))
	episodes := s.resolve().Catalog.Shows[0].Episodes
	if a, b := episodes[0].Artwork, episodes[1].Artwork; a != "show/s/artwork" || b != "episode/s/b/artwork" {
		t.Errorf("artwork = %q and %q", a, b)
	}
}

func TestInvalidIDs(t *testing.T) {
	for _, id := range []string{"Pilot", "a b", "a/b", "-a", "a..b", "\u00e9"} {
		s := newSite(t)
		s.show("/s", "en", `{"id": "`+id+`"}`)
		s.fails("en/s.md", "podcast.id", "lower-case")
	}
}

func TestDiscussion(t *testing.T) {
	one(t, "", `"discussion": {"rootURI": "at://did:plc:abc/post/3k", "url": "https://social.example.net/1"}`).resolve()
	one(t, "", `"discussion": {"rootURI": "no-scheme"}`).fails("podcast.discussion.rootURI", "scheme")
	one(t, "", `"discussion": {"url": "at://did:plc:abc/post/3k"}`).fails("podcast.discussion.url")
}

func TestTranslatedNameUsesHugoLanguageKey(t *testing.T) {
	s := one(t, "", `"credits": [{"person": "ada", "roles": ["host"]}]`)
	s.Data.People["ada"] = json.RawMessage(`{"name": "Ada", "names": {"pt-BR": "Ada BR"}}`)
	// Hugo lower-cases the language keys of the configuration.
	if got := s.resolve().Catalog.People["ada"].Names["pt-br"]; got != "Ada BR" {
		t.Errorf("name = %q, want the translated one", got)
	}
}

// TestOwnershipBetweenLanguages nests shows so that an untranslated show section
// is nearer to an episode than the show section of its own language.
func TestOwnershipBetweenLanguages(t *testing.T) {
	for _, ids := range [][2]string{{"alpha", "zulu"}, {"zulu", "alpha"}} {
		outer, inner := ids[0], ids[1]
		nested := func() *site {
			s := newSite(t)
			s.show("/a", "en", `{"id": "`+outer+`", "author": "x"}`)
			s.show("/a", "ru", `{"id": "`+outer+`"}`)
			s.show("/a/b", "en", `{"id": "`+inner+`", "author": "x"}`)
			return s
		}

		s := nested()
		s.episode("/a/b/one", "ru", ep("one", ""))
		s.fails("ru/a/b/one.md", "not clear which show", `"alpha"`, `"zulu"`)

		// The translation says which show it is.
		s = nested()
		s.episode("/a/b/one", "ru", `{"id": "one"}`)
		s.episode("/a/b/one", "en", ep("one", ""))
		if got := s.resolve().Catalog.Pages["ru:/a/b/one"].Show; got != inner {
			t.Errorf("the translated episode belongs to %q, want %q", got, inner)
		}

		// So does a translation of the show.
		s = nested()
		s.show("/a/b", "ru", `{"id": "`+inner+`"}`)
		s.episode("/a/b/one", "ru", ep("one", ""))
		if got := s.resolve().Catalog.Pages["ru:/a/b/one"].Show; got != inner {
			t.Errorf("the episode belongs to %q, want %q", got, inner)
		}
	}
}

// TestOwnershipWithoutOwnShow has no show section in the language of the episode.
func TestOwnershipWithoutOwnShow(t *testing.T) {
	two := func() *site {
		s := newSite(t)
		s.Languages = append(s.Languages, content.Language{Key: "de", Locale: "de-DE", BaseURL: base})
		s.show("/radio", "en", `{"id": "one", "author": "x"}`).TranslationKey = "show-en"
		s.show("/radio", "ru", `{"id": "two", "author": "x"}`).TranslationKey = "show-ru"
		return s
	}
	s := two()
	s.episode("/radio/a", "de", ep("a", ""))
	s.fails("de/radio/a.md", "not clear which show", `"one"`, `"two"`, `"de"`)

	s = two()
	s.episode("/radio/a", "de", `{"id": "a"}`)
	s.episode("/radio/a", "ru", ep("a", ""))
	if got := s.resolve().Catalog.Pages["de:/radio/a"].Show; got != "two" {
		t.Errorf("the translated episode belongs to %q, want two", got)
	}
}

func TestHubs(t *testing.T) {
	r := one(t, `"hubs": [
		"https://hub.example.org/",
		"https://other.example.net/sub",
		"https://HUB.example.org/",
		"https://hub.example.org:443/",
		"https://hub.example.org/",
		"https://third.example.com/"
	]`, "").resolve()
	// The first spelling stays, at its place.
	want := []string{"https://hub.example.org/", "https://other.example.net/sub", "https://third.example.com/"}
	if got := r.Catalog.Shows[0].Feed.Hubs; !slices.Equal(got, want) {
		t.Errorf("hubs = %q, want %q", got, want)
	}

	for _, invalid := range []string{"", "hub.example.org", "/hub", "ftp://hub.example.org/"} {
		one(t, `"hubs": ["https://hub.example.org/", "`+invalid+`"]`, "").fails("en/s.md", "podcast.hubs[1]")
	}

	const secret = "0123456789abcdef"
	s := one(t, `"hubs": ["https://hub.example.org/?X-Amz-Signature=`+secret+`"]`, "")
	s.fails("en/s.md", "podcast.hubs[0]", "signed")
	if _, err := content.Resolve(&s.Source, false); err == nil || strings.Contains(err.Error(), secret) {
		t.Errorf("the diagnostic must not repeat the address: %v", err)
	}
}

func TestPermaLink(t *testing.T) {
	for _, tc := range []struct {
		value, flag string
		ok          bool
	}{
		{"urn:example:x", "true", false},
		{"episode 1", "true", false},
		{"http://old.example.net/?p=1", "true", true},
		{"HTTPS://old.example.net/100%", "true", true}, // not valid, but known like this
		{"https://old.example.net/?p=1", "false", true},
	} {
		s := newSite(t)
		s.show("/s", "en", `{"id": "s", "author": "Example"}`)
		s.episode("/s/a", "en", `{"id": "a", "audio": "a.mp3", "guid": {"value": "`+tc.value+`", "isPermaLink": `+tc.flag+`}}`)
		if tc.ok {
			s.resolve()
		} else {
			s.fails("en/s/a.md", "podcast.guid", "isPermaLink")
		}
	}
}

// TestTextCharacters rejects what XML cannot carry into a feed.
func TestTextCharacters(t *testing.T) {
	const bad = `a\u000bb` // as written in JSON
	show := func(extra string) func(*testing.T) *site {
		return func(t *testing.T) *site {
			s := newSite(t)
			s.show("/s", "en", `{"id": "s", `+extra+`}`)
			return s
		}
	}
	for _, tc := range []struct {
		name, file, field string
		site              func(*testing.T) *site
	}{
		{"title", "en/s/episodes/a.md", "title", func(t *testing.T) *site {
			s := one(t, "", "")
			s.Pages[1].Title = "a\vb"
			return s
		}},
		{"author", "en/s.md", "podcast.author", show(`"author": "` + bad + `"`)},
		{"copyright", "en/s.md", "podcast.copyright", show(`"copyright": "` + bad + `"`)},
		{"owner name", "en/s.md", "podcast.owner.name", show(`"owner": {"name": "` + bad + `"}`)},
		{"category", "en/s.md", "podcast.categories", show(`"categories": [{"name": "` + bad + `"}]`)},
		{"subcategory", "en/s.md", "podcast.categories", show(`"categories": [{"name": "Arts", "subcategories": ["` + bad + `"]}]`)},
		{"guid", "en/s/a.md", "podcast.guid", func(t *testing.T) *site {
			s := newSite(t)
			s.show("/s", "en", `{"id": "s"}`)
			s.episode("/s/a", "en", `{"id": "a", "audio": "a.mp3", "guid": "`+bad+`"}`)
			return s
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.site(t).fails(tc.file, ": "+tc.field+": ", "U+000B")
		})
	}
}

// TestTextDigest is what a later run compares to find stale feeds.
func TestTextDigest(t *testing.T) {
	s := one(t, "", "")
	s.Pages[0].TextDigest = "text of the show"
	s.Pages[1].TextDigest = "text of the episode"
	pages := s.resolve().Catalog.Pages
	if got := pages["en:/s"].TextDigest; got != "text of the show" {
		t.Errorf("show text digest = %q", got)
	}
	if got := pages["en:/s/episodes/a"].TextDigest; got != "text of the episode" {
		t.Errorf("episode text digest = %q", got)
	}
}
