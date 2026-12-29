package tracks_test

import (
	"reflect"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

func segments(s string) string { return `{"version": "1.0.0", "segments": [` + s + `]}` }

func TestJSONTranscript(t *testing.T) {
	t.Parallel()
	cues, warnings, problems := tracks.ParseTranscript("json", []byte(segments(
		`{"startTime": 0.5, "endTime": 0.75, "body": "a", "speaker": "b"},
		 {"startTime": 211.3, "endTime": null, "body": "", "speaker": null, "words": []}`)))
	says(t, warnings)
	says(t, problems)
	want := []tracks.Cue{{Start: 0.5, End: seconds(0.75)}, {Start: 211.3}}
	if !reflect.DeepEqual(cues, want) {
		t.Errorf("cues = %+v", cues)
	}
}

func TestJSONTranscriptMessages(t *testing.T) {
	t.Parallel()
	const good = `{"startTime": 1, "endTime": 2, "body": "x"}`
	const still = `{"startTime": 1, "endTime": 1, "body": "x"}`
	checkTranscripts(t, "json", map[string]transcriptCase{
		"BOM":           {in: "\ufeff" + segments(good), errors: []string{"byte order mark"}},
		"syntax":        {in: segments(secret), errors: []string{"is not valid JSON (line 1, column 35)"}},
		"trailing data": {in: segments(good) + " 1", errors: []string{"is not valid JSON"}},
		"version":       {in: `{"version": "2", "segments": [` + good + `]}`, errors: []string{"not supported"}},
		"no version":    {in: `{"segments": [` + good + `]}`, errors: []string{`version is missing; add it as a string, such as "1.0.0"`}},
		"chapters":      {in: chapterList(`{"startTime": 0}`), errors: []string{"segments is missing"}},
		"empty":         {in: segments(""), errors: []string{"has no segments"}},
		"not object":    {in: segments(`"` + secret + `"`), errors: []string{"segment 1: must be an object"}},
		"missing": {in: segments(`{"Body": "x", "starttime": 1}`),
			errors: []string{"segment 1: startTime is missing", "segment 1: body is missing"}},
		"types": {in: segments(`{"startTime": "1", "endTime": -1, "body": 1, "speaker": ["` + secret + `"]}`),
			errors: []string{"startTime must be a number", "endTime must not be negative", "body must be a string", "speaker must be a string"}},
		"huge":     {in: segments(`{"startTime": 1e999, "body": "x"}`), errors: []string{"segment 1: startTime is too large"}},
		"reversed": {in: segments(`{"startTime": 2, "endTime": 1, "body": "x"}`), errors: []string{"segment 1: ends at 00:00:01.000"}},
		"descending": {in: segments(`{"startTime": 5, "body": "x"},` + good),
			warnings: []string{"segments that start before the one above them: segment 2 at 00:00:01.000"}},
		"zero then error": {in: segments(still + `, {"startTime": 2}`),
			warnings: []string{"segments that last no time: segment 1 at 00:00:01.000"},
			errors:   []string{"segment 2: body is missing"}},
		"nothing lasts":    {in: segments(still), errors: []string{"no segment lasts any time"}},
		"end not stated":   {in: segments(still + `, {"startTime": 2, "body": "x"}`), warnings: []string{"segment 1 at"}},
		"overlapping pair": {in: segments(good + "," + good)},
		"repeated body": {in: segments(`{"startTime": 1, "body": "` + secret + `", "body": "x"}`),
			errors: []string{"this key is already in the same object"}},
		"repeated root": {in: `{"version": "1.0.0", "segments": [], "segments": [` + good + `]}`,
			errors: []string{"line 1, column 38: this key is already"}},
	})
}

func FuzzJSONTranscript(f *testing.F) {
	fuzzTranscript(f, "json",
		segments(`{"startTime": 0.5, "endTime": 0.5, "body": "a"}, {"startTime": 1e999}`),
		"\ufeff{}", `{"version": "1", "segments": null}`, `{"a": [[[[`,
		`{"a": [{"b": 1, "b": []}], "a": 0}`)
}
