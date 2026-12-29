package tracks_test

import (
	"reflect"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

func TestVTT(t *testing.T) {
	t.Parallel()
	in := "\ufeffWEBVTT - a title\r\nKind: captions\r\n\r\nNOTE\r\nanything\r\n\r\nNOTE one line\r\n\r\n" +
		"STYLE\r\n::cue { color: red }\r\n\r\nREGION\r\nid:a\r\n\r\n" +
		"intro\r\n00:01.500 --> 00:02.000 align:start position:0%\r\n<v A>Text\r\n \r\nmore\r\n\r\n\r\n" +
		"100:00:00.000 --> 100:00:00.001\r\nx\r\n"
	cues, warnings, problems := tracks.ParseTranscript("vtt", []byte(in))
	says(t, warnings)
	says(t, problems)
	want := []tracks.Cue{
		{Start: 1.5, End: seconds(2), Line: 15},
		{Start: 360000, End: seconds(360000.001), Line: 22},
	}
	if !reflect.DeepEqual(cues, want) {
		t.Errorf("cues = %+v", cues)
	}
}

func TestVTTMessages(t *testing.T) {
	t.Parallel()
	const cue = "00:01.000 --> 00:02.000\n"
	for _, header := range []string{"WEBVTT", "WEBVTT text", "WEBVTT\ttext", "\ufeffWEBVTT"} {
		_, _, problems := tracks.ParseTranscript("vtt", []byte(header+"\n\n"+cue))
		says(t, problems)
	}
	checkTranscripts(t, "vtt", map[string]transcriptCase{
		"empty":                           {in: "", errors: []string{"line 1: the first line must be WEBVTT"}},
		"no space":                        {in: "WEBVTTx\n\n" + cue, errors: []string{"first line must be WEBVTT"}},
		"lower case":                      {in: "webvtt\n\n" + cue, errors: []string{"first line must be WEBVTT"}},
		"no cues":                         {in: "WEBVTT\n\nNOTE x\n", errors: []string{"has no cues"}},
		"cue in header":                   {in: "WEBVTT\n" + cue + "\n" + cue, errors: []string{"line 2: add a blank line"}},
		"arrow in NOTE":                   {in: "WEBVTT\n\nNOTE\n" + cue + "\n" + cue, errors: []string{"line 4: a NOTE, STYLE or REGION block"}},
		"arrow in STYLE":                  {in: "WEBVTT\n\nSTYLE \t\na\n--> x\n\n" + cue, errors: []string{"line 5: a NOTE"}},
		"identifiers":                     {in: "WEBVTT\n\nREGION 2\n" + cue + "x\n\nSTYLE guide\n" + cue + "x\n"},
		"STYLE and REGION as identifiers": {in: "WEBVTT\n\n" + cue + "a\n\nSTYLE\n" + cue + "b\n\nREGION \t\n" + cue + "c\n"},
		"identifier of the first cue":     {in: "WEBVTT\n\nSTYLE\n" + cue + "a\n"},
		"STYLE and REGION blocks":         {in: "WEBVTT\n\nSTYLE\n::cue {}\n\nREGION\nid:a\n\nSTYLE\n\n" + cue},
		"zero duration STYLE": {in: "WEBVTT\n\nSTYLE\n00:01.000 --> 00:01.000\n\n" + cue,
			warnings: []string{"cue 1 (line 3) at 00:00:01.000"}},
		"STYLE after a cue": {in: "WEBVTT\n\n" + cue + "a\n\nSTYLE\n" + secret + "\n",
			errors: []string{"line 6: STYLE and REGION blocks must come before the first cue"}},
		"REGION after a cue": {in: "WEBVTT\n\n" + cue + "a\n\nREGION\nid:" + secret + "\n",
			errors: []string{"line 6: STYLE and REGION blocks must come before the first cue"}},
		"tabs around the arrow": {in: "WEBVTT\n\n \t00:01.000\t-->\t \t00:02.000\tline:0\n"},
		"no space before the arrow": {in: "WEBVTT\n\n00:01.000--> 00:02.000\n",
			errors: []string{"with a space on both sides of the arrow"}},
		"no space after the arrow": {in: "WEBVTT\n\n00:01.000 -->00:02.000\n",
			errors: []string{"with a space on both sides of the arrow"}},
		"no space around the arrow": {in: "WEBVTT\n\n" + secret + "\n00:01.000-->00:02.000\n",
			errors: []string{"with a space on both sides of the arrow"}},
		"blank line inside a text": {in: "WEBVTT\n\n" + cue + secret + "\n\n" + secret + "\n",
			errors: []string{"line 6: expected a cue with a timing line"}},
		"missing blank line": {in: "WEBVTT\n\n" + cue + secret + "\n" + cue,
			errors: []string{"cue 1 (line 3): line 5 contains -->"}},
		"comma":          {in: "WEBVTT\n\n00:01,000 --> 00:02,000\n", errors: []string{"cue 1 (line 3): the timing line must look like"}},
		"one hour digit": {in: "WEBVTT\n\n" + secret + "\n0:00:01.000 --> 00:02.000\n", errors: []string{"the timing line must look like"}},
		"minutes of 60":  {in: "WEBVTT\n\n60:00.000 --> 61:00.000\n", errors: []string{"below 60"}},
		"reversed":       {in: "WEBVTT\n\n00:02.000 --> 00:01.000\n", errors: []string{"cue 1 (line 3): ends at"}},
		"descending": {in: "WEBVTT\n\n00:05.000 --> 00:06.000\n\n" + cue,
			errors: []string{"cue 2 (line 5): starts at 00:00:01.000, before the cue above it"}},
		"overlap":       {in: "WEBVTT\n\n" + cue + "\n" + cue},
		"zero duration": {in: "WEBVTT\n\n00:01.000 --> 00:01.000\n\n" + cue, warnings: []string{"cue 1 (line 3) at 00:00:01.000"}},
	})
}

func FuzzVTT(f *testing.F) {
	fuzzTranscript(f, "vtt",
		"\ufeffWEBVTT x\n\nNOTE\n\nid\n00:01.000 --> 00:02.000 line:0\ntext\n\n01:00:00.000 --> 01:00:00.000\n",
		"WEBVTT\n00:01.000 --> 00:02.000\r\rSTYLE\n-->\n\n99999999999:00:00.000 --> 00:00.000\n",
		"WEBVTT\n\nREGION\n00:01.000-->00:02.000\n\nSTYLE\n")
}
