package tracks

import (
	"bytes"
	"fmt"
	"math"
	"strings"
	"unicode/utf8"
)

// ParseTranscript checks a transcript in the format "srt", "vtt" or "json".
// An "html" transcript has no times to check. The cues are valid only without
// problems.
func ParseTranscript(format string, b []byte) (cues []Cue, warnings, problems []string) {
	t := &transcript{noun: "cue"}
	var parse func([]byte)
	switch format {
	case "srt":
		parse = t.srt
	case "vtt":
		parse = t.vtt
		t.ordered = true
	case "json":
		parse = t.json
		t.noun = "segment"
	default:
		return nil, nil, nil
	}
	if p := checkUTF8(b); p != "" {
		return nil, nil, []string{p}
	}
	parse(b)
	t.finish()
	warnings, problems = t.warnings.result("warning"), t.problems.result("problem")
	if len(problems) > 0 {
		return nil, warnings, problems
	}
	return t.cues, warnings, nil
}

// CuesBeyond reports the cues with a time after the end of an episode that
// lasts duration seconds.
func CuesBeyond(cues []Cue, duration int) []string {
	var l list
	for i, c := range cues {
		noun := "cue"
		if c.Line == 0 {
			noun = "segment"
		}
		beyond(&l, position(noun, i+1, c.Line), c.Start, c.End, duration)
	}
	return l.result("problem")
}

func beyond(l *list, pos string, start float64, end *float64, duration int) {
	limit := float64(duration) + Tolerance
	name, t := "start", start
	if start <= limit {
		if end == nil || *end <= limit {
			return
		}
		name, t = "end", *end
	}
	l.add("%s: the %s %s is after the end of the episode (%s); correct the time or the duration",
		pos, name, clock(t), clock(float64(duration)))
}

// transcript holds what the formats have in common.
type transcript struct {
	noun    string
	ordered bool // the format forbids a start before the previous one
	cues    []Cue

	problems, warnings list
	still, back        positions // cues that last no time, and that go back
}

// add checks the times of the nth cue of the file.
func (t *transcript) add(n int, c Cue) {
	pos := position(t.noun, n, c.Line)
	if c.End != nil {
		switch {
		case *c.End < c.Start:
			t.problems.add("%s: ends at %s, before its start at %s", pos, clock(*c.End), clock(c.Start))
		case *c.End == c.Start:
			t.still.add(pos, c.Start)
		}
	}
	if len(t.cues) > 0 && c.Start < t.cues[len(t.cues)-1].Start {
		if t.ordered {
			t.problems.add("%s: starts at %s, before the cue above it; put the cues in the order of their starts", pos, clock(c.Start))
		} else {
			t.back.add(pos, c.Start)
		}
	}
	t.cues = append(t.cues, c)
}

// finish adds what can only be said after the whole file has been read.
func (t *transcript) finish() {
	// After another problem, a cue that could not be read may be the one that
	// is missing here.
	if len(t.problems.items) == 0 {
		lasting := false
		for _, c := range t.cues {
			lasting = lasting || c.End == nil || *c.End > c.Start
		}
		switch {
		case len(t.cues) == 0:
			t.problems.add("has no %ss", t.noun)
		case !lasting:
			t.problems.add("no %s lasts any time; correct the end times", t.noun)
			t.still = positions{}
		}
	}
	if t.still.count > 0 {
		t.warnings.add("%ss that last no time: %s; the file is published unchanged", t.noun, t.still)
	}
	if t.back.count > 0 {
		t.warnings.add("%ss that start before the one above them: %s; the file is published unchanged", t.noun, t.back)
	}
}

func position(noun string, n, line int) string {
	if line == 0 {
		return fmt.Sprintf("%s %d", noun, n)
	}
	return fmt.Sprintf("%s %d (line %d)", noun, n, line)
}

// positions collects the cues for one combined warning.
type positions struct {
	first []string
	count int
}

func (p *positions) add(pos string, start float64) {
	if p.count++; p.count <= 5 {
		p.first = append(p.first, pos+" at "+clock(start))
	}
}

func (p positions) String() string {
	s := strings.Join(p.first, ", ")
	if rest := p.count - len(p.first); rest > 0 {
		s += fmt.Sprintf(" and %d more", rest)
	}
	return s
}

// maxMessages keeps a broken file from burying everything else.
const maxMessages = 10

// list is a list of problems or warnings of limited length.
type list struct {
	items []string
	more  int
}

func (l *list) add(format string, args ...any) {
	if len(l.items) == maxMessages {
		l.more++
		return
	}
	l.items = append(l.items, fmt.Sprintf(format, args...))
}

func (l *list) result(noun string) []string {
	switch {
	case l.more == 1:
		return append(l.items, "and 1 more "+noun)
	case l.more > 1:
		return append(l.items, fmt.Sprintf("and %d more %ss", l.more, noun))
	}
	return l.items
}

// clock writes seconds as 03:58:31.500.
func clock(seconds float64) string {
	// A time this large cannot be counted in milliseconds, and nobody reads it
	// as a clock time.
	if seconds >= 1e12 {
		return fmt.Sprintf("%g s", seconds)
	}
	ms := int64(math.Round(seconds * 1000))
	return fmt.Sprintf("%02d:%02d:%02d.%03d", ms/3_600_000, ms/60_000%60, ms/1000%60, ms%1000)
}

func checkUTF8(b []byte) string {
	if utf8.Valid(b) {
		return ""
	}
	i := 0
	for i < len(b) {
		r, size := utf8.DecodeRune(b[i:])
		if r == utf8.RuneError && size == 1 {
			break
		}
		i += size
	}
	before := bytes.ReplaceAll(b[:i], []byte("\r\n"), []byte("\n"))
	line := 1 + bytes.Count(before, []byte("\n")) + bytes.Count(before, []byte("\r"))
	return fmt.Sprintf("line %d is not valid UTF-8; save the file as UTF-8", line)
}

// textLines splits a text format at LF, CRLF or CR, without a byte order mark.
func textLines(b []byte) []string {
	s := strings.TrimPrefix(string(b), "\ufeff")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	return strings.Split(strings.ReplaceAll(s, "\r", "\n"), "\n")
}
