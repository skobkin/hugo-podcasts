package content_test

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
)

// TestContributors has one person with credits for a show, one of its episodes
// and an episode of another show.
func TestContributors(t *testing.T) {
	s := newSite(t)
	s.Data.People["unused"] = json.RawMessage(`{"name": "Unused"}`)
	s.show("/a", "en", `{"id": "a", "credits": [{"person": "ada", "roles": ["host"]}]}`)
	s.show("/a", "ru", `{"id": "a"}`)
	s.episode("/a/1", "en", ep("a1", `"credits": [
		{"person": "ada", "group": "crew", "roles": ["editor"]},
		{"person": "brook", "roles": ["producer"]},
		{"person": "ada", "group": "cast", "roles": ["guest", "editor", "guest"]}]`))
	s.episode("/a/1", "ru", `{"id": "a1"}`)
	s.episode("/a/2", "en", ep("a2", ""))
	s.show("/b", "en", `{"id": "b"}`)
	s.episode("/b/1", "en", ep("b1", `"credits": [{"person": "ada", "roles": ["guest"]}]`))

	want := []content.Contributor{
		{Person: "ada", Shows: []content.Appearances{
			{Show: "a", Credits: []content.Credit{{Person: "ada", Role: "host"}}, Episodes: []content.EpisodeAppearance{
				{Episode: "a1", Credits: []content.Credit{
					{Person: "ada", Group: "crew", Role: "editor"}, {Person: "ada", Group: "cast", Role: "guest"}, {Person: "ada", Group: "cast", Role: "editor"},
				}},
			}},
			{Show: "b", Episodes: []content.EpisodeAppearance{{Episode: "b1", Credits: []content.Credit{{Person: "ada", Role: "guest"}}}}},
		}},
		{Person: "brook", Shows: []content.Appearances{
			{Show: "a", Episodes: []content.EpisodeAppearance{{Episode: "a1", Credits: []content.Credit{{Person: "brook", Role: "producer"}}}}},
		}},
	}
	if got := s.resolve().Catalog.Contributors; !reflect.DeepEqual(got, want) {
		t.Errorf("contributors = %+v, want %+v", got, want)
	}
}

func TestCreditsIndex(t *testing.T) {
	credits := func(s *site, pagePath, language, kind string) *content.SourcePage {
		return s.add(pagePath, language, kind, content.CreditsPageType, "")
	}
	t.Run("absent", func(t *testing.T) {
		s := one(t, "", "")
		s.add("/credits", "en", "page", "page", "")
		if index := s.resolve().Catalog.CreditsIndex; index != nil {
			t.Errorf("an unrelated page is the credits index: %+v", index)
		}
	})
	t.Run("different paths", func(t *testing.T) {
		s := one(t, "", "")
		credits(s, "/people", "ru", "section")
		credits(s, "/credits", "en", "page")
		c := s.resolve().Catalog
		if c.CreditsIndex == nil || c.CreditsIndex.PrimaryLanguage != "en" ||
			c.CreditsIndex.Pages["en"].URL != base+"credits/" || c.CreditsIndex.Pages["ru"].URL != base+"ru/people/" {
			t.Errorf("index = %+v", c.CreditsIndex)
		}
		if ref, ok := c.Pages["ru:/people"]; !ok || ref.Digest == "" || ref.Show != "" {
			t.Errorf("page reference = %+v", ref)
		}
	})
	t.Run("not in the default language", func(t *testing.T) {
		s := one(t, "", "")
		credits(s, "/credits", "ru", "page")
		if index := s.resolve().Catalog.CreditsIndex; index == nil || index.PrimaryLanguage != "ru" {
			t.Errorf("index = %+v", index)
		}
	})
	t.Run("two in one language", func(t *testing.T) {
		s := one(t, "", "")
		credits(s, "/credits", "en", "page")
		credits(s, "/people", "en", "page")
		s.fails("en/people.md", "only one credits index", "en/credits.md")
	})
	t.Run("home page", func(t *testing.T) {
		s := one(t, "", "")
		credits(s, "/", "en", "home")
		s.fails("type", "credits index", "regular page or a section")
	})
	t.Run("without a title", func(t *testing.T) {
		s := one(t, "", "")
		credits(s, "/credits", "en", "page").Title = " "
		s.fails("en/credits.md", "title", "is required")
	})
	t.Run("without HTML", func(t *testing.T) {
		s := one(t, "", "")
		credits(s, "/credits", "en", "page").Outputs = nil
		s.fails("en/credits.md", "needs an HTML output")
	})
	t.Run("with metadata", func(t *testing.T) {
		s := one(t, "", "")
		s.add("/credits", "en", "page", content.CreditsPageType, `{"id": "x"}`)
		s.fails("en/credits.md", "podcast metadata needs type")
	})
}

// TestLicenseLanguage: the language of the texts is that of the page which
// states them, not that of the page which inherits them.
func TestLicenseLanguage(t *testing.T) {
	s := newSite(t)
	s.Settings = json.RawMessage(`{"license": {"id": "cc-by", "attribution": "Site"}}`)
	s.show("/a", "ru", `{"id": "a", "feedLanguage": "ru", "license": {"id": "cc-by", "attribution": "Подкаст"}}`)
	s.show("/a", "en", `{"id": "a"}`)
	s.episode("/a/1", "en", ep("inherits", ""))
	s.episode("/a/2", "en", ep("states", `"license": {"id": "cc-by", "attribution": "Episode"}`))
	s.show("/b", "ru", `{"id": "b", "feedLanguage": "ru"}`)
	shows := s.resolve().Catalog.Shows
	for name, tc := range map[string]struct {
		license *content.License
		want    string
	}{
		"show":               {shows[0].License, "ru"},
		"inheriting episode": {shows[0].Episodes[0].License, "ru"},
		"stating episode":    {shows[0].Episodes[1].License, "en"},
		"site":               {shows[1].License, "en"},
	} {
		if tc.license == nil || tc.license.Language != tc.want {
			t.Errorf("%s: license = %+v, want the language %s", name, tc.license, tc.want)
		}
	}
}

// TestBlankNames: a text without a visible character would leave an empty
// heading, link or label in the HTML.
func TestBlankNames(t *testing.T) {
	// As written in JSON: no text, whitespace, a no-break and a zero-width space.
	for _, blank := range []string{``, ` `, `\t\n `, `\u00a0`, `\u200b`} {
		person := func(value string) *site {
			s := one(t, "", "")
			s.Data.People["ada"] = json.RawMessage(value)
			return s
		}
		person(`{"name": "`+blank+`"}`).fails("data/podcasts/people", "ada", ": name: ", "is required")
		person(`{"name": "Ada", "social": [{"name": "`+blank+`", "url": "https://social.example.net/"}]}`).
			fails("data/podcasts/people", "ada", ": social[0].name: ", "is required")

		s := one(t, "", "")
		s.Data.Licenses["cc-by"] = json.RawMessage(`{"name": "` + blank + `"}`)
		s.fails("data/podcasts/licenses", "cc-by", ": name: ", "is required")

		one(t, `"platforms": [{"name": "`+blank+`", "url": "https://listen.example.net/"}]`, "").
			fails("en/s.md", ": podcast.platforms[0].name: ", "is required")
		one(t, "", `"credits": [{"person": "ada", "roles": ["host", "`+blank+`"]}]`).
			fails("en/s/episodes/a.md", ": podcast.credits[0].roles: ", "no empty ones")

		group := one(t, "", `"credits": [{"person": "ada", "group": "`+blank+`", "roles": ["host"]}]`)
		if blank == "" {
			group.resolve() // the same as no group
		} else {
			group.fails("en/s/episodes/a.md", ": podcast.credits[0].group: ", "omit")
		}

		// A blank translation is none, so the default name is shown.
		s = one(t, "", `"credits": [{"person": "ada", "roles": ["host"]}]`)
		s.Data.People["ada"] = json.RawMessage(`{"name": "Ada", "names": {"ru": "` + blank + `", "pt-BR": "Ada BR"}}`)
		if got, want := s.resolve().Catalog.People["ada"].Names, map[string]string{"pt-br": "Ada BR"}; !reflect.DeepEqual(got, want) {
			t.Errorf("names with a blank %q = %q, want %q", blank, got, want)
		}
	}
}

// TestConflictingNameLanguages: Hugo has one language for all spellings of a key.
func TestConflictingNameLanguages(t *testing.T) {
	for _, names := range []string{
		`{"pt-BR": "One", "pt-br": "Two"}`,
		`{"pt-br": "Two", "pt-BR": "One"}`,
		`{"pt-BR": "Same", "pt-br": "Same"}`,
		`{"pt-BR": "One", "pt-br": " "}`,
	} {
		// The person is not credited, like others with invalid data.
		s := one(t, "", "")
		s.Data.People["ada"] = json.RawMessage(`{"name": "Ada", "names": ` + names + `}`)
		s.fails("data/podcasts/people", "ada", ": names: ", `"pt-BR" and "pt-br"`)
	}

	s := one(t, "", "")
	s.Data.People["ada"] = json.RawMessage(`{"name": "Ada", "names": {"pt-br": "1", "PT-BR": "2", "pt-BR": "3", "RU": "4", "ru": "5", "pt": "6"}}`)
	var first string
	for range 20 {
		_, err := content.Resolve(&s.Source, false)
		if err == nil {
			t.Fatal("Resolve succeeded with conflicting languages")
		}
		if first == "" {
			first = err.Error()
			if n := strings.Count(first, "\n") + 1; n != 3 {
				t.Errorf("%d diagnostics, want 3:\n%s", n, first)
			}
		} else if err.Error() != first {
			t.Fatalf("diagnostics differ between runs:\n%s\n%s", first, err)
		}
	}
}
