package content_test

import (
	"encoding/json"
	"maps"
	"slices"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/routes"
)

const fediverse = `"fediverse": {"handle": "@example_show@social.example.net", "profile": "https://www.example.net/@example_show"}`

func (s *site) companion(pagePath, language, pageType string) *content.SourcePage {
	s.t.Helper()
	kind := "page"
	if pageType == content.ArchivePageType {
		kind = "section"
	}
	return s.add(pagePath, language, kind, pageType, "")
}

// paths lists the pages of a set as "language path", with the primary language
// first.
func paths(set *content.PageSet) []string {
	if set == nil {
		return nil
	}
	out := []string{set.PrimaryLanguage}
	for _, language := range slices.Sorted(maps.Keys(set.Pages)) {
		out = append(out, language+" "+set.Pages[language].Path)
	}
	return out
}

func checkPaths(t *testing.T, name string, set *content.PageSet, want ...string) {
	t.Helper()
	if got := paths(set); !slices.Equal(got, want) {
		t.Errorf("%s = %q, want %q", name, got, want)
	}
}

func TestCompanionPages(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.show("/a", "en", `{"id": "a", `+fediverse+`}`)
	// The archive section is above the episodes and does not own them.
	s.companion("/a/episodes", "en", content.ArchivePageType)
	s.companion("/a/episodes", "ru", content.ArchivePageType) // the show is not translated
	s.companion("/a/links", "en", content.LinksPageType)
	s.companion("/a/follow", "ru", content.FollowPageType)
	s.episode("/a/episodes/tie-b", "en", ep("tie-b", ""))
	s.episode("/a/episodes/tie-a", "en", ep("tie-a", ""))
	s.show("/a/nested", "en", `{"id": "nested", `+fediverse+`}`)
	s.companion("/a/nested/about/follow", "en", content.FollowPageType)
	s.show("/b", "en", `{"id": "b"}`)
	s.show("/b", "ru", `{"id": "b"}`)
	s.companion("/b/all", "ru", content.ArchivePageType)
	s.companion("/b/all", "en", content.ArchivePageType)

	for _, preview := range []bool{false, true} {
		r, err := content.Resolve(&s.Source, preview)
		if err != nil {
			t.Fatalf("Resolve: %v", err)
		}
		c := r.Catalog
		a, b, nested := c.Shows[0], c.Shows[1], c.Shows[2]
		checkPaths(t, "archive of a", a.Archive, "en", "en /a/episodes", "ru /a/episodes")
		checkPaths(t, "links of a", a.Links, "en", "en /a/links")
		checkPaths(t, "follow of a", a.Follow, "ru", "ru /a/follow")
		checkPaths(t, "archive of b", b.Archive, "en", "en /b/all", "ru /b/all")
		checkPaths(t, "links of b", b.Links)
		checkPaths(t, "follow of nested", nested.Follow, "en", "en /a/nested/about/follow")
		var episodes []string
		for _, e := range a.Episodes {
			episodes = append(episodes, e.ID)
		}
		if want := []string{"tie-a", "tie-b"}; !slices.Equal(episodes, want) || len(b.Episodes)+len(nested.Episodes) != 0 {
			t.Errorf("episodes = %q", episodes)
		}
		want := content.PageRef{Show: "a", Digest: "digest of ru/a/follow.md"}
		if got := c.Pages["ru:/a/follow"]; got != want {
			t.Errorf("page reference = %+v, want %+v", got, want)
		}
		if got := a.Archive.Pages["ru"]; got.URL != base+"ru/a/episodes/" || got.Title != "Title of ru/a/episodes.md" {
			t.Errorf("archive page = %+v", got)
		}
	}
}

// TestBundledAudioOfCompanions: a section for the archive takes over the files
// beside the episodes, and Hugo would publish them.
func TestBundledAudioOfCompanions(t *testing.T) {
	t.Parallel()
	for _, pageType := range []string{content.ArchivePageType, content.LinksPageType, content.FollowPageType} {
		s := one(t, fediverse, "")
		p := s.companion("/s/more", "en", pageType)
		if err := json.Unmarshal([]byte(`{"resources": [{"name": "raw.mp3", "type": "audio"}]}`), p); err != nil {
			t.Fatal(err)
		}
		s.fails("en/s/more.md", `"raw.mp3"`, "media root")
	}
}

func TestCompanionOwnerIsNotTakenFromURL(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.show("/a", "en", `{"id": "a"}`)
	s.show("/b", "en", `{"id": "b"}`)
	s.companion("/a/links", "en", content.LinksPageType).Outputs[0].URL = base + "b/links/"
	shows := s.resolve().Catalog.Shows
	checkPaths(t, "links of a", shows[0].Links, "en", "en /a/links")
	checkPaths(t, "links of b", shows[1].Links)
}

func TestCompanionPageNames(t *testing.T) {
	t.Parallel()
	s := one(t, fediverse, "")
	s.companion("/s/episodes", "en", content.ArchivePageType)
	s.companion("/s/links", "en", content.LinksPageType)
	s.companion("/s/follow", "en", content.FollowPageType)
	data, err := json.Marshal(s.resolve().Catalog.Shows[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{
		`"fediverse":{"handle":"@example_show@social.example.net","profile":"https://www.example.net/@example_show"}`,
		`"archive":{"primaryLanguage":"en","pages":`, `"links":{"primaryLanguage":`, `"follow":{"primaryLanguage":`,
	} {
		if !strings.Contains(string(data), part) {
			t.Errorf("no %s in %s", part, data)
		}
	}
	data, err = json.Marshal(one(t, "", "").resolve().Catalog.Shows[0])
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"fediverse", "archive", "links", "follow"} {
		if strings.Contains(string(data), `"`+name+`":`) {
			t.Errorf("%s is not omitted: %s", name, data)
		}
	}
}

func TestCompanionPageErrors(t *testing.T) {
	t.Parallel()
	for _, pageType := range []string{content.ArchivePageType, content.LinksPageType, content.FollowPageType} {
		site := func() *site { return one(t, fediverse, "") }
		t.Run(pageType, func(t *testing.T) {
			s := site()
			s.add("/x", "en", "page", pageType, "")
			s.fails("en/x.md", pageType, "below a section", content.ShowPageType)

			s = site()
			s.add("/s/x", "en", "page", pageType, "")
			s.add("/s/y", "en", "section", pageType, "")
			s.fails("en/s/y.md", "type", "only one page", pageType, "en/s/x.md")

			s = site()
			s.add("/s/x", "en", "page", pageType, `{"id": "x"}`)
			s.fails("en/s/x.md", "podcast metadata needs type")

			s = site()
			s.add("/s/x", "en", "page", pageType, "").Title = " "
			s.fails("en/s/x.md", "title", "is required")

			s = site()
			s.add("/s/x", "en", "page", pageType, "").Outputs = nil
			s.fails("en/s/x.md", "needs an HTML output")

			s = site()
			s.add("/s/x", "en", "home", pageType, "")
			s.fails("en/s/x.md", "type", "regular page or a section")
		})
	}
	t.Run("ambiguous owner", func(t *testing.T) {
		s := newSite(t)
		s.Languages = append(s.Languages, content.Language{Key: "de", Locale: "de", BaseURL: base})
		s.show("/s", "en", `{"id": "a"}`)
		s.show("/s", "ru", `{"id": "b", "feedPath": "/b.xml"}`).TranslationKey = "other"
		s.companion("/s/x", "de", content.LinksPageType)
		s.fails("de/s/x.md", "which show this page belongs to", `translate the _index.md of its show into the language "de"`)
	})
	t.Run("translations in different shows", func(t *testing.T) {
		s := newSite(t)
		s.show("/a", "en", `{"id": "a"}`)
		s.show("/b", "ru", `{"id": "b", "feedLanguage": "ru"}`)
		s.companion("/a/links", "en", content.LinksPageType).TranslationKey = "links"
		s.companion("/b/links", "ru", content.LinksPageType).TranslationKey = "links"
		s.fails("ru/b/links.md", "en/a/links.md", `"a"`, `"b"`, "different translationKey")
	})
	t.Run("follow without fediverse", func(t *testing.T) {
		s := one(t, "", "")
		s.companion("/s/follow", "en", content.FollowPageType)
		s.fails("en/s/follow.md", "podcast.fediverse", "add it")
	})
	t.Run("follow of an unreadable show", func(t *testing.T) {
		s := one(t, `"fediverse": "@a@example.net"`, "")
		s.companion("/s/follow", "en", content.FollowPageType)
		_, err := content.Resolve(&s.Source, false)
		if err == nil || strings.Contains(err.Error(), "\n") {
			t.Errorf("want one diagnostic, got:\n%v", err)
		}
	})
}

// The claims of companion pages are those of podcast pages, so the usual check
// finds what is in their way.
func TestCompanionPageClaims(t *testing.T) {
	t.Parallel()
	s := one(t, "", "")
	s.companion("/s/links", "en", content.LinksPageType)
	// Only for a podcast page does a difference in letter case matter.
	s.add("/s/Links", "en", "page", "page", "")
	err := routes.Conflicts(s.resolve().Claims)
	if len(err) != 1 || !strings.Contains(err[0], "en/s/links.md") || !strings.Contains(err[0], "en/s/Links.md") {
		t.Errorf("conflicts = %q", err)
	}
}

func TestFediverse(t *testing.T) {
	t.Parallel()
	meta := func(handle, profile string) string {
		return `"fediverse": {"handle": "` + handle + `", "profile": "` + profile + `"}`
	}
	const profile = "https://www.example.org/@show"
	for _, handle := range []string{
		"@show@social.example.net", "@a@example.org", "@_Show.2-b_@example.org:8443",
		"@show@пример.example", "@show@xn--e1afmkfd.example",
	} {
		got := firstShow(one(t, meta(handle, profile), "")).Fediverse
		if got == nil || got.Handle != handle || got.Profile != profile {
			t.Errorf("fediverse of %q = %+v", handle, got)
		}
	}
	for _, handle := range []string{
		"show@example.org", "@show", "@@example.org", "@show@", "@show@localhost", "@show@example.org.",
		"@show@.example.org", "@show@example..org", "@show@example.org:", "@show@example.org:65536",
		"@show@example.org:x", "@show@example.org/path", "@show@user@example.org", " @show@example.org",
		"https://example.org/@show", "@show@exam\u200cple.org", "@show@exam\u200dple.org",
	} {
		one(t, meta(handle, profile), "").fails("en/s.md", "podcast.fediverse.handle", "complete handle")
	}
	for _, handle := range []string{
		"@.show@example.org", "@show-@example.org", "@sh ow@example.org", "@шоу@example.org",
	} {
		one(t, meta(handle, profile), "").failsWithout(handle, "en/s.md", "podcast.fediverse.handle", "user name", "ASCII letters")
	}
	one(t, meta("@show@localhost-only", profile), "").failsWithout("localhost-only", "en/s.md", "podcast.fediverse.handle")
	one(t, `"fediverse": {}`, "").fails("en/s.md", "podcast.fediverse.handle", "is required")
	one(t, `"fediverse": {}`, "").fails("en/s.md", "podcast.fediverse.profile", "is required")
	one(t, meta("@show@example.org", ""), "").fails("en/s.md", "podcast.fediverse.profile", "is required")
	one(t, meta("@show@example.org", "ftp://example.org/x"), "").failsWithout("ftp://", "en/s.md", "podcast.fediverse.profile")
	one(t, `"fediverse": {"url": "x"}`, "").fails("en/s.md", "podcast", "url")
}

func TestZeroNumbers(t *testing.T) {
	t.Parallel()
	s := one(t, `"seasons": [{"number": 0, "name": "Specials"}], "trailers": [{"episode": "a"},
		{"id": "x", "title": "T", "audio": "t.mp3", "date": "`+trailerDate+`", "season": 0}]`,
		`"season": 0, "episode": 0, "episodeDisplay": "Prologue"`)
	show := firstShow(s)
	e := show.Episodes[0]
	if e.Season == nil || *e.Season != 0 || e.Episode == nil || *e.Episode != 0 || e.SeasonName != "Specials" {
		t.Errorf("episode = %+v", e)
	}
	for _, trailer := range show.Trailers {
		if trailer.Season == nil || *trailer.Season != 0 {
			t.Errorf("trailer = %+v", trailer)
		}
	}
	for _, field := range []string{"season", "episode"} {
		one(t, "", `"`+field+`": -1`).fails("en/s/episodes/a.md", "podcast."+field, "negative")
	}
	one(t, "", `"duration": 0`).fails("en/s/episodes/a.md", "podcast.duration", "greater than zero")
}
