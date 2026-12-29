package tracks

import (
	"errors"
	"regexp"
	"strings"
)

// The settings after the end time are not checked.
var vttTiming = regexp.MustCompile(`^[ \t]*(?:(\d{2,}):)?(\d\d):(\d\d)\.(\d{3})[ \t]+-->[ \t]+(?:(\d{2,}):)?(\d\d):(\d\d)\.(\d{3})(?:[ \t].*)?$`)

func (t *transcript) vtt(b []byte) {
	lines := textLines(b)
	if !keyword(lines[0], "WEBVTT") {
		t.problems.add("line 1: the first line must be WEBVTT")
		return
	}
	// A line with only spaces is text in WebVTT: only an empty line ends a block.
	i := 1
	for ; i < len(lines) && lines[i] != ""; i++ {
		if strings.Contains(lines[i], "-->") {
			t.problems.add("line %d: add a blank line between the header and the first cue", i+1)
			break
		}
	}
	for i < len(lines) && lines[i] != "" {
		i++
	}
	n := 0
	for ; i < len(lines); i++ {
		if lines[i] == "" {
			continue
		}
		first := i
		for i+1 < len(lines) && lines[i+1] != "" {
			i++
		}
		block := lines[first : i+1]
		// Unlike NOTE, the other two stand alone on their line and come before the
		// first cue. With more text, or a timing line next, it is the identifier of a
		// cue, as it is for the parser of the standard.
		word := strings.TrimRight(block[0], " \t")
		setting := (word == "STYLE" || word == "REGION") && (len(block) < 2 || !strings.Contains(block[1], "-->"))
		if setting && n > 0 {
			t.problems.add("line %d: STYLE and REGION blocks must come before the first cue", first+1)
			continue
		}
		if keyword(block[0], "NOTE") || setting {
			for j, line := range block {
				if strings.Contains(line, "-->") {
					t.problems.add("line %d: a NOTE, STYLE or REGION block must not contain -->; add a blank line before the cue", first+j+1)
					break
				}
			}
			continue
		}
		at := 0
		if !strings.Contains(block[0], "-->") {
			at = 1 // after the identifier
		}
		if at >= len(block) || !strings.Contains(block[at], "-->") {
			t.problems.add("line %d: expected a cue with a timing line; remove any blank line inside the text of a cue", first+1)
			continue
		}
		n++
		pos := position(t.noun, n, first+1)
		start, end, err := vttTimes(block[at])
		if err != nil {
			t.problems.add("%s: %v", pos, err)
			continue
		}
		t.add(n, Cue{Start: start, End: &end, Line: first + 1})
		for j, text := range block[at+1:] {
			if strings.Contains(text, "-->") {
				t.problems.add("%s: line %d contains --> inside the text; add a blank line before the next cue, or write --&gt;", pos, first+at+j+2)
				break
			}
		}
	}
}

// keyword reports whether the line is the word, alone or followed by a space or
// a tab and anything.
func keyword(line, word string) bool {
	rest, ok := strings.CutPrefix(line, word)
	return ok && (rest == "" || rest[0] == ' ' || rest[0] == '\t')
}

func vttTimes(line string) (start, end float64, err error) {
	m := vttTiming.FindStringSubmatch(line)
	if m == nil {
		return 0, 0, errors.New("the timing line must look like 00:00:01.000 --> 00:00:04.000, with a space on both sides of the arrow")
	}
	if start, err = seconds(m[1], m[2], m[3], m[4]); err != nil {
		return 0, 0, err
	}
	end, err = seconds(m[5], m[6], m[7], m[8])
	return start, end, err
}
