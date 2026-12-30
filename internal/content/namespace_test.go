package content_test

import (
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

const showGUID = "0123ABcd-89ab-5cde-9F01-23456789abCD"

func firstShow(s *site) content.Show {
	s.t.Helper()
	return s.resolve().Catalog.Shows[0]
}

func firstEpisode(s *site) content.Episode {
	s.t.Helper()
	return firstShow(s).Episodes[0]
}

// failsWithout is fails, and also expects that no diagnostic repeats the secret.
func (s *site) failsWithout(secret string, parts ...string) {
	s.t.Helper()
	s.fails(parts...)
	if _, err := content.Resolve(&s.Source, false); err != nil && strings.Contains(err.Error(), secret) {
		s.t.Errorf("a diagnostic repeats %q:\n%v", secret, err)
	}
}

func quote(v any) string {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return string(b)
}

func TestShowGUID(t *testing.T) {
	t.Parallel()
	if got := firstShow(one(t, `"guid": "`+showGUID+`"`, "")).GUID; got != showGUID {
		t.Errorf("GUID = %q, want %q", got, showGUID)
	}
	if got := firstShow(one(t, "", "")).GUID; got != "" {
		t.Errorf("GUID = %q, want none", got)
	}
	for name, value := range map[string]string{
		"version 4":     "01234567-89ab-4cde-8f01-23456789abcd",
		"wrong variant": "01234567-89ab-5cde-cf01-23456789abcd",
		"braces":        "{01234567-89ab-5cde-8f01-23456789abcd}",
		"URL":           "https://example.org/feed.xml",
		"URN":           "urn:uuid:01234567-89ab-5cde-8f01-23456789abcd",
		"spaces":        " 01234567-89ab-5cde-8f01-23456789abcd ",
	} {
		t.Run(name, func(t *testing.T) {
			one(t, `"guid": `+quote(value), "").failsWithout(value, "en/s.md", "podcast.guid", "version 5")
		})
	}
	t.Run("letter case only", func(t *testing.T) {
		s := newSite(t)
		s.show("/one", "en", `{"id": "one", "guid": "`+showGUID+`"}`)
		s.show("/two", "en", `{"id": "two", "guid": "`+strings.ToLower(showGUID)+`"}`)
		s.fails("en/two.md", "podcast.guid", `show "one"`)
	})
}

func TestMedium(t *testing.T) {
	t.Parallel()
	if got := firstShow(one(t, "", "")).Medium; got != "" {
		t.Errorf("medium = %q, want none", got)
	}
	for _, medium := range []string{"podcast", "music", "audiobook", "newsletter", "blog", "course"} {
		if got := firstShow(one(t, `"medium": "`+medium+`"`, "")).Medium; got != medium {
			t.Errorf("medium = %q, want %q", got, medium)
		}
	}
	for _, medium := range []string{"Podcast", "podcastL", "video", "publisher", "unknown"} {
		one(t, `"medium": "`+medium+`"`, "").fails("en/s.md", "podcast.medium")
	}
}

func TestLocked(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		extra string
		want  *content.Locked
	}{
		"absent":         {"", nil},
		"absent, owner":  {`"owner": {"name": "Ada", "email": "ada@example.org"}`, nil},
		"yes":            {`"locked": "yes"`, &content.Locked{Value: "yes"}},
		"no":             {`"locked": "no"`, &content.Locked{Value: "no"}},
		"true":           {`"locked": true`, &content.Locked{Value: "yes"}},
		"false":          {`"locked": false`, &content.Locked{Value: "no"}},
		"map":            {`"locked": {"value": "yes", "owner": "feeds@example.org"}`, &content.Locked{Value: "yes", Owner: "feeds@example.org"}},
		"owner for no":   {`"locked": {"value": false, "owner": "feeds@example.org"}`, &content.Locked{Value: "no", Owner: "feeds@example.org"}},
		"no owner taken": {`"owner": {"name": "Ada", "email": "ada@example.org"}, "locked": "yes"`, &content.Locked{Value: "yes"}},
	} {
		t.Run(name, func(t *testing.T) {
			got := firstShow(one(t, tc.extra, "")).Locked
			if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
				t.Errorf("locked = %+v, want %+v", got, tc.want)
			}
		})
	}
	// secret is the rejected value, which may be a misplaced address.
	for name, tc := range map[string]struct{ locked, secret, field string }{
		"empty":            {`""`, "", "podcast.locked"},
		"no value":         {`{"owner": "feeds@example.org"}`, "feeds@example.org", "podcast.locked"},
		"other word":       {`"maybe-so"`, "maybe-so", "locked"},
		"capitals":         {`"Yes"`, "Yes", "locked"},
		"address":          {`"feeds@example.org"`, "feeds@example.org", "locked"},
		"other in map":     {`{"value": "maybe-so"}`, "maybe-so", "locked"},
		"number":           {`7351`, "7351", "locked"},
		"unknown key":      {`{"value": "yes", "email": "feeds@example.org"}`, "feeds@example.org", `"email"`},
		"display name":     {`{"value": "yes", "owner": "Ada <feeds@example.org>"}`, "feeds@example.org", "podcast.locked.owner"},
		"angle brackets":   {`{"value": "yes", "owner": "<feeds@example.org>"}`, "feeds@example.org", "podcast.locked.owner"},
		"not an address":   {`{"value": "yes", "owner": "feeds.example.org"}`, "feeds.example.org", "podcast.locked.owner"},
		"control in owner": {`{"value": "yes", "owner": "fee\u000bds@example.org"}`, "ds@example.org", "podcast.locked.owner"},
	} {
		t.Run(name, func(t *testing.T) {
			s := one(t, `"locked": `+tc.locked, "")
			if tc.secret == "" {
				s.fails("en/s.md", tc.field)
			} else {
				s.failsWithout(tc.secret, "en/s.md", tc.field)
			}
		})
	}
}

func TestUpdateFrequency(t *testing.T) {
	t.Parallel()
	for _, value := range []string{"Sporadically", strings.Repeat("Ежедневно ", 30)} {
		if got := firstShow(one(t, `"updateFrequency": "`+value+`"`, "")).UpdateFrequency; got != value {
			t.Errorf("updateFrequency = %q, want %q", got, value)
		}
	}
	one(t, `"updateFrequency": " "`, "").fails("en/s.md", "podcast.updateFrequency", "blank")
}

func TestTxt(t *testing.T) {
	t.Parallel()
	const records = `"txt": [{"value": " 00123\n\t", "purpose": "verify"}, {"value": "05124"}, {"value": "05124"}]`
	want := []content.Txt{{Purpose: "verify", Value: " 00123\n\t"}, {Value: "05124"}, {Value: "05124"}}
	if got := firstShow(one(t, records, "")); !slices.Equal(got.Txt, want) || got.Episodes[0].Txt != nil {
		t.Errorf("show txt = %q, episode txt = %q", got.Txt, got.Episodes[0].Txt)
	}
	if got := firstShow(one(t, "", records)); !slices.Equal(got.Episodes[0].Txt, want) || got.Txt != nil {
		t.Errorf("episode txt = %q, show txt = %q", got.Episodes[0].Txt, got.Txt)
	}
	for name, tc := range map[string]struct{ record, field string }{
		"number":        {`{"value": 123}`, "value"},
		"no value":      {`{"purpose": "verify"}`, "podcast.txt[0].value"},
		"blank value":   {`{"value": " \n "}`, "podcast.txt[0].value"},
		"blank purpose": {`{"value": "a", "purpose": " "}`, "podcast.txt[0].purpose"},
	} {
		t.Run(name, func(t *testing.T) {
			one(t, `"txt": [`+tc.record+`]`, "").fails("en/s.md", tc.field)
			one(t, "", `"txt": [`+tc.record+`]`).fails("en/s/episodes/a.md", tc.field)
		})
	}
}

// Fields that could not be read cause no further reports.
func TestOneReportForAnUnreadableField(t *testing.T) {
	t.Parallel()
	for _, extra := range []string{`"txt": [{"purpose": "verify", "value": 123}]`, `"locked": "Yes"`} {
		_, err := content.Resolve(&one(t, extra, "").Source, false)
		if err == nil || strings.Contains(err.Error(), "\n") {
			t.Errorf("%s: want one diagnostic, got:\n%v", extra, err)
		}
	}
}

func TestFunding(t *testing.T) {
	t.Parallel()
	const links = `"funding": [{"url": "https://example.org/give", "text": "Give"}, {"url": "https://example.net/join", "text": "Join"}]`
	want := []content.Funding{{URL: "https://example.org/give", Text: "Give"}, {URL: "https://example.net/join", Text: "Join"}}
	if got := firstShow(one(t, links, "")); !slices.Equal(got.Funding, want) || got.Episodes[0].Funding != nil {
		t.Errorf("show funding = %q, episode funding = %q", got.Funding, got.Episodes[0].Funding)
	}
	if got := firstShow(one(t, "", links)); !slices.Equal(got.Episodes[0].Funding, want) || got.Funding != nil {
		t.Errorf("episode funding = %q, show funding = %q", got.Episodes[0].Funding, got.Funding)
	}
	for name, tc := range map[string]struct{ link, secret, field string }{
		"no text":     {`{"url": "https://example.org/give"}`, "example.org/give", "podcast.funding[0].text"},
		"blank text":  {`{"url": "https://example.org/give", "text": " "}`, "example.org/give", "podcast.funding[0].text"},
		"no URL":      {`{"text": "Give"}`, "Give", "podcast.funding[0].url"},
		"http":        {`{"url": "http://example.org/give", "text": "Give"}`, "example.org/give", "podcast.funding[0].url"},
		"credentials": {`{"url": "https://ada:hunter2@example.org/give", "text": "Give"}`, "hunter2", "podcast.funding[0].url"},
	} {
		t.Run(name, func(t *testing.T) {
			one(t, `"funding": [`+tc.link+`]`, "").failsWithout(tc.secret, "en/s.md", tc.field)
			one(t, "", `"funding": [`+tc.link+`]`).failsWithout(tc.secret, "en/s/episodes/a.md", tc.field)
		})
	}
}

func TestSeasonNames(t *testing.T) {
	t.Parallel()
	s := one(t, `"seasons": [{"number": 2, "name": "Second"}, {"number": 1, "name": "First"}]`, `"season": 1`)
	s.episode("/s/episodes/b", "en", ep("b", `"season": 2`))
	s.episode("/s/episodes/c", "en", ep("c", `"season": 3`))
	s.episode("/s/episodes/d", "en", ep("d", ""))
	var got []string
	for _, e := range firstShow(s).Episodes {
		got = append(got, e.ID+" "+e.SeasonName)
	}
	if want := []string{"a First", "b Second", "c ", "d "}; !slices.Equal(got, want) {
		t.Errorf("season names = %q, want %q", got, want)
	}

	for name, tc := range map[string]struct{ seasons, field string }{
		"negative":  {`{"number": -1, "name": "None"}`, "podcast.seasons[0].number"},
		"no number": {`{"name": "None"}`, "podcast.seasons[0].number"},
		"two zeros": {`{"number": 0, "name": "A"}, {"number": 0, "name": "B"}`, "podcast.seasons[1].number"},
		"duplicate": {`{"number": 1, "name": "A"}, {"number": 1, "name": "B"}`, "podcast.seasons[1].number"},
		"no name":   {`{"number": 1}`, "podcast.seasons[0].name"},
	} {
		t.Run(name, func(t *testing.T) {
			one(t, `"seasons": [`+tc.seasons+`]`, "").fails("en/s.md", tc.field)
		})
	}
}

func TestEpisodeDisplay(t *testing.T) {
	t.Parallel()
	if got := firstEpisode(one(t, "", `"episode": 3, "episodeDisplay": "III"`)); got.EpisodeDisplay != "III" || got.Episode == nil || *got.Episode != 3 {
		t.Errorf("episode = %+v", got)
	}
	one(t, "", `"episodeDisplay": "III"`).fails("en/s/episodes/a.md", "podcast.episodeDisplay", "podcast.episode")
	one(t, "", `"episode": 3, "episodeDisplay": " "`).fails("en/s/episodes/a.md", "podcast.episodeDisplay", "blank")
	one(t, "", `"episode": 1.5`).fails("en/s/episodes/a.md", "episode", "whole number")
}

const trailerDate = "2024-02-01T09:00:00+01:00"

func TestTrailerReference(t *testing.T) {
	t.Parallel()
	s := one(t, `"trailers": [{"episode": "a"}, {"episode": "a", "title": "Teaser", "season": 7}]`,
		`"season": 2, "episodeType": "full"`)
	show := firstShow(s)
	if len(show.Trailers) != 2 || len(show.Episodes) != 1 || show.Episodes[0].EpisodeType != "full" {
		t.Fatalf("trailers = %+v, episodes = %+v", show.Trailers, show.Episodes)
	}
	for i, want := range []struct {
		title  string
		season int
	}{{"Title of en/s/episodes/a.md", 2}, {"Teaser", 7}} {
		got := show.Trailers[i]
		if got.Title != want.title || got.Season == nil || *got.Season != want.season ||
			got.Audio != "episode/s/a/audio" || !got.PublishedAt.Equal(date("2024-01-01T00:00:00Z")) {
			t.Errorf("trailer %d = %+v", i, got)
		}
	}
	// A reference declares no asset of its own.
	for _, use := range s.resolve().Assets {
		if strings.Contains(use.Ref, "trailer") {
			t.Errorf("asset use %+v", use)
		}
	}
}

func TestOwnTrailer(t *testing.T) {
	t.Parallel()
	s := one(t, `"trailers": [{"id": "soon", "title": "Teaser", "audio": "audio/teaser.mp3", "date": "`+trailerDate+`", "season": 4}]`, "")
	r := s.resolve()
	got := r.Catalog.Shows[0].Trailers
	if len(got) != 1 || got[0].Title != "Teaser" || got[0].Audio != "show/s/trailer/soon" ||
		got[0].Season == nil || *got[0].Season != 4 || !got[0].PublishedAt.Equal(date(trailerDate)) {
		t.Fatalf("trailers = %+v", got)
	}
	if !slices.ContainsFunc(r.Assets, func(u content.AssetUse) bool {
		return u.Ref == "show/s/trailer/soon" && u.Kind == media.Audio && u.Asset.Source == "audio/teaser.mp3"
	}) {
		t.Errorf("assets = %+v", r.Assets)
	}
}

func TestTrailerOfAnotherShow(t *testing.T) {
	t.Parallel()
	s := one(t, `"trailers": [{"episode": "b"}]`, "")
	s.show("/t", "en", `{"id": "t", "author": "Example"}`)
	s.episode("/t/b", "en", ep("b", ""))
	s.fails("en/s.md", "podcast.trailers[0].episode", `an episode of show "t"`, `trailer of show "s"`)

	// Both shows have an episode "a".
	s = one(t, `"trailers": [{"episode": "a"}]`, "")
	s.show("/0", "en", `{"id": "0", "author": "Example"}`)
	s.episode("/0/a", "en", ep("a", ""))
	shows := s.resolve().Catalog.Shows
	i := slices.IndexFunc(shows, func(v content.Show) bool { return v.ID == "s" })
	if got := shows[i].Trailers; len(got) != 1 || got[0].Title != "Title of en/s/episodes/a.md" || got[0].Audio != "episode/s/a/audio" {
		t.Errorf("trailers = %+v", got)
	}
}

// A draft is not in the source document, so it looks like any unknown ID.
func TestTrailerOfAMissingEpisode(t *testing.T) {
	t.Parallel()
	one(t, `"trailers": [{"episode": "a"}, {"episode": "secret-guest"}]`, "").
		failsWithout("secret-guest", "en/s.md", "podcast.trailers[1].episode", `show "s" has no such episode`, "draft, scheduled or expired")
}

func TestMalformedTrailerReference(t *testing.T) {
	t.Parallel()
	one(t, `"trailers": [{"episode": "private/a.mp3"}]`, "").
		failsWithout("private", "en/s.md", "podcast.trailers[0].episode", "is not the ID of an episode")
}

func TestTrailerReferencesAreNotRepeated(t *testing.T) {
	t.Parallel()
	const own = `"title": "T", "date": "` + trailerDate + `", `
	for name, tc := range map[string]struct{ trailer, field string }{
		"signed address":    {`"episode": "https://media.example.org/hunter2.mp3?X-Amz-Signature=hunter2"`, "episode"},
		"path":              {`"episode": "private/hunter2.mp3"`, "episode"},
		"spaces":            {`"episode": " hunter2 "`, "episode"},
		"control character": {`"episode": "hunter2\u000b"`, "episode"},
		"missing":           {`"episode": "hunter2"`, "episode"},
		"trailer ID":        {own + `"audio": "t.mp3", "id": "https://media.example.org/hunter2"`, "id"},
		"shared asset":      {own + `"id": "x", "audio": {"ref": "https://media.example.org/hunter2"}`, "audio.ref"},
	} {
		t.Run(name, func(t *testing.T) {
			s := one(t, `"trailers": [{"episode": "a"}, {`+tc.trailer+`}]`, "")
			s.failsWithout("hunter2", "en/s.md", "podcast.trailers[1]."+tc.field)
		})
	}
}

// The reference of a trailer's audio stays with the trailer, wherever it is in
// the list, and also in the list of users of a shared file.
func TestTrailerIdentity(t *testing.T) {
	t.Parallel()
	trailer := func(id, audio string) string {
		return `{"id": "` + id + `", "title": "T", "date": "` + trailerDate + `", "audio": ` + audio + `}`
	}
	one1, two, shared := trailer("one", `"1.mp3"`), trailer("two", `"2.mp3"`), trailer("three", `{"ref": "jingle"}`)
	const episode = `{"episode": "a"}`
	want := map[string]string{ // user to reference and source
		"show/s/trailer/one":   "show/s/trailer/one 1.mp3",
		"show/s/trailer/two":   "show/s/trailer/two 2.mp3",
		"show/s/trailer/three": "shared/jingle 3.mp3",
	}
	for name, list := range map[string][]string{
		"as written": {one1, two, shared},
		"inserted":   {trailer("new", `"0.mp3"`), episode, one1, two, shared},
		"removed":    {two, shared},
		"reordered":  {shared, two, one1, episode},
	} {
		t.Run(name, func(t *testing.T) {
			s := one(t, `"trailers": [`+strings.Join(list, ", ")+`]`, "")
			s.Data.Assets = map[string]json.RawMessage{"jingle": json.RawMessage(`{"source": "3.mp3"}`)}
			seen := 0
			for _, u := range s.resolve().Assets {
				if w, ok := want[u.UsedBy]; ok {
					seen++
					if got := u.Ref + " " + u.Asset.Source; got != w {
						t.Errorf("%s uses %q, want %q", u.UsedBy, got, w)
					}
				}
			}
			known := len(slices.DeleteFunc(slices.Clone(list), func(v string) bool {
				return v == episode || strings.Contains(v, `"new"`)
			}))
			if seen != known {
				t.Errorf("found %d trailers, want %d", seen, known)
			}
		})
	}
}

func TestTrailerTitleInPrimaryLanguage(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.show("/s", "en", `{"id": "s", "author": "Example", "trailers": [{"episode": "a"}]}`)
	s.episode("/s/a", "en", `{"id": "a"}`)
	s.episode("/s/a", "ru", ep("a", ""))
	if got := firstShow(s).Trailers[0].Title; got != "Title of ru/s/a.md" {
		t.Errorf("title = %q", got)
	}
}

func TestTrailerErrors(t *testing.T) {
	t.Parallel()
	const own = `"id": "x", "title": "T", "audio": "t.mp3", "date": "` + trailerDate + `"`
	for name, tc := range map[string]struct{ trailer, field string }{
		"reference with audio": {`"episode": "a", "audio": "t.mp3"`, "podcast.trailers[0]"},
		"reference with date":  {`"episode": "a", "date": "` + trailerDate + `"`, "podcast.trailers[0]"},
		"reference with ID":    {`"episode": "a", "id": "x"`, "podcast.trailers[0].id"},
		"no ID":                {`"title": "T", "audio": "t.mp3", "date": "` + trailerDate + `"`, "podcast.trailers[0].id"},
		"invalid ID":           {`"id": "Not valid", "title": "T", "audio": "t.mp3", "date": "` + trailerDate + `"`, "podcast.trailers[0].id"},
		"repeated ID":          {own + `}, {` + own, "podcast.trailers[1].id"},
		"no title":             {`"audio": "t.mp3", "date": "` + trailerDate + `"`, "podcast.trailers[0].title"},
		"blank title":          {`"episode": "a", "title": " "`, "podcast.trailers[0].title"},
		"no audio":             {`"title": "T", "date": "` + trailerDate + `"`, "podcast.trailers[0].audio"},
		"no date":              {`"title": "T", "audio": "t.mp3"`, "podcast.trailers[0].date"},
		"date without offset":  {`"title": "T", "audio": "t.mp3", "date": "2024-02-01T09:00:00"`, "podcast.trailers[0].date"},
		"day only":             {`"title": "T", "audio": "t.mp3", "date": "2024-02-01"`, "podcast.trailers[0].date"},
		"negative season":      {own + `, "season": -1`, "podcast.trailers[0].season"},
		"negative, reference":  {`"episode": "a", "season": -1`, "podcast.trailers[0].season"},
	} {
		t.Run(name, func(t *testing.T) {
			one(t, `"trailers": [{`+tc.trailer+`}]`, "").fails("en/s.md", tc.field)
		})
	}
}

// licensed is a site whose show states the given license choice and whose data
// has a license "x" with the given fields besides the name.
func licensed(t *testing.T, fields, choice string) *site {
	t.Helper()
	s := one(t, `"license": `+choice, "")
	if fields != "" {
		fields = ", " + fields
	}
	s.Data.Licenses["x"] = json.RawMessage(`{"name": "X"` + fields + `}`)
	return s
}

const termsChoice = `{"id": "x", "exceptions": "Music", "terms": {"identifier": "Example-Terms", "url": "https://example.org/terms"}}`

func TestLicenseDeclaration(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		fields, choice string
		want           *content.LicenseTerms
	}{
		"no identifier":      {`"url": "https://example.org/x"`, `{"id": "x"}`, nil},
		"http, pages only":   {`"url": "http://example.org/x"`, `{"id": "x"}`, nil},
		"lower case":         {`"identifier": "CC-BY-4.0"`, `{"id": "x"}`, &content.LicenseTerms{Identifier: "cc-by-4.0"}},
		"arr":                {`"identifier": "arr"`, `{"id": "x"}`, &content.LicenseTerms{Identifier: "arr"}},
		"cc-by":              {`"identifier": "cc-by-4.0"`, `{"id": "x"}`, &content.LicenseTerms{Identifier: "cc-by-4.0"}},
		"cc-by-nc":           {`"identifier": "cc-by-nc-4.0"`, `{"id": "x"}`, &content.LicenseTerms{Identifier: "cc-by-nc-4.0"}},
		"cc-by-nc-nd":        {`"identifier": "cc-by-nc-nd-4.0"`, `{"id": "x"}`, &content.LicenseTerms{Identifier: "cc-by-nc-nd-4.0"}},
		"pod-v4v":            {`"identifier": "pod-v4v-1.0"`, `{"id": "x"}`, &content.LicenseTerms{Identifier: "pod-v4v-1.0"}},
		"custom":             {`"identifier": "My-Terms", "url": "https://example.org/x"`, `{"id": "x"}`, &content.LicenseTerms{Identifier: "My-Terms", URL: "https://example.org/x"}},
		"terms":              {`"identifier": "arr"`, termsChoice, &content.LicenseTerms{Identifier: "Example-Terms", URL: "https://example.org/terms"}},
		"terms, pages only":  {"", termsChoice, &content.LicenseTerms{Identifier: "Example-Terms", URL: "https://example.org/terms"}},
		"exceptions, silent": {"", `{"id": "x", "exceptions": "Music"}`, nil},
	} {
		t.Run(name, func(t *testing.T) {
			r := licensed(t, tc.fields, tc.choice).resolve()
			show := r.Catalog.Shows[0]
			for _, l := range []*content.License{show.License, show.Episodes[0].License} {
				if l == nil {
					t.Fatal("no license")
				}
				got := l.Declaration
				if (got == nil) != (tc.want == nil) || got != nil && *got != *tc.want {
					t.Errorf("declaration = %+v, want %+v", got, tc.want)
				}
			}
			if len(r.Warnings) != 0 {
				t.Errorf("warnings = %q", r.Warnings)
			}
		})
	}
}

func TestLicenseErrors(t *testing.T) {
	t.Parallel()
	const data = `data/podcasts/licenses "x"`
	for name, tc := range map[string]struct{ fields, choice, owner, field string }{
		"custom without URL":       {`"identifier": "My-Terms"`, `{"id": "x"}`, data, "url"},
		"http with identifier":     {`"identifier": "arr", "url": "http://example.org/x"`, `{"id": "x"}`, data, "url"},
		"blank identifier":         {`"identifier": " ", "url": "https://example.org/x"`, `{"id": "x"}`, data, "identifier"},
		"terms, no exceptions":     {"", `{"id": "x", "terms": {"identifier": "t", "url": "https://example.org/t"}}`, "en/s.md", "podcast.license.terms"},
		"terms, listed identifier": {"", `{"id": "x", "exceptions": "M", "terms": {"identifier": "CC-BY-4.0", "url": "https://example.org/t"}}`, "en/s.md", "podcast.license.terms.identifier"},
		"terms, no identifier":     {"", `{"id": "x", "exceptions": "M", "terms": {"url": "https://example.org/t"}}`, "en/s.md", "podcast.license.terms.identifier"},
		"terms, no URL":            {"", `{"id": "x", "exceptions": "M", "terms": {"identifier": "t"}}`, "en/s.md", "podcast.license.terms.url"},
		"terms, http":              {"", `{"id": "x", "exceptions": "M", "terms": {"identifier": "t", "url": "http://example.org/t"}}`, "en/s.md", "podcast.license.terms.url"},
		"optOut with terms":        {"", `{"optOut": true, "terms": {"identifier": "t", "url": "https://example.org/t"}}`, "en/s.md", "optOut"},
	} {
		t.Run(name, func(t *testing.T) {
			licensed(t, tc.fields, tc.choice).fails(tc.owner, tc.field)
		})
	}
}

// Whitespace around an identifier is an error, and does not turn a listed license
// into a custom one.
func TestLicenseIdentifierWhitespace(t *testing.T) {
	t.Parallel()
	for _, space := range []string{" ", "\t", "\n", "\u00a0", "\u200b"} {
		for _, id := range []string{"CC-BY-4.0", "Own-Terms"} {
			for _, v := range []string{space + id, id + space, space + id + space} {
				_, err := content.Resolve(&licensed(t, `"identifier": `+quote(v), `{"id": "x"}`).Source, false)
				if err == nil || !strings.Contains(err.Error(), "identifier: starts or ends with whitespace") {
					t.Errorf("license %q: %v", v, err)
				} else if got := strings.Contains(err.Error(), "url: is required"); got != (id == "Own-Terms") {
					t.Errorf("license %q is not classified as without whitespace:\n%v", v, err)
				}
				_, err = content.Resolve(&licensed(t, "", `{"id": "x", "exceptions": "M", "terms": {"url": "https://example.org/t", "identifier": `+quote(v)+`}}`).Source, false)
				if err == nil || !strings.Contains(err.Error(), "podcast.license.terms.identifier: starts or ends with whitespace") {
					t.Errorf("terms %q: %v", v, err)
				} else if got := strings.Contains(err.Error(), "public license"); got != (id == "CC-BY-4.0") {
					t.Errorf("terms %q are not classified as without whitespace:\n%v", v, err)
				}
			}
		}
	}
}

func TestLicenseOptOut(t *testing.T) {
	t.Parallel()
	s := licensed(t, `"identifier": "arr"`, `{"id": "x"}`)
	s.episode("/s/episodes/b", "en", ep("b", `"license": {"optOut": true}`))
	episodes := firstShow(s).Episodes
	if episodes[0].License == nil || episodes[1].License != nil {
		t.Errorf("licenses = %+v, %+v", episodes[0].License, episodes[1].License)
	}
}

// The warning about exceptions names the place that states them, once.
func TestLicenseExceptionsWarning(t *testing.T) {
	t.Parallel()
	const choice = `{"id": "x", "exceptions": "Music"}`
	for name, tc := range map[string]struct{ site, show, episode, owner string }{
		"site":    {choice, "", "", "site configuration"},
		"show":    {"", choice, "", "en/s.md"},
		"episode": {"", "", choice, "en/s/episodes/a.md"},
	} {
		t.Run(name, func(t *testing.T) {
			extra := func(v string) string {
				if v == "" {
					return ""
				}
				return `"license": ` + v
			}
			s := one(t, extra(tc.show), extra(tc.episode))
			if tc.site != "" {
				s.Settings = json.RawMessage(`{"license": ` + tc.site + `}`)
			}
			s.Data.Licenses["x"] = json.RawMessage(`{"name": "X", "identifier": "arr"}`)
			for i := range 3 {
				s.episode("/s/episodes/e"+strconv.Itoa(i), "en", ep("e"+strconv.Itoa(i), ""))
			}
			r := s.resolve()
			if len(r.Warnings) != 1 || !strings.Contains(r.Warnings[0], tc.owner) || !strings.Contains(r.Warnings[0], "license.exceptions") {
				t.Errorf("warnings, want one about %s:\n%s", tc.owner, strings.Join(r.Warnings, "\n"))
			}
		})
	}
}

func TestDiscussionProtocol(t *testing.T) {
	t.Parallel()
	discussion := func(fields string) *site { return one(t, "", `"discussion": {`+fields+`}`) }
	for name, tc := range map[string]struct{ fields, protocol string }{
		"not stated":     {`"rootURI": "https://social.example.org/@ada/1"`, ""},
		"activitypub":    {`"rootURI": "https://social.example.org/@ada/1", "protocol": "activitypub"`, "activitypub"},
		"another scheme": {`"rootURI": "at://did:plc:example/post/1"`, ""},
	} {
		if got := firstEpisode(discussion(tc.fields)).Discussion; got == nil || got.Protocol != tc.protocol {
			t.Errorf("%s: discussion = %+v, want protocol %q", name, got, tc.protocol)
		}
	}
	for name, tc := range map[string]struct{ fields, field string }{
		"other protocol": {`"rootURI": "https://social.example.org/1", "protocol": "atproto"`, "podcast.discussion.protocol"},
		"capitals":       {`"rootURI": "https://social.example.org/1", "protocol": "ActivityPub"`, "podcast.discussion.protocol"},
		"no root":        {`"url": "https://social.example.org/1", "protocol": "activitypub"`, "podcast.discussion.rootURI"},
		"http root":      {`"rootURI": "http://social.example.org/1", "protocol": "activitypub"`, "podcast.discussion.rootURI"},
		"not a web root": {`"rootURI": "at://did:plc:example/post/1", "protocol": "activitypub"`, "podcast.discussion.rootURI"},
	} {
		t.Run(name, func(t *testing.T) {
			discussion(tc.fields).fails("en/s/episodes/a.md", tc.field)
		})
	}
}

// Only feeds treat a missing group as "cast". Pages get what the author wrote.
func TestCreditsKeepTheWrittenGroup(t *testing.T) {
	t.Parallel()
	s := one(t, "", `"credits": [{"person": "ada", "roles": ["Host"]}, {"person": "ada", "group": "Cast", "roles": ["Host", "host"]}]`)
	want := []content.Credit{
		{Person: "ada", Role: "Host"}, {Person: "ada", Group: "Cast", Role: "Host"}, {Person: "ada", Group: "Cast", Role: "host"},
	}
	if got := firstEpisode(s).Credits; !slices.Equal(got, want) {
		t.Errorf("credits = %+v, want %+v", got, want)
	}
}

func TestControlCharacters(t *testing.T) {
	t.Parallel()
	const bad = `"a\u000bb"`
	const data = `data/podcasts/licenses "x"`
	for name, tc := range map[string]struct{ show, episode, owner, field string }{
		"updateFrequency": {`"updateFrequency": ` + bad, "", "en/s.md", "podcast.updateFrequency"},
		"txt value":       {`"txt": [{"value": ` + bad + `}]`, "", "en/s.md", "podcast.txt[0].value"},
		"txt purpose":     {"", `"txt": [{"value": "v", "purpose": ` + bad + `}]`, "en/s/episodes/a.md", "podcast.txt[0].purpose"},
		"funding text":    {`"funding": [{"url": "https://example.org/", "text": ` + bad + `}]`, "", "en/s.md", "podcast.funding[0].text"},
		"season name":     {`"seasons": [{"number": 1, "name": ` + bad + `}]`, "", "en/s.md", "podcast.seasons[0].name"},
		"episodeDisplay":  {"", `"episode": 1, "episodeDisplay": ` + bad, "en/s/episodes/a.md", "podcast.episodeDisplay"},
		"trailer title":   {`"trailers": [{"episode": "a", "title": ` + bad + `}]`, "", "en/s.md", "podcast.trailers[0].title"},
		"terms": {`"license": {"id": "cc-by", "exceptions": "M", "terms": {"identifier": ` + bad + `, "url": "https://example.org/t"}}`, "",
			"en/s.md", "podcast.license.terms.identifier"},
		"role":  {`"credits": [{"person": "ada", "roles": [` + bad + `]}]`, "", "en/s.md", "podcast.credits[0].roles"},
		"group": {"", `"credits": [{"person": "ada", "group": ` + bad + `, "roles": ["Host"]}]`, "en/s/episodes/a.md", "podcast.credits[0].group"},
	} {
		t.Run(name, func(t *testing.T) {
			one(t, tc.show, tc.episode).fails(tc.owner, tc.field, "U+000B")
		})
	}
	t.Run("license identifier", func(t *testing.T) {
		licensed(t, `"identifier": `+bad+`, "url": "https://example.org/x"`, `{"id": "x"}`).fails(data, "identifier", "U+000B")
	})
	for field, person := range map[string]string{
		"name":     `{"name": ` + bad + `}`,
		"names.ru": `{"name": "Ada", "names": {"ru": ` + bad + `}}`,
	} {
		t.Run(field, func(t *testing.T) {
			s := one(t, `"credits": [{"person": "ada", "roles": ["Host"]}]`, "")
			s.Data.People["ada"] = json.RawMessage(person)
			s.fails(`data/podcasts/people "ada"`, field, "U+000B")
		})
	}
}
