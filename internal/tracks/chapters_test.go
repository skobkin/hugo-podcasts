package tracks_test

import (
	"reflect"
	"slices"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

// secret stands for the private values of a file: no message may repeat it.
const secret = "s3cr3t-v4lue"

func seconds(t float64) *float64 { return &t }

// says reports whether the messages are as many as the wanted parts and each
// contains its part, and that none repeats the secret.
func says(t *testing.T, got []string, want ...string) {
	t.Helper()
	ok := len(got) == len(want)
	for i := 0; ok && i < len(got); i++ {
		ok = strings.Contains(got[i], want[i])
	}
	if !ok {
		t.Errorf("messages:\n%q\nwant parts:\n%q", got, want)
	}
	for _, m := range got {
		if strings.Contains(m, secret) {
			t.Errorf("a message repeats a value: %q", m)
		}
	}
}

func chapterList(chapters string) string {
	return `{"version": "1.2.0", "chapters": [` + chapters + `]}`
}

func TestParseChapters(t *testing.T) {
	t.Parallel()
	got, problems := tracks.ParseChapters([]byte(`{
		"version": "1.2.0", "author": "A", "title": "T", "podcastName": "P",
		"description": "D", "fileName": "f.mp3", "waypoints": true, "extra": [1],
		"chapters": [
			{"startTime": 12.5},
			{"startTime": 211.3, "title": "Second", "endTime": 300.25, "toc": true,
			 "img": "https://example.org/a.jpg", "url": "http://example.org/page", "other": {}},
			{"startTime": 211.3, "title": " ", "toc": false, "img": "", "url": "",
			 "location": {"name": "Tower", "geo": "geo:48.8,2.2", "osm": "R1"}},
			{"startTime": 100000, "title": null, "endTime": null, "toc": null, "location": null}
		]}`))
	says(t, problems)
	want := []tracks.Chapter{
		{Start: 12.5},
		{Start: 211.3, End: seconds(300.25), Title: "Second"},
		{Start: 211.3, Title: " ", Hidden: true},
		{Start: 100000},
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("chapters = %+v", got)
	}
	got, problems = tracks.ParseChapters([]byte(`{"version": "1", "chapters": []}`))
	says(t, problems)
	if len(got) != 0 {
		t.Errorf("chapters = %+v", got)
	}
}

func TestParseChaptersProblems(t *testing.T) {
	t.Parallel()
	for name, test := range map[string]struct {
		in   string
		want []string
	}{
		"empty file":      {``, []string{"is not valid JSON (line 1, column 1)"}},
		"syntax":          {"{\n \"version\": " + secret + "}", []string{"is not valid JSON (line 2, column 13)"}},
		"truncated":       {`{"version": "1"`, []string{"is not valid JSON (line 1, column "}},
		"trailing data":   {chapterList("") + "\n{}", []string{"is not valid JSON (line 2, column 1)"}},
		"BOM":             {"\ufeff" + chapterList(""), []string{"byte order mark"}},
		"not UTF-8":       {"{\r\n\"a\": \"\xff\"}", []string{"line 2 is not valid UTF-8"}},
		"array root":      {`[]`, []string{"must be a JSON object"}},
		"null root":       {`null`, []string{"must be a JSON object"}},
		"leading zero":    {`{"version": "01.2.0", "chapters": []}`, []string{`version must be a string such as "1.2.0"`}},
		"no version":      {`{"chapters": []}`, []string{"version is missing"}},
		"null version":    {`{"version": null, "chapters": []}`, []string{"version is missing"}},
		"number version":  {`{"version": 1.2, "chapters": []}`, []string{"version must be a string"}},
		"odd version":     {`{"version": "` + secret + `", "chapters": []}`, []string{"version must be a string"}},
		"four parts":      {`{"version": "1.2.0.1", "chapters": []}`, []string{"version must be a string"}},
		"unknown version": {`{"version": "2.0", "chapters": []}`, []string{"not supported"}},
		"no chapters":     {`{"version": "1.2.0"}`, []string{"chapters is missing"}},
		"wrong case root": {`{"version": "1.2.0", "Chapters": []}`, []string{"chapters is missing"}},
		"transcript":      {`{"version": "1.0.0", "segments": [{"startTime": 0, "body": "x"}]}`, []string{"chapters is missing"}},
		"chapters object": {`{"version": "1", "chapters": {}}`, []string{"chapters must be an array"}},
		"metadata types": {`{"version": "1", "title": 1, "waypoints": "yes", "chapters": []}`,
			[]string{"title must be a string", "waypoints must be true or false"}},
		"not an object":    {chapterList(`1, null`), []string{"chapter 1: must be an object", "chapter 2: must be an object"}},
		"no start":         {chapterList(`{}`), []string{"chapter 1: startTime is missing"}},
		"wrong case":       {chapterList(`{"StartTime": 1}`), []string{"chapter 1: startTime is missing"}},
		"null start":       {chapterList(`{"startTime": null}`), []string{"chapter 1: startTime is missing"}},
		"string start":     {chapterList(`{"startTime": "` + secret + `"}`), []string{"chapter 1: startTime must be a number"}},
		"boolean start":    {chapterList(`{"startTime": true}`), []string{"chapter 1: startTime must be a number"}},
		"negative":         {chapterList(`{"startTime": -1}`), []string{"chapter 1: startTime must not be negative"}},
		"huge":             {chapterList(`{"startTime": 1e999}`), []string{"chapter 1: startTime is too large"}},
		"implausible":      {chapterList(`{"startTime": 1000000001}`), []string{"chapter 1: startTime is too large"}},
		"huge end":         {chapterList(`{"startTime": 0, "endTime": 1e999}`), []string{"chapter 1: endTime is too large"}},
		"descending":       {chapterList(`{"startTime": 10}, {"startTime": 9.5}`), []string{"chapter 2: starts at 00:00:09.500, before"}},
		"end equals start": {chapterList(`{"startTime": 5, "endTime": 5}`), []string{"chapter 1: endTime 00:00:05.000 must be later"}},
		"end before start": {chapterList(`{"startTime": 5, "endTime": 4}`), []string{"chapter 1: endTime 00:00:04.000 must be later"}},
		"end type":         {chapterList(`{"startTime": 5, "endTime": "6"}`), []string{"chapter 1: endTime must be a number"}},
		"title type":       {chapterList(`{"startTime": 0, "title": ["` + secret + `"]}`), []string{"chapter 1: title must be a string"}},
		"title character":  {chapterList(`{"startTime": 0, "title": "` + secret + `\u0001"}`), []string{"chapter 1: title contains the character U+0001"}},
		"toc type":         {chapterList(`{"startTime": 0, "toc": "false"}`), []string{"chapter 1: toc must be true or false"}},
		"url": {chapterList(`{"startTime": 0, "url": "` + secret + `", "img": "//example.org/` + secret + `"}`),
			[]string{"chapter 1: img must be an absolute", "chapter 1: url must be an absolute"}},
		"signed img": {chapterList(`{"startTime": 0, "img": "https://example.org/a?sig=` + secret + `"}`), []string{"chapter 1: img looks like a signed"}},
		"url scheme": {chapterList(`{"startTime": 0, "url": "JavaScript:` + secret + `", "img": "data:image/png,` + secret + `"}`),
			[]string{"chapter 1: img has a scheme that is not allowed", "chapter 1: url has a scheme that is not allowed"}},
		"url secrets": {chapterList(`{"startTime": 0, "url": "https://a:` + secret + `@example.org/", "img": "https://example.org/?sig=` + secret + `"}`),
			[]string{"chapter 1: img looks like a signed", "chapter 1: url must not contain a user name"}},
		"url spaces and escapes": {chapterList(`{"startTime": 0, "img": "https://example.org/` + secret + ` ", "url": "https://example.org/?q=` + secret + `%"}`),
			[]string{"chapter 1: img must not start or end with a space", "chapter 1: url has a % that does not start a valid escape"}},
		"url type": {chapterList(`{"startTime": 0, "url": 1}`), []string{"chapter 1: url must be a string"}},
		"location": {chapterList(`{"startTime": 0, "location": "` + secret + `"}`), []string{"chapter 1: location must be an object"}},
		"location fields": {chapterList(`{"startTime": 0, "location": {"Name": "x", "geo": ""}}`),
			[]string{"chapter 1: location.name must be a non-empty string", "chapter 1: location.geo must be a non-empty string"}},
		"repeated metadata": {`{"version": "1", "title": "a", "title": "b", "chapters": []}`, []string{"line 1, column 32: this key is already in the same object"}},
		"repeated address": {chapterList(`{"startTime": 0, "url": "https://example.org/?sig=` + secret + `", "url": ""}`),
			[]string{"this key is already in the same object; remove one of the two"}},
		"escaped key": {chapterList(`{"startTime": 0, "url": "` + secret + `", "\u0075rl": ""}`), []string{"this key is already"}},
		"repeated in location": {chapterList(`{"startTime": 0, "location": {"name": "n", "geo": "g", "geo": "g"}}`),
			[]string{"this key is already"}},
		"repeated deep in an unknown field": {`{"version": "1", "x": [1, {"y": [{"z": 1e999, "z": {}}]}], "chapters": []}`,
			[]string{"this key is already"}},
		"repeated secret key": {`{"version": "1", "` + secret + `": [], "` + secret + `": 1, "chapters": []}`,
			[]string{"this key is already"}},
		"two repeated keys": {"{\"version\": \"1\", \"chapters\": [],\n \"é€\": {\"a\": 1, \"a\": 2},\n \"é€\": 0}",
			[]string{"line 2, column 17: this key", "line 3, column 2: this key"}},
	} {
		t.Run(name, func(t *testing.T) {
			got, problems := tracks.ParseChapters([]byte(test.in))
			says(t, problems, test.want...)
			if got != nil {
				t.Errorf("chapters = %+v, want none", got)
			}
		})
	}
}

func TestMessageLimit(t *testing.T) {
	t.Parallel()
	in := chapterList(strings.Repeat("{},", 11) + "{}")
	_, problems := tracks.ParseChapters([]byte(in))
	if len(problems) != 11 || problems[9] != "chapter 10: startTime is missing; add the start in seconds" || problems[10] != "and 2 more problems" {
		t.Errorf("problems = %q", problems)
	}
	_, problems = tracks.ParseChapters([]byte(chapterList(strings.Repeat("{},", 10) + "{}")))
	if len(problems) != 11 || problems[10] != "and 1 more problem" {
		t.Errorf("problems = %q", problems)
	}
}

func TestChapterAddresses(t *testing.T) {
	t.Parallel()
	_, problems := tracks.ParseChapters([]byte(chapterList(
		`{"startTime": 0, "url": "https://example.org/страница?a=б c", "img": "https://example.org/рис.png"}, {"startTime": 1, "url": "mailto:a@example.org"}`)))
	says(t, problems)
}

func TestKeysThatOnlyLookRepeated(t *testing.T) {
	t.Parallel()
	_, problems := tracks.ParseChapters([]byte(`{"version": "1", "url": "url", "URL": [{"a": "a", "b": "a"}, {"a": {"a": 1}}, "a", "a"],
		"chapters": [{"startTime": 0, "url": "", "Url": ""}, {"startTime": 1, "url": ""}]}`))
	says(t, problems)
}

// The limit holds for repeated keys too.
func TestManyRepeatedKeys(t *testing.T) {
	t.Parallel()
	_, problems := tracks.ParseChapters([]byte(`{"a": 0` + strings.Repeat(`, "a": 0`, 12) + `}`))
	if len(problems) != 11 || problems[10] != "and 2 more problems" {
		t.Errorf("problems = %q", problems)
	}
}

func TestChaptersBeyond(t *testing.T) {
	t.Parallel()
	chapters := []tracks.Chapter{
		{Start: 0, End: seconds(30)}, // a gap at the end is fine
		{Start: 101},
		{Start: 50, End: seconds(101)},
	}
	says(t, tracks.ChaptersBeyond(chapters, 100))
	says(t, tracks.ChaptersBeyond([]tracks.Chapter{{Start: 101.001}, {Start: 1, End: seconds(14400.5)}, {Start: 999999999}}, 100),
		"chapter 1: the start 00:01:41.001 is after the end of the episode (00:01:40.000)",
		"chapter 2: the end 04:00:00.500",
		"chapter 3: the start 277777:46:39.000")
	if got := tracks.ChaptersBeyond(slices.Repeat([]tracks.Chapter{{Start: 9}}, 13), 1); len(got) != 11 || got[10] != "and 3 more problems" {
		t.Errorf("problems = %q", got)
	}
}

func FuzzParseChapters(f *testing.F) {
	f.Add([]byte(chapterList(`{"startTime": 211.3, "endTime": 300, "title": "a", "toc": false, "url": "https://example.org/", "location": {"name": "n", "geo": "geo:1,2"}}`)))
	f.Add([]byte(chapterList(`{"startTime": 1e999}, {"StartTime": -0}, null, 1`)))
	f.Add([]byte("\ufeff{}"))
	f.Add([]byte(`{"a": [{"b": 1e999, "\u0062": {}}], "a": "a"}`))
	f.Add([]byte("{\"version\": \"1\", \"chapters\": [] } x"))
	f.Fuzz(func(t *testing.T, b []byte) {
		chapters, problems := tracks.ParseChapters(b)
		if len(problems) > 11 || len(problems) > 0 && chapters != nil {
			t.Fatalf("chapters %v, problems %q", chapters, problems)
		}
		tracks.ChaptersBeyond(chapters, 1)
	})
}
