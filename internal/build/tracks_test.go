package build

import (
	"fmt"
	"html"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// These tests cover chapters and transcripts in real builds. Every expected
// value is written out.

// trackElements returns the chapters and transcript elements of one item.
func trackElements(t *testing.T, public, feed, guid string) []string {
	t.Helper()
	for _, i := range publishedPodcast(t, public, feed).items {
		if i.guid == guid {
			return slices.Concat(named(i.elements, "chapters"), named(i.elements, "transcript"))
		}
	}
	t.Fatalf("%s has no item %q", feed, guid)
	return nil
}

func (s *site) show(id, extra string) {
	s.t.Helper()
	s.page("content/en/"+id+"/_index.md", "title: "+id+"\ntype: podcast-show\npodcast:\n  id: "+id+"\n"+extra)
}

func (s *site) sharedAsset(id, source, extra string) {
	s.t.Helper()
	s.write("data/podcasts/assets.yaml", s.read("data/podcasts/assets.yaml")+id+":\n  source: "+source+"\n"+extra)
}

func TestInlineChapterModes(t *testing.T) {
	t.Parallel()
	const (
		words    = "TRANSCRIPT-ONLY-WORDS"
		chapters = `{"version": "1.2.0", "chapters": [
  {"startTime": 0, "title": "Chapter-only start"},
  {"startTime": 7, "title": "Marker", "toc": false},
  {"startTime": 3723.9, "title": "<b>Chapter-only</b> ]]> & more"}
]}`
		list = "<p>00:00:00 Chapter-only start<br>\n01:02:03 &lt;b&gt;Chapter-only&lt;/b&gt; ]]&gt; &amp; more</p>"
		// Hand-written times, a link and formatting.
		written = "- 00:00 Welcome\n- 00:01 [Other](other.html) & *more*"
	)
	rendered := func(id string) string {
		return "<ul>\n<li>00:00 Welcome</li>\n<li>00:01 <a href=\"https://site.example.org/radio/" + id + "/other.html\">Other</a> &amp; <em>more</em></li>\n</ul>"
	}
	s := newSite(t)
	s.write("media/t/chapters.json", chapters)
	s.write("media/t/words.srt", "1\n00:00:00,000 --> 00:00:01,000\n"+words+"\n")
	s.sharedAsset("inline-chapters", "t/chapters.json", "")
	s.sharedAsset("inline-words", "t/words.srt", "")
	s.show("on", "  inlineChapters: auto")
	s.show("unset", "")
	const tracks = "  chapters: {ref: inline-chapters}\n  transcripts: [{ref: inline-words, language: en}]\n"
	for _, e := range []struct{ show, id, mode, body string }{
		{"on", "inherited", "", "Notes with a [link](more.html)."},
		{"on", "empty", "", ""},
		{"on", "manual", "manual", written},
		{"on", "off", `"off"`, written},
		{"unset", "default", "", written},
		{"unset", "own", "auto", written},
	} {
		extra := tracks
		if e.mode != "" {
			extra += "  inlineChapters: " + e.mode + "\n"
		}
		s.episodePage("content/en/"+e.show+"/"+e.id+".md", e.id, "2024-01-01T00:00:00Z", extra, e.body)
	}
	public := s.build()

	for _, tc := range []struct{ show, id, want string }{
		{"on", "inherited", `<p>Notes with a <a href="https://site.example.org/radio/on/inherited/more.html">link</a>.</p>` + "\n" + list},
		{"on", "empty", list},
		{"on", "manual", rendered("on/manual")},
		{"on", "off", rendered("on/off")},
		{"unset", "default", rendered("unset/default")},
		{"unset", "own", rendered("unset/own") + "\n" + list},
	} {
		feed := publishedFeed(t, public, tc.show+"/feed.xml")
		item := feed.item(t, "guid-"+tc.id)
		equal(t, tc.id+" description", str(item.Description), tc.want)
		equal(t, tc.id+" content", str(item.Content), tc.want)
		// The external tags do not depend on the mode.
		if got := trackElements(t, public, tc.show+"/feed.xml", "guid-"+tc.id); len(got) != 2 {
			t.Errorf("%s: tags %q", tc.id, got)
		}
		body := page(t, public, tc.show+"/"+tc.id)
		for _, unwanted := range []string{"Chapter-only", "01:02:03", words} {
			if strings.Contains(body, unwanted) {
				t.Errorf("the page of %s contains %q", tc.id, unwanted)
			}
		}
	}
	catalog := s.read("build/podcasts/production/catalog.json")
	for _, unwanted := range []string{"Chapter-only", words} {
		if strings.Contains(catalog, unwanted) {
			t.Errorf("the catalog contains %q", unwanted)
		}
	}
}

func TestTracksInMixedStorage(t *testing.T) {
	t.Parallel()
	const (
		oldChapters = "https://old.example.net/chapters?v=2&sign=a%2Bb"
		oldWords    = "https://old.example.net/words?id=1&k=%2B"
		base        = "https://site.example.org/radio/"
		bucket      = "https://media.example.org/shows/"
	)
	s := newSite(t)
	files := map[string]string{
		"m/shared.json": `{"version": "1.2.0", "chapters": [{"startTime": 0, "title": "Shared"}]}`,
		"m/local.json":  `{"version": "1.2.0", "chapters": [{"startTime": 0, "title": "Local"}]}`,
		"m/remote.json": `{"version": "1.2.0", "chapters": [{"startTime": 0, "title": "Remote"}]}`,
		"m/en.srt":      "1\n00:00:00,000 --> 00:00:01,000\nEnglish words.\n",
		"m/de.vtt":      "WEBVTT\n\n00:00.000 --> 00:01.000\nDeutsche Worte.\n",
		"m/words.json":  `{"version": "1.0.0", "segments": [{"startTime": 0, "endTime": 1, "body": "Mots."}]}`,
		"m/ru.html":     "<p>Слова.</p>\n",
	}
	for name, body := range files {
		s.write("media/"+name, body)
	}
	s.sharedAsset("mixed-chapters", "m/shared.json", "  legacyURL: \""+oldChapters+"\"\n")
	s.sharedAsset("mixed-words", "m/words.json", "")
	s.show("mix", "")
	s.episodePage("content/en/mix/all.md", "all", "2024-01-03T00:00:00Z", `  chapters: {ref: mixed-chapters}
  transcripts:
    - {source: m/en.srt, language: en-GB, rel: captions}
    - {source: m/de.vtt, language: de, mode: s3}
    - {ref: mixed-words, language: fr, rel: captions}
    - {source: m/ru.html, language: ru, legacyURL: "`+oldWords+`"}
`, "")
	s.episodePage("content/en/mix/local.md", "local", "2024-01-02T00:00:00Z", "  chapters: m/local.json\n", "")
	s.episodePage("content/en/mix/remote.md", "remote", "2024-01-01T00:00:00Z", "  chapters: {source: m/remote.json, mode: s3}\n", "")
	public := s.build()

	const chaptersType = `chapters type="application/json+chapters" url="`
	equal(t, "all", trackElements(t, public, "mix/feed.xml", "guid-all"), []string{
		chaptersType + oldChapters + `"`,
		`transcript language="en-GB" rel="captions" type="application/x-subrip" url="` + base + `m/en.srt"`,
		`transcript language="de" type="text/vtt" url="` + bucket + `m/de.vtt"`,
		`transcript language="fr" rel="captions" type="application/json" url="` + base + `m/words.json"`,
		`transcript language="ru" type="text/html" url="` + oldWords + `"`,
	})
	equal(t, "local", trackElements(t, public, "mix/feed.xml", "guid-local"), []string{chaptersType + base + `m/local.json"`})
	equal(t, "remote", trackElements(t, public, "mix/feed.xml", "guid-remote"), []string{chaptersType + bucket + `m/remote.json"`})

	output := tree(t, public)
	for _, name := range []string{"m/shared.json", "m/local.json", "m/en.srt", "m/words.json", "m/ru.html"} {
		equal(t, "published "+name, output[name], files[name])
	}
	for name, body := range output {
		if body == files["m/de.vtt"] || body == files["m/remote.json"] {
			t.Errorf("%s publishes a file of the bucket", name)
		}
	}
	for id, want := range map[string][]string{
		"all":    {oldChapters, base + "m/en.srt", bucket + "m/de.vtt", base + "m/words.json", oldWords},
		"local":  {base + "m/local.json"},
		"remote": {bucket + "m/remote.json"},
	} {
		var got []string
		for _, m := range assetElement.FindAllStringSubmatch(page(t, public, "mix/"+id), -1) {
			if ref := html.UnescapeString(m[1]); strings.HasSuffix(ref, "/chapters") || strings.Contains(ref, "/transcript/") || strings.HasPrefix(ref, "shared/mixed-") {
				got = append(got, html.UnescapeString(linkTarget.FindStringSubmatch(m[0])[1]))
			}
		}
		equal(t, "links of "+id, got, want)
	}
}

// TestTracksFollowMediaRoot runs the helper itself, so that the working
// directory can differ.
func TestTracksFollowMediaRoot(t *testing.T) {
	t.Parallel()
	helper := filepath.Join(t.TempDir(), "podcasts")
	compile := exec.Command("go", "build", "-o", helper, "./cmd/podcasts")
	compile.Dir = repository
	if out, err := compile.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s := newSite(t)
	elsewhere := t.TempDir()
	override := filepath.Join(elsewhere, "override")
	copyTree(t, s.path("media"), override)

	run := func(dir string, args ...string) (string, error) {
		cmd := exec.Command(helper, append([]string{"build", "--hugo", hugoPath, "--clock", ownClock}, args...)...)
		cmd.Dir = dir
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	feeds := func() []string {
		public := s.path("build/podcasts/production/public")
		return []string{readFile(t, filepath.Join(public, exampleFeed)), readFile(t, filepath.Join(public, fieldFeed))}
	}
	if out, err := run(s.dir); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	want := feeds()

	// Only the override is valid.
	chapters, text := s.read("media/chapters/parts.json"), s.read("media/texts/dawn.srt")
	s.write("media/chapters/parts.json", "{")
	s.write("media/texts/dawn.srt", "broken")
	relative, err := filepath.Rel(elsewhere, s.dir)
	if err != nil {
		t.Fatal(err)
	}
	if out, err := run(elsewhere, "--site", relative, "--media-root", "override"); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	equal(t, "feeds from another directory", feeds(), want)

	// Only the configured root is valid.
	s.write("media/chapters/parts.json", chapters)
	s.write("media/texts/dawn.srt", text)
	if err := os.WriteFile(filepath.Join(override, "chapters", "parts.json"), []byte("{"), 0o644); err != nil {
		t.Fatal(err)
	}
	out, err := run(elsewhere, "--site", relative, "--media-root", "override")
	if err == nil || !strings.Contains(out, `file "chapters/parts.json": is not valid JSON`) {
		t.Errorf("a broken override: %v\n%s", err, out)
	}
}

func TestBrokenTracksFailTheBuild(t *testing.T) {
	t.Parallel()
	const secret = "SYNTHETIC-SECRET-TEXT"
	good := map[string]string{
		"c.json": `{"version": "1.2.0", "chapters": [{"startTime": 0, "title": "A"}]}`,
		"s.srt":  "1\n00:00:00,000 --> 00:00:01,000\nA\n",
		"v.vtt":  "WEBVTT\n\n00:00.000 --> 00:01.000\nA\n",
		"j.json": `{"version": "1.0.0", "segments": [{"startTime": 0, "endTime": 1, "body": "A"}]}`,
		"h.html": "<p>A</p>\n",
	}
	const owner = `episode "dawn" of show "field-notes": `
	at := func(field, name, rest string) string { return owner + field + `: file "t/` + name + `": ` + rest }
	const missing = "\x00" // removes the file
	// The inventory finds a missing file first and names the page instead.
	gone := func(field, name string) string {
		return `content file field-notes/episodes/dawn.md (en): ` + field + `: file "t/` + name + `" does not exist`
	}
	cases := map[string]struct {
		name, body string
		want       []string
	}{
		"chapters JSON": {"c.json", `{"version": "1.2.0", "chapters": [` + secret,
			[]string{at("podcast.chapters", "c.json", "is not valid JSON (line 1, column")}},
		"chapter order": {"c.json", `{"version": "1.2.0", "chapters": [{"startTime": 5, "title": "` + secret + `"}, {"startTime": 1, "title": "` + secret + `"}]}`,
			[]string{at("podcast.chapters", "c.json", "chapter 2: starts at 00:00:01.000, before the chapter above it")}},
		"chapter address": {"c.json", `{"version": "1.2.0", "chapters": [{"startTime": 0, "url": "` + secret + `"}]}`,
			[]string{at("podcast.chapters", "c.json", "chapter 1: url ")}},
		"chapter keys": {"c.json", `{"version": "1.2.0", "chapters": [{"startTime": 0, "url": "` + secret + `", "url": ""}]}`,
			[]string{at("podcast.chapters", "c.json", "line 1, column "), "already in the same object"}},
		"SRT timing": {"s.srt", "1\n00:00:00.000 --> 00:00:01,000\n" + secret + "\n",
			[]string{at("podcast.transcripts[0]", "s.srt", "cue 1 (line 1): write a comma")}},
		"SRT reversed": {"s.srt", "1\n00:00:00,000 --> 00:00:01,000\nA\n\n2\n00:00:03,000 --> 00:00:02,000\n" + secret + "\n",
			[]string{at("podcast.transcripts[0]", "s.srt", "cue 2 (line 5): ends at 00:00:02.000, before its start")}},
		"SRT encoding": {"s.srt", "1\n00:00:00,000 --> 00:00:01,000\n" + secret + "\xff\n",
			[]string{at("podcast.transcripts[0]", "s.srt", "line 3 is not valid UTF-8")}},
		"VTT header": {"v.vtt", secret + "\n",
			[]string{at("podcast.transcripts[1]", "v.vtt", "")}},
		"VTT order": {"v.vtt", "WEBVTT\n\n00:05.000 --> 00:06.000\nA\n\n00:01.000 --> 00:02.000\n" + secret + "\n",
			[]string{at("podcast.transcripts[1]", "v.vtt", "cue 2 (line 6): starts at 00:00:01.000")}},
		"JSON segment": {"j.json", `{"version": "1.0.0", "segments": [{"startTime": 0, "body": "A"}, {"startTime": 1, "speaker": "` + secret + `"}]}`,
			[]string{at("podcast.transcripts[2]", "j.json", "segment 2: ")}},
		"JSON mark": {"j.json", "\ufeff" + secret,
			[]string{at("podcast.transcripts[2]", "j.json", ""), "byte order mark"}},
		"missing chapters": {"c.json", missing, []string{gone("podcast.chapters", "c.json")}},
		"missing SRT":      {"s.srt", missing, []string{gone("podcast.transcripts[0]", "s.srt")}},
		"missing VTT":      {"v.vtt", missing, []string{gone("podcast.transcripts[1]", "v.vtt")}},
		"missing JSON":     {"j.json", missing, []string{gone("podcast.transcripts[2]", "j.json")}},
		"missing HTML":     {"h.html", missing, []string{gone("podcast.transcripts[3]", "h.html")}},
	}
	for mode, setting := range map[string]string{"local": "", "s3": ", mode: s3"} {
		t.Run(mode, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			for name, body := range good {
				s.write("media/t/"+name, body)
			}
			transcript := func(name, language string) string {
				return "    - {source: t/" + name + ", language: " + language + setting + "}\n"
			}
			s.replace(dawnFile, "    - source: texts/dawn.srt\n      language: en\n",
				transcript("s.srt", "en")+transcript("v.vtt", "de")+transcript("j.json", "fr")+transcript("h.html", "ru"))
			s.replace(dawnFile, "  transcripts:", "  chapters: {source: t/c.json"+setting+"}\n  transcripts:")
			public := s.build()
			before := tree(t, public)
			for name, tc := range cases {
				if tc.body == missing {
					if err := os.Remove(s.path("media/t/" + tc.name)); err != nil {
						t.Fatal(err)
					}
				} else {
					s.write("media/t/"+tc.name, tc.body)
				}
				_, err := Build(s.options())
				wantError(t, name, err, tc.want...)
				if err != nil && (strings.Contains(err.Error(), secret) || strings.Contains(err.Error(), s.dir)) {
					t.Errorf("%s: the error repeats private text:\n%v", name, err)
				}
				sameTree(t, name+": previous site", before, tree(t, public))
				s.noRuns("production")
				s.write("media/t/"+tc.name, good[tc.name])
			}
			s.build()
		})
	}
}

func TestSharedChaptersAndDurations(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("media/t/long.json", `{"version": "1.2.0", "chapters": [{"startTime": 0}, {"startTime": 50}]}`)
	s.sharedAsset("two-lengths", "t/long.json", "")
	s.show("sh", "")
	for id, extra := range map[string]string{"long": "  duration: 100\n", "short": "  duration: 10\n", "unknown": ""} {
		s.episodePage("content/en/sh/"+id+".md", id, "2024-01-01T00:00:00Z", extra+"  chapters: {ref: two-lengths}\n", "")
	}
	_, err := Build(s.options())
	wantError(t, "shared chapters", err, `episode "short" of show "sh": podcast.chapters: file "t/long.json": chapter 2: the start 00:00:50.000 is after the end of the episode (00:00:10.000)`)
	for _, other := range []string{`episode "long"`, `episode "unknown"`} {
		if err != nil && strings.Contains(err.Error(), other) {
			t.Errorf("%s is reported:\n%v", other, err)
		}
	}
	s.replace("content/en/sh/short.md", "  duration: 10\n", "")
	s.build()
}

func TestBrokenTracksOfHiddenEpisodes(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("media/t/broken.json", "{")
	s.write("media/t/broken.srt", "broken")
	s.replace(unreleasedFile, "  audio:\n", "  chapters: t/broken.json\n  audio:\n")
	s.replace("content/en/@example-show/episodes/scheduled.md", "  audio:\n",
		"  transcripts: [{source: t/broken.srt, language: en}]\n  audio:\n")
	before := tree(t, s.ownBuild(ownClock, false))

	o := s.options()
	o.Clock, o.Preview = ownClock, true
	_, err := Build(o)
	wantError(t, "preview", err,
		`episode "unreleased" of show "example-show": podcast.chapters: file "t/broken.json"`,
		`episode "scheduled" of show "example-show": podcast.transcripts[0]: file "t/broken.srt"`)
	sameTree(t, "production after a failed preview", before, tree(t, s.path("build/podcasts/production/public")))

	s.write("media/t/broken.json", `{"version": "1.2.0", "chapters": []}`)
	s.write("media/t/broken.srt", "1\n00:00:00,000 --> 00:00:01,000\nMended.\n")
	s.ownBuild(ownClock, true)
	sameTree(t, "production after a preview", before, tree(t, s.path("build/podcasts/production/public")))
}

func TestVerifyFindsChangedTracks(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.replace(pilotFile, "chapters: chapters/pilot.json", "chapters: {source: chapters/pilot.json, mode: s3}")
	built := tree(t, s.ownBuild(ownClock, false))
	sameTree(t, "unchanged rebuild", built, tree(t, s.ownBuild(ownClock, false)))

	o := s.options()
	o.Clock = ownClock
	if err := Prepare(o); err != nil {
		t.Fatal(err)
	}
	if out, err := s.ownHugo(); err != nil {
		t.Fatalf("hugo: %v\n%s", err, out)
	}
	public := s.path("public")
	if err := CopyMedia(o, public); err != nil {
		t.Fatal(err)
	}
	if err := Verify(o, public); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"chapters/parts.json" /* local */, "chapters/pilot.json" /* s3 */} {
		body := s.read("media/" + name)
		s.write("media/"+name, body+" ")
		wantError(t, name, Verify(o, public), `media file "`+name+`" has changed since`)
		s.write("media/"+name, body)
	}
	feed := s.read("public/" + exampleFeed)
	for what, change := range map[string][2]string{
		"other relation": {` rel="captions"`, ""},
		"other chapters": {"chapters/parts.json", "chapters/other.json"},
	} {
		changed := strings.Replace(feed, change[0], change[1], 1)
		if changed == feed {
			t.Fatalf("the feed does not contain %q", change[0])
		}
		s.write("public/"+exampleFeed, changed)
		wantError(t, what, Verify(o, public), exampleFeed)
	}
}

func TestLanguageTagsDifferingInCase(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("media/t/other.srt", "1\n00:00:00,000 --> 00:00:01,000\nOther.\n")
	s.replace(dawnFile, "      language: en\n", "      language: en-GB\n    - {source: t/other.srt, language: en-gb}\n")
	s.fail("dawn.md", "podcast.transcripts[1]", `there is already a transcript with language "en-gb" and format "srt"`)
}

// TestTracksWithoutHTTPS builds a site whose own files the namespace may not name.
func TestTracksWithoutHTTPS(t *testing.T) {
	t.Parallel()
	const base = "http://site.example.org/radio/"
	s := newSite(t)
	o := s.options()
	o.BaseURL = base
	public, err := Build(o)
	if err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	for feed, guids := range map[string][]string{
		exampleFeed: {"example-show-0002", "https://site.example.org/radio/@example-show/episodes/pilot/"},
		fieldFeed:   {"http://old.example.net/?p=12"},
	} {
		for _, guid := range guids {
			equal(t, guid, trackElements(t, public, feed, guid), []string(nil))
		}
	}
	for _, want := range []string{
		`podcast.chapters: does not use https, which the podcast namespace requires, so podcast:chapters leaves it out`,
		`podcast.transcripts[0]: does not use https, which the podcast namespace requires, so podcast:transcript leaves it out`,
		`podcast.transcripts[1]: does not use https`,
	} {
		if !strings.Contains(s.log.String(), want) {
			t.Errorf("no warning %q:\n%s", want, &s.log)
		}
	}
	pilot := page(t, public, "@example-show/episodes/getting-started")
	// What a player needs besides the link.
	for _, want := range []string{
		`<li data-podcast-transcript="en" data-podcast-format="srt" data-podcast-rel="captions">`,
		`<li data-podcast-transcript="ru" data-podcast-format="srt">`,
	} {
		if !strings.Contains(pilot, want) {
			t.Errorf("the page lacks %s", want)
		}
	}
	for _, name := range []string{"chapters/pilot.json", "texts/pilot.en.srt", "texts/pilot.ru.srt"} {
		if !strings.Contains(pilot, `href="`+base+name+`"`) {
			t.Errorf("the page does not link %s", name)
		}
	}
}

// TestMigratedLongEpisode has the size of a real migration: almost four hours,
// 110 chapters and 3311 cues. All text is invented.
func TestMigratedLongEpisode(t *testing.T) {
	t.Parallel()
	var chapters strings.Builder
	chapters.WriteString("{\"version\": \"1.2.0\", \"chapters\": [\n")
	for i := range 110 {
		start := fmt.Sprint(i * 130)
		if i == 2 {
			start = "211.3"
		}
		if i > 0 {
			chapters.WriteString(",\n")
		}
		fmt.Fprintf(&chapters, `  {"startTime": %s, "title": "Invented part %d"}`, start, i+1)
	}
	chapters.WriteString("\n]}\n")

	// A cue starts every 4.32 seconds and takes five lines.
	clock := func(ms int) string {
		return fmt.Sprintf("%02d:%02d:%02d,%03d", ms/3_600_000, ms/60_000%60, ms/1000%60, ms%1000)
	}
	srt := strings.Builder{}
	srt.WriteString("\ufeff")
	for i := 1; i <= 3311; i++ {
		start := (i - 1) * 4320
		end := start + 4000
		switch i {
		case 3200:
			end = start
		case 3311:
			end = 14_309_000
		}
		fmt.Fprintf(&srt, "%d\r\n%s --> %s\r\nInvented line %d,\r\nand one more.\r\n\r\n", i, clock(start), clock(end), i)
	}

	s := copySite(t, "exampleLocalSite")
	s.write("media/chapters/pilot.json", chapters.String())
	s.write("media/texts/long.srt", srt.String())
	s.replace("content/show/pilot.md", "    - source: texts/pilot.vtt\n      rel: captions\n    - source: texts/pilot.json\n",
		"    - source: texts/long.srt\n      rel: captions\n  duration: 14318\n  inlineChapters: auto\n")
	public := s.build()

	feed := publishedFeed(t, public, "show/feed.xml")
	item := feed.item(t, "local-example-0001")
	equal(t, "description and content", str(item.Description), str(item.Content))
	timestamp := regexp.MustCompile(`\d\d:\d\d:\d\d `)
	for what, text := range map[string]string{"description": str(item.Description), "content": str(item.Content)} {
		equal(t, "timestamps in "+what, len(timestamp.FindAllString(text, -1)), 110)
		for _, line := range []string{
			"<p>00:00:00 Invented part 1<br>\n",
			"<br>\n00:03:31 Invented part 3<br>\n",
			"<br>\n03:56:10 Invented part 110</p>",
		} {
			if !strings.Contains(text, line) {
				t.Errorf("%s lacks %q", what, line)
			}
		}
	}
	equal(t, "tags", trackElements(t, public, "show/feed.xml", "local-example-0001"), []string{
		`chapters type="application/json+chapters" url="https://podcast.example.org/show/chapters/pilot.json"`,
		`transcript language="en" rel="captions" type="application/x-subrip" url="https://podcast.example.org/show/texts/long.srt"`,
	})

	for name, want := range map[string]string{"chapters/pilot.json": chapters.String(), "texts/long.srt": srt.String()} {
		if got := readFile(t, filepath.Join(public, filepath.FromSlash(name))); got != want {
			t.Errorf("%s was changed", name)
		}
	}
	if !strings.Contains(readFile(t, filepath.Join(public, "chapters", "pilot.json")), `"startTime": 211.3,`) {
		t.Error("the fraction of a start was lost")
	}
	if a := s.inventory("production")["episode/local-show/pilot/chapters"]; a.Mode != inventory.Local {
		t.Errorf("chapters: %+v", a)
	}

	var warnings []string
	for _, l := range strings.Split(s.log.String(), "\n") {
		if strings.HasPrefix(l, "warning:") {
			warnings = append(warnings, l)
		}
	}
	equal(t, "warnings", warnings, []string{
		`warning: episode "pilot" of show "local-show": podcast.transcripts[0]: file "texts/long.srt": cues that last no time: cue 3200 (line 15996) at 03:50:19.680; the file is published unchanged`,
	})
}
