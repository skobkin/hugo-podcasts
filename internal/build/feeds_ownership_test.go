package build

import (
	"errors"
	"io/fs"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// These tests cover who owns a feed path, what happens when a feed cannot be
// trusted and whether the same site always gives the same feeds.

const (
	ownClock = "2025-06-01T12:00:00Z"
	duskFile = "content/en/field-notes/episodes/dusk.md"
	ownRSS   = `<?xml version="1.0"?><rss version="2.0"><channel><title>Other</title></channel></rss>`
)

// ownBuild builds with a fixed time, in production or as a preview.
func (s *site) ownBuild(clock string, preview bool) string {
	s.t.Helper()
	o := s.options()
	o.Clock, o.Preview = clock, preview
	public, err := Build(o)
	if err != nil {
		s.t.Fatalf("build failed: %v\n%s", err, &s.log)
	}
	return public
}

// ownHugo renders the site as somebody who runs Hugo directly.
func (s *site) ownHugo() (string, error) {
	cmd := exec.Command(hugoPath, "--noBuildLock")
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(), "HUGO_MODULE_PROXY=off")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func wantError(t *testing.T, what string, err error, want ...string) {
	t.Helper()
	for _, text := range want {
		if err == nil || !strings.Contains(err.Error(), text) {
			t.Errorf("%s: error %v, want %q", what, err, text)
		}
	}
}

// TestFeedPathHasOneOwner complements the static file and Hugo's own feed in
// TestInvalidSites and the bundled files in TestBundledFilesAndPodcastPaths.
func TestFeedPathHasOneOwner(t *testing.T) {
	t.Parallel()
	const field, example = `the feed of show "field-notes"`, `the feed of show "example-show"`
	for name, tc := range map[string]struct {
		change func(*site)
		want   []string
	}{
		"alias of a page": {
			func(s *site) { s.page("content/en/clash.md", "title: Clash\naliases: [/feeds/field-notes.xml]") },
			[]string{"/feeds/field-notes.xml", field, "clash.md"},
		},
		"page URL": {
			func(s *site) { s.page("content/en/clash.md", "title: Clash\nurl: /feeds/field-notes.xml") },
			[]string{"/feeds/field-notes.xml", field, "clash.md"},
		},
		"bundled feed": {
			func(s *site) { s.write("content/en/@example-show/feed.xml", ownRSS) },
			[]string{"@example-show/feed.xml", `show "example-show"`, "reserved for its feed"},
		},
		"bundled feed by case": {
			func(s *site) { s.write("content/en/@example-show/FEED.XML", ownRSS) },
			[]string{"/@example-show/FEED.XML", "letter case", example},
		},
		"local asset": {
			func(s *site) {
				s.replace(dawnFile, "source: texts/dawn.srt", "source: texts/dawn.srt\n      destination: feeds/field-notes.xml")
			},
			[]string{"/feeds/field-notes.xml", field, "episode/field-notes/dawn/transcript/en.srt"},
		},
		"another show": {
			func(s *site) {
				s.page("content/en/other/_index.md", "title: Other\ntype: podcast-show\npodcast:\n  id: other\n  feedPath: /feeds/field-notes.xml")
			},
			[]string{"/feeds/field-notes.xml", field, `the feed of show "other"`},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			before := tree(t, s.build())
			tc.change(s)
			s.fail(tc.want...)
			sameTree(t, "previous site", before, tree(t, s.path("build/podcasts/production/public")))
		})
	}
}

func TestVerifyComparesFeeds(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	if err := Verify(s.options(), public); err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(public, filepath.FromSlash(fieldFeed))
	body := readFile(t, name)
	changed := strings.Replace(body, "Dawn", "Down", 1)
	parseFeed(t, changed)
	if changed == body {
		t.Fatal("the feed does not contain the title")
	}
	write := func(body string) error { return os.WriteFile(name, []byte(body), 0o644) }
	// The changed title is wrong for the catalog too, but a file that is not the
	// prepared one is only reported as such.
	if err := write(changed); err != nil {
		t.Fatal(err)
	}
	const other = `show "field-notes": output file "` + fieldFeed + `" occupies the path reserved for its feed, but is not the feed that was prepared`
	if err := Verify(s.options(), public); err == nil || err.Error() != other {
		t.Errorf("a changed title: %v, want %s", err, other)
	}
	if err := write(body); err != nil {
		t.Fatal(err)
	}
	copied := filepath.Join(t.TempDir(), "feed.xml")
	if err := os.WriteFile(copied, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	for what, change := range map[string]func() error{
		"missing":       func() error { return os.Remove(name) },
		"truncated":     func() error { return write(body[:len(body)/2]) },
		"one character": func() error { return write(changed) },
		"other show":    func() error { return write(readFile(t, filepath.Join(public, exampleFeed))) },
		// The target is right, but it is not part of the site.
		"symbolic link": func() error { return errors.Join(os.Remove(name), os.Symlink(copied, name)) },
	} {
		if err := change(); err != nil {
			t.Fatal(err)
		}
		wantError(t, what, Verify(s.options(), public), `show "field-notes"`, fieldFeed)
		if err := errors.Join(os.RemoveAll(name), write(body)); err != nil {
			t.Fatal(err)
		}
	}
}

// TestSplitWorkflowFeeds runs prepare, Hugo, copy-media and verify.
func TestSplitWorkflowFeeds(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	built := s.ownBuild(ownClock, false)
	want := map[string]string{}
	for _, name := range []string{exampleFeed, fieldFeed} {
		want[name] = readFile(t, filepath.Join(built, filepath.FromSlash(name)))
	}
	o := s.options()
	o.Clock = ownClock
	prepare := func() {
		t.Helper()
		if err := Prepare(o); err != nil {
			t.Fatal(err)
		}
	}
	hugo := func() {
		t.Helper()
		if out, err := s.ownHugo(); err != nil {
			t.Fatalf("hugo: %v\n%s", err, out)
		}
	}
	public := s.path("public")
	prepare()
	hugo()
	wantError(t, "before copy-media", Verify(o, public), `its feed "`+fieldFeed+`" is missing`, `"podcasts copy-media"`)
	for range 2 {
		if err := errors.Join(CopyMedia(o, public), Verify(o, public)); err != nil {
			t.Fatal(err)
		}
		for name, body := range want {
			if s.read("public/"+name) != body {
				t.Errorf("%s differs from the one of Build", name)
			}
		}
	}

	s.replace(dawnFile, "title: Dawn", "title: Daybreak")
	prepare()
	hugo() // does not remove the old feed
	wantError(t, "old feed", CopyMedia(o, public), `show "field-notes"`, `output file "`+fieldFeed+`"`, "hugo --cleanDestinationDir")
	if s.read("public/"+fieldFeed) != want[fieldFeed] {
		t.Error("the old feed was overwritten")
	}

	for what, change := range map[string][2]string{
		"text":        {"Notes from an early morning.", "Notes from a cold morning."},
		"description": {"type: podcast-episode", "type: podcast-episode\ndescription: Early."},
	} {
		s.replace(dawnFile, change[0], change[1])
		if out, err := s.ownHugo(); err == nil || !strings.Contains(out, `run "podcasts prepare" again`) {
			t.Errorf("hugo after a change of the %s: %v\n%s", what, err, out)
		}
		s.replace(dawnFile, change[1], change[0])
	}

	// The feed moves, but its old file stays.
	s.replace("content/en/field-notes/_index.md", `feedPath: "/feeds/field-notes.xml"`, "feedPath: /feeds/moved.xml")
	prepare()
	hugo()
	if err := CopyMedia(o, public); err != nil {
		t.Fatal(err)
	}
	wantError(t, "feed at an old path", Verify(o, public), `output file "`+fieldFeed+`"`, "no show has its feed there")
	if err := errors.Join(os.Remove(s.path("public/"+fieldFeed)), Verify(o, public)); err != nil {
		t.Errorf("without the old feed: %v", err)
	}

	if err := os.RemoveAll(s.path("build/podcasts/production/feeds")); err != nil {
		t.Fatal(err)
	}
	wantError(t, "without prepared feeds", Verify(o, public), "run prepare again")
}

func TestSplitWorkflowFeedsWithoutLocalMedia(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.replace("hugo.toml", `mode = "local"`, `mode = "s3"`)
	if err := Prepare(s.options()); err != nil {
		t.Fatal(err)
	}
	for ref, a := range s.inventory("production") {
		if a.Mode != "s3" {
			t.Fatalf("%s is not on S3", ref)
		}
	}
	if out, err := s.ownHugo(); err != nil {
		t.Fatalf("hugo: %v\n%s", err, out)
	}
	if err := errors.Join(CopyMedia(s.options(), s.path("public")), Verify(s.options(), s.path("public"))); err != nil {
		t.Fatal(err)
	}
	publishedFeed(t, s.path("public"), exampleFeed)
	publishedFeed(t, s.path("public"), fieldFeed)
}

func TestPreviewFeeds(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.replace(unreleasedFile, "  guid:\n    value: example-show-unreleased\n    isPermaLink: false\n", "")
	production := tree(t, s.ownBuild(ownClock, false))

	drafts := readFile(t, filepath.Join(s.ownBuild(ownClock, true), exampleFeed))
	preview := parseFeed(t, drafts)
	items := map[string]rssItem{}
	for _, i := range preview.Channel.Items {
		items[i.Title] = i
	}
	for _, title := range []string{"Unreleased episode", "Scheduled episode", "Retired episode"} {
		if _, ok := items[title]; !ok {
			t.Errorf("the preview feed lacks %q", title)
		}
	}
	if items["Unreleased episode"].GUID != nil {
		t.Errorf("an episode without a GUID has %+v", items["Unreleased episode"].GUID)
	}
	if log := s.log.String(); !strings.Contains(log, "warning: ") || !strings.Contains(log, "podcast.guid") {
		t.Errorf("no warning about the missing GUID:\n%s", log)
	}
	if block := preview.Channel.Block; block == nil || *block != "Yes" {
		t.Error("the preview feed is not blocked")
	}
	const hub = `rel="hub"`
	if !strings.Contains(production[exampleFeed], hub) || strings.Contains(drafts, hub) {
		t.Error("only the production feed should announce the hub")
	}

	after := tree(t, s.ownBuild(ownClock, false))
	for _, name := range []string{exampleFeed, fieldFeed} {
		if after[name] == "" || after[name] != production[name] {
			t.Errorf("%s differs after a preview", name)
		}
		for _, private := range []string{marker, "Unreleased episode", "Scheduled episode", "Retired episode"} {
			if strings.Contains(after[name], private) {
				t.Errorf("%s contains %q", name, private)
			}
		}
	}
}

func TestServeFeeds(t *testing.T) {
	s := newSite(t)
	const legacy = "https://site.example.org/radio/audio/dawn-old.mp3"
	s.replace(dawnFile, "audio: field-notes/dawn.mp3", "audio: {source: field-notes/dawn.mp3, legacyURL: \""+legacy+"\"}")
	// Old addresses of files that the development server has itself.
	s.replace(dawnFile, "source: texts/dawn.srt", "source: texts/dawn.srt\n      legacyURL: http://old.example.net/dawn.srt")
	s.replace(pilotFile, "chapters: chapters/pilot.json", "chapters: {source: chapters/pilot.json, legacyURL: http://old.example.net/pilot.json}")
	srv := s.serve("")

	// The server has no HTTPS, and still its feeds keep the tags, with its own addresses.
	tracksOf := func(feed, guid string) []string {
		t.Helper()
		_, body := srv.get(srv.base + feed)
		for _, i := range readPodcast(t, body).items {
			if i.guid == guid {
				return slices.Concat(named(i.elements, "chapters"), named(i.elements, "transcript"))
			}
		}
		t.Fatalf("%s has no item %s", feed, guid)
		return nil
	}
	equal(t, "tracks of dawn", tracksOf(fieldFeed, "http://old.example.net/?p=12"), []string{
		`transcript language="en" type="application/x-subrip" url="` + srv.base + `texts/dawn.srt"`,
	})
	equal(t, "tracks of the pilot", tracksOf(exampleFeed, feedBase+"@example-show/episodes/pilot/"), []string{
		`chapters type="application/json+chapters" url="` + srv.base + `chapters/pilot.json"`,
		`transcript language="en" rel="captions" type="application/x-subrip" url="` + srv.base + `texts/pilot.en.srt"`,
		`transcript language="ru" type="application/x-subrip" url="` + srv.base + `texts/pilot.ru.srt"`,
	})
	for name, source := range map[string]string{
		"texts/dawn.srt": "texts/dawn.srt", "chapters/pilot.json": "chapters/pilot.json",
		"texts/pilot.en.srt": "texts/pilot.en.srt", "texts/pilot.ru.srt": "texts/pilot.ru.srt",
	} {
		if response, body := srv.get(srv.base + name); response.StatusCode != http.StatusOK || body != s.read("media/"+source) {
			t.Errorf("%s: %s", name, response.Status)
		}
	}

	var body string
	for _, method := range []string{http.MethodHead, http.MethodGet} {
		var response *http.Response
		response, body = srv.request(method, srv.base+fieldFeed)
		if h := response.Header; response.StatusCode != http.StatusOK || h.Get("Content-Type") != "application/rss+xml; charset=utf-8" || h.Get("Cache-Control") != "no-store" {
			t.Errorf("%s: %s %v", method, response.Status, h)
		}
	}
	feed := parseFeed(t, body)
	links := []string{feed.Channel.Link[0]}
	for _, item := range feed.Channel.Items {
		links = append(links, item.Link, item.Enclosures[0].URL)
	}
	for _, link := range links {
		if !strings.HasPrefix(link, srv.base) {
			t.Errorf("%s does not point to this server", link)
		}
	}
	dawn := feed.item(t, "http://old.example.net/?p=12")
	if got, want := dawn.Enclosures[0].URL, srv.assets()["episode/field-notes/dawn/audio"].PublicURL; got != want {
		t.Errorf("enclosure %s, want the preview address %s", got, want)
	}
	if response, audio := srv.get(dawn.Enclosures[0].URL); response.StatusCode != http.StatusOK || audio != s.read("media/field-notes/dawn.mp3") {
		t.Errorf("enclosure: %s", response.Status)
	}
	if response, _ := srv.get(srv.base + "ru/" + exampleFeed); response.StatusCode != http.StatusNotFound {
		t.Errorf("a feed of a translation: %s", response.Status)
	}

	s.replace(dawnFile, "Notes from an early morning.", "Notes from a changed morning.")
	deadline := time.Now().Add(20 * time.Second)
	for {
		response, page := srv.get(dawn.Link)
		if response.StatusCode == http.StatusOK && strings.Contains(page, "changed morning") && strings.Contains(page, "data-podcast-asset") {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the changed page: %s\n%s\n%s", response.Status, page, &srv.log)
		}
		time.Sleep(20 * time.Millisecond)
	}
	// Only a restart updates the feed. That is documented, so it is no warning.
	if _, now := srv.get(srv.base + fieldFeed); now != body {
		t.Error("the feed has changed without a restart")
	}
	if log := s.read("hugo.log"); !strings.Contains(log, "Change detected") || strings.Contains(log, "has a text that has changed") {
		t.Errorf("want a rebuild without a warning about the feed:\n%s", log)
	}
}

// TestFeedsDoNotDependOnTheRun uses other directories, file times and build times.
func TestFeedsDoNotDependOnTheRun(t *testing.T) {
	t.Parallel()
	a, b := newSite(t), newSite(t)
	old := time.Date(2001, 2, 3, 4, 5, 6, 0, time.UTC)
	err := filepath.WalkDir(filepath.Dir(b.dir), func(name string, _ fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		return os.Chtimes(name, old, old)
	})
	if err != nil {
		t.Fatal(err)
	}
	// The same episodes are public at both times.
	first := tree(t, a.ownBuild(ownClock, false))
	second := tree(t, b.ownBuild("2026-06-01T12:00:00Z", false))
	for _, name := range []string{exampleFeed, fieldFeed} {
		if first[name] == "" || first[name] != second[name] {
			t.Errorf("%s differs:\n%s\n%s", name, first[name], second[name])
		}
	}
}

func TestSharedAssetsInFeeds(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("data/podcasts/assets.yaml", s.read("data/podcasts/assets.yaml")+"shared-audio:\n  source: field-notes/dawn.mp3\n")
	for _, name := range []string{dawnFile, duskFile} {
		s.replace(name, "  id: ", "  artwork: {ref: bonus-cover}\n  id: ")
	}
	before := tree(t, s.build())
	s.replace(dawnFile, "audio: field-notes/dawn.mp3", "audio: {ref: shared-audio}")
	s.replace(duskFile, "audio: field-notes/dusk.mp3", "audio: {ref: shared-audio}")
	s.fail(`episode "dawn"`, `episode "dusk"`, `show "field-notes"`, "same address")
	sameTree(t, "previous site", before, tree(t, s.path("build/podcasts/production/public")))
}

func TestShowWithoutPublicEpisodes(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for _, name := range []string{dawnFile, duskFile} {
		s.replace(name, "type: podcast-episode", "type: podcast-episode\ndraft: true")
	}
	public := s.build()
	if n := len(publishedFeed(t, public, fieldFeed).Channel.Items); n != 0 {
		t.Errorf("the feed has %d items", n)
	}
	if err := Verify(s.options(), public); err != nil {
		t.Error(err)
	}
}

func TestSiteWithoutPodcasts(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for _, name := range []string{"content/en/@example-show", "content/ru/@example-show", "content/en/field-notes"} {
		if err := os.RemoveAll(s.path(name)); err != nil {
			t.Fatal(err)
		}
	}
	public := s.build()
	if exists(s.path("build/podcasts/production/feeds")) {
		t.Error("the profile has a directory for feeds")
	}
	for name, body := range tree(t, public) {
		if strings.HasSuffix(name, "feed.xml") || strings.Contains(body, "xmlns:itunes") {
			t.Errorf("%s is a podcast feed", name)
		}
	}
	if err := Verify(s.options(), public); err != nil {
		t.Error(err)
	}
}

func TestControlCharactersInFeeds(t *testing.T) {
	t.Parallel()
	for name, change := range map[string][2]string{
		"content": {"Notes from an early morning.", "Notes from an early\u000bmorning."},
		"title":   {"title: Dawn", `title: "Dawn\u0007"`},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.replace(dawnFile, change[0], change[1])
			s.fail("field-notes/episodes/dawn.md", "U+00")
		})
	}
}
