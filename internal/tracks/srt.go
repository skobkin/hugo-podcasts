package tracks

import (
	"errors"
	"regexp"
	"strconv"
	"strings"
)

var (
	// The separator of the milliseconds is matched loosely to name the mistake.
	srtTiming = regexp.MustCompile(`^\s*(\d+):(\d\d):(\d\d)([,.])(\d{3})\s*-->\s*(\d+):(\d\d):(\d\d)([,.])(\d{3})(?:\s+[XY][12]:-?\d+)*\s*$`)
	// srtTimingStart tells a timing line from a text that contains an arrow.
	srtTimingStart = regexp.MustCompile(`^\s*\d+:\d+:\d+[,.]\d+\s*-->`)
	cueNumber      = regexp.MustCompile(`^\s*\d+\s*$`)
)

func (t *transcript) srt(b []byte) {
	lines := textLines(b)
	// Only spaces and tabs make a line blank. A no-break or an ideographic space
	// keeps a line of the text free on purpose.
	blank := func(i int) bool { return i >= len(lines) || strings.Trim(lines[i], " \t\v\f") == "" }
	if keyword(lines[0], "WEBVTT") {
		t.problems.add(`line 1: this is a WebVTT file; set format to "vtt"`)
		return
	}
	n := 0 // counts only what starts like a cue
	for i := 0; i < len(lines); i++ {
		if strings.TrimSpace(lines[i]) == "" { // between cues, any space is blank
			continue
		}
		first := i
		for !blank(i + 1) {
			i++
		}
		block := lines[first : i+1]
		if !srtTimingStart.MatchString(block[0]) && (len(block) < 2 || !cueNumber.MatchString(block[0]) || !strings.Contains(block[1], "-->")) {
			t.problems.add("line %d: expected a cue number and a timing line; remove any blank line inside the text of a cue", first+1)
			continue
		}
		n++
		pos := position(t.noun, n, first+1)
		if srtTimingStart.MatchString(block[0]) {
			t.problems.add("%s: the number line is missing; add it above the timing line", pos)
			continue
		}
		start, end, err := srtTimes(block[1])
		if err != nil {
			t.problems.add("%s: %v", pos, err)
			continue
		}
		t.add(n, Cue{Start: start, End: &end, Line: first + 1})
		for j, text := range block[2:] {
			if srtTimingStart.MatchString(text) {
				t.problems.add("%s: line %d is a timing line inside the text; add a blank line before the next cue", pos, first+j+3)
				break
			}
		}
	}
}

func srtTimes(line string) (start, end float64, err error) {
	m := srtTiming.FindStringSubmatch(line)
	switch {
	case m == nil:
		return 0, 0, errors.New("the timing line must look like 00:00:01,000 --> 00:00:04,000")
	case m[4] != "," || m[9] != ",":
		return 0, 0, errors.New("write a comma before the milliseconds, not a dot")
	}
	if start, err = seconds(m[1], m[2], m[3], m[5]); err != nil {
		return 0, 0, err
	}
	end, err = seconds(m[6], m[7], m[8], m[10])
	return start, end, err
}

// seconds adds up the digits of a timing line. The hours may be empty.
func seconds(hours, minutes, secs, millis string) (float64, error) {
	h, err := strconv.ParseInt("0"+hours, 10, 64)
	if err != nil || h > maxTime/3600 {
		return 0, errors.New("the hours are too large")
	}
	m, _ := strconv.ParseInt(minutes, 10, 64)
	s, _ := strconv.ParseInt(secs, 10, 64)
	ms, _ := strconv.ParseInt(millis, 10, 64)
	if m > 59 || s > 59 {
		return 0, errors.New("minutes and seconds must be below 60")
	}
	return float64(((h*60+m)*60+s)*1000+ms) / 1000, nil
}
