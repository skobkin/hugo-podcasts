package tracks_test

import (
	"reflect"
	"strconv"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

type transcriptCase struct {
	in               string
	warnings, errors []string
}

func checkTranscripts(t *testing.T, format string, cases map[string]transcriptCase) {
	t.Helper()
	for name, test := range cases {
		t.Run(name, func(t *testing.T) {
			cues, warnings, problems := tracks.ParseTranscript(format, []byte(test.in))
			says(t, warnings, test.warnings...)
			says(t, problems, test.errors...)
			if len(problems) > 0 && cues != nil {
				t.Errorf("cues = %+v, want none", cues)
			}
		})
	}
}

// srt is one cue of an SRT file, with the blank line after it.
func srt(n int, timing string) string {
	return strconv.Itoa(n) + "\n" + timing + "\n" + secret + "\n\n"
}

func TestSRT(t *testing.T) {
	t.Parallel()
	in := "\ufeff1\r\n00:00:00,000 --> 00:00:02,760\r\nFirst --> line\r\nsecond line\r\n\r\n\r\n" +
		"7\r\n  10:00:00,001-->100:59:59,999 X1:1 X2:-2 Y1:3 Y2:4  \r\n \t\r\n" +
		"3\r100:59:59,999 --> 101:00:00,000\r"
	cues, warnings, problems := tracks.ParseTranscript("srt", []byte(in))
	says(t, warnings)
	says(t, problems)
	want := []tracks.Cue{
		{Start: 0, End: seconds(2.76), Line: 1},
		{Start: 36000.001, End: seconds(363599.999), Line: 7},
		{Start: 363599.999, End: seconds(363600), Line: 10},
	}
	if !reflect.DeepEqual(cues, want) {
		t.Errorf("cues = %+v", cues)
	}
}

func TestSRTMessages(t *testing.T) {
	t.Parallel()
	const good = "00:00:01,000 --> 00:00:02,000"
	const still = "00:00:05,000 --> 00:00:05,000"
	checkTranscripts(t, "srt", map[string]transcriptCase{
		"empty":  {in: "", errors: []string{"has no cues"}},
		"WebVTT": {in: "WEBVTT\n\n00:01.000 --> 00:02.000\n" + secret, errors: []string{`line 1: this is a WebVTT file; set format to "vtt"`}},
		"numbers after a broken text": {in: srt(1, good) + secret + "\n\n" + srt(2, "00:00:05,000 --> 00:00:04,000"),
			errors: []string{"line 5: expected a cue number", "cue 2 (line 7): ends at"}},
		"not UTF": {in: "1\n" + good + "\n\xff", errors: []string{"line 3 is not valid UTF-8"}},
		"blank line inside a text": {in: "1\n" + good + "\n" + secret + "\n\n" + secret + "\n",
			errors: []string{"line 5: expected a cue number and a timing line; remove any blank line"}},
		"placeholder lines": {in: "1\n" + good + "\n\u00a0\n" + secret + "\n\u3000\n" + secret + "\n\n\u00a0\n" + srt(2, good) + "\u00a0\n"},
		"missing blank line": {in: "1\n" + good + "\n" + secret + "\n2\n" + good + "\n",
			errors: []string{"cue 1 (line 1): line 5 is a timing line inside the text; add a blank line"}},
		"missing number": {in: good + "\n" + secret, errors: []string{"cue 1 (line 1): the number line is missing"}},
		"number only":    {in: "1\n", errors: []string{"line 1: expected a cue number and a timing line"}},
		"dot":            {in: srt(1, "00:00:01.000 --> 00:00:02,000"), errors: []string{"cue 1 (line 1): write a comma"}},
		"minutes of 60":  {in: srt(1, "00:60:00,000 --> 01:00:01,000"), errors: []string{"below 60"}},
		"seconds of 60":  {in: srt(1, "00:00:01,000 --> 00:00:60,000"), errors: []string{"below 60"}},
		"huge hours":     {in: srt(1, "9999999999:00:00,000 --> 00:00:01,000"), errors: []string{"hours are too large"}},
		"bad timing":     {in: srt(1, secret+" --> "+secret), errors: []string{"cue 1 (line 1): the timing line must look like"}},
		"reversed": {in: srt(1, "00:00:02,000 --> 00:00:01,000"),
			errors: []string{"cue 1 (line 1): ends at 00:00:01.000, before its start at 00:00:02.000"}},
		"overlap": {in: srt(1, "00:00:01,000 --> 00:00:09,000") + srt(2, "00:00:02,000 --> 00:00:03,000")},
		"descending": {in: srt(1, "00:00:09,000 --> 00:00:10,000") + srt(2, good) + srt(3, "00:00:00,000 --> 00:00:01,000"),
			warnings: []string{"cues that start before the one above them: cue 2 (line 5) at 00:00:01.000, cue 3 (line 9) at 00:00:00.000; the file is published unchanged"}},
		"zero duration then error": {in: srt(1, still) + srt(2, "00:00:09,000 --> 00:00:08,000"),
			warnings: []string{"cues that last no time: cue 1 (line 1) at 00:00:05.000; the file is published unchanged"},
			errors:   []string{"cue 2 (line 5): ends at"}},
		"many zero durations": {in: strings.Repeat(srt(1, still), 7) + srt(8, "00:00:05,000 --> 00:00:06,000"),
			warnings: []string{"cue 5 (line 17) at 00:00:05.000 and 2 more; the file is published unchanged"}},
		"nothing lasts": {in: srt(1, still) + srt(2, still), errors: []string{"no cue lasts any time"}},
	})
}

func TestCuesBeyond(t *testing.T) {
	t.Parallel()
	says(t, tracks.CuesBeyond([]tracks.Cue{{Start: 101, End: seconds(101), Line: 1}, {Start: 1}}, 100))
	says(t, tracks.CuesBeyond([]tracks.Cue{{Start: 1, End: seconds(101.001), Line: 4}, {Start: 200, End: seconds(201)}}, 100),
		"cue 1 (line 4): the end 00:01:41.001 is after the end of the episode (00:01:40.000)",
		"segment 2: the start 00:03:20.000")
}

func TestOtherFormats(t *testing.T) {
	t.Parallel()
	cues, warnings, problems := tracks.ParseTranscript("html", []byte("\xff"))
	if cues != nil || warnings != nil || problems != nil {
		t.Errorf("got %v, %q, %q", cues, warnings, problems)
	}
}

// fuzzTranscript checks what holds for any input.
func fuzzTranscript(f *testing.F, format string, seeds ...string) {
	for _, seed := range seeds {
		f.Add([]byte(seed))
	}
	f.Fuzz(func(t *testing.T, b []byte) {
		cues, warnings, problems := tracks.ParseTranscript(format, b)
		if len(warnings) > 11 || len(problems) > 11 || (len(problems) == 0) == (len(cues) == 0) {
			t.Fatalf("cues %v, warnings %q, problems %q", cues, warnings, problems)
		}
		tracks.CuesBeyond(cues, 1)
	})
}

func FuzzSRT(f *testing.F) {
	fuzzTranscript(f, "srt",
		"\ufeff1\r\n00:00:00,000 --> 00:00:02,760 X1:1\r\ntext\r\n\r\n",
		"1\n00:00:05,000 --> 00:00:05,000\n\n2\n00:00:01.000 --> 00:60:00,000\n00:00:01,000 -->\n\nx")
}
