package tracks

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"unicode/utf8"
)

// Objects are decoded into maps because encoding/json matches the fields of a
// struct regardless of letter case, which a browser does not.
type object map[string]json.RawMessage

// field returns the value of a field, or nil if it is absent or null.
func (o object) field(name string) json.RawMessage {
	if v := o[name]; string(v) != "null" {
		return v
	}
	return nil
}

// decodeFile reads the root object of a chapters file or a JSON transcript and
// checks its version, of which the messages give an example. A nil object comes
// with the reason.
func decodeFile(b []byte, example string, l *list) object {
	if bytes.HasPrefix(b, []byte("\ufeff")) {
		l.add("starts with a byte order mark; save the file as UTF-8 without one")
		return nil
	}
	var raw json.RawMessage
	if err := json.Unmarshal(b, &raw); err != nil {
		offset := len(b)
		var syntax *json.SyntaxError
		if errors.As(err, &syntax) {
			// The offset counts the bytes read, including the offending one.
			offset = min(max(int(syntax.Offset)-1, 0), len(b))
		}
		line, column := lineColumn(b, offset)
		l.add("is not valid JSON (line %d, column %d)", line, column)
		return nil
	}
	if repeatedKeys(b, l) {
		return nil
	}
	root, ok := asObject(raw)
	if !ok {
		l.add("must be a JSON object")
		return nil
	}
	checkVersion(root, example, l)
	return root
}

// lineColumn locates a byte of the file. Columns count characters.
func lineColumn(b []byte, offset int) (line, column int) {
	before := b[:offset]
	line = 1 + bytes.Count(before, []byte("\n"))
	return line, 1 + utf8.RuneCount(before[bytes.LastIndexByte(before, '\n')+1:])
}

// repeatedKeys reports keys that an object of the valid JSON in b has twice. The
// checks see only the last value, but the file is published with all of them.
func repeatedKeys(b []byte, l *list) (found bool) {
	type level struct {
		keys  map[string]bool // decoded; nil for an array
		atKey bool            // the next string is a key
	}
	var open []level
	d := json.NewDecoder(bytes.NewReader(b))
	d.UseNumber() // a huge number is for timeField to report
	for {
		before := int(d.InputOffset())
		token, err := d.Token()
		if err != nil {
			return found
		}
		if key, ok := token.(string); ok && len(open) > 0 && open[len(open)-1].atKey {
			top := &open[len(open)-1]
			if top.keys[key] {
				found = true
				var line, column int
				// Locating a key reads the file up to it, so only listed ones are.
				if len(l.items) < maxMessages {
					line, column = lineColumn(b, before+bytes.IndexByte(b[before:], '"'))
				}
				l.add("line %d, column %d: this key is already in the same object; remove one of the two", line, column)
			}
			top.keys[key] = true
			top.atKey = false
			continue
		}
		switch token {
		case json.Delim('{'):
			open = append(open, level{keys: map[string]bool{}, atKey: true})
			continue
		case json.Delim('['):
			open = append(open, level{})
			continue
		case json.Delim('}'), json.Delim(']'):
			open = open[:len(open)-1]
		}
		// A value has ended.
		if len(open) > 0 {
			open[len(open)-1].atKey = open[len(open)-1].keys != nil
		}
	}
}

var version = regexp.MustCompile(`^(0|[1-9][0-9]*)(\.[0-9]+){0,2}$`)

func checkVersion(root object, example string, l *list) {
	v, ok := asString(root.field("version"))
	m := version.FindStringSubmatch(v)
	switch {
	case root.field("version") == nil:
		l.add("version is missing; add it as a string, such as %q", example)
	case !ok || m == nil:
		l.add("version must be a string such as %q", example)
	case m[1] != "1":
		l.add("version: this major version is not supported; use version 1")
	}
}

// array returns the elements of a required array.
func array(o object, name string, l *list) []json.RawMessage {
	raw := o.field(name)
	if raw == nil {
		l.add("%s is missing; add it as an array", name)
		return nil
	}
	var a []json.RawMessage
	if json.Unmarshal(raw, &a) != nil {
		l.add("%s must be an array", name)
	}
	return a
}

func asObject(raw json.RawMessage) (object, bool) {
	var o object
	return o, json.Unmarshal(raw, &o) == nil && o != nil
}

func asString(raw json.RawMessage) (string, bool) {
	var s string
	return s, len(raw) > 0 && raw[0] == '"' && json.Unmarshal(raw, &s) == nil
}

// The readers of optional fields report a wrong type; pos is empty or ends with
// a colon and a space.

func stringField(o object, name, pos string, l *list) (string, bool) {
	raw := o.field(name)
	if raw == nil {
		return "", false
	}
	s, ok := asString(raw)
	if !ok {
		l.add("%s%s must be a string", pos, name)
	}
	return s, ok
}

func boolField(o object, name, pos string, l *list) (value, ok bool) {
	switch string(o.field(name)) {
	case "":
		return false, false
	case "true":
		return true, true
	case "false":
		return false, true
	}
	l.add("%s%s must be true or false", pos, name)
	return false, false
}

// timeField reads a number of seconds, or returns nil.
func timeField(o object, name, pos string, l *list) *float64 {
	raw := o.field(name)
	if raw == nil {
		return nil
	}
	// The value is known to be valid JSON, so only a number parses here.
	t, err := strconv.ParseFloat(string(raw), 64)
	switch {
	case errors.Is(err, strconv.ErrRange) || t > maxTime:
		l.add("%s%s is too large", pos, name)
	case err != nil:
		l.add("%s%s must be a number of seconds", pos, name)
	case t < 0:
		l.add("%s%s must not be negative", pos, name)
	default:
		t += 0 // turns -0 into 0
		return &t
	}
	return nil
}

// startTime is timeField for the one field that must be there.
func startTime(o object, pos string, l *list) *float64 {
	if o.field("startTime") == nil {
		l.add("%sstartTime is missing; add the start in seconds", pos)
		return nil
	}
	return timeField(o, "startTime", pos, l)
}

func (t *transcript) json(b []byte) {
	root := decodeFile(b, "1.0.0", &t.problems)
	if root == nil {
		return
	}
	for i, raw := range array(root, "segments", &t.problems) {
		pos := fmt.Sprintf("segment %d: ", i+1)
		o, ok := asObject(raw)
		if !ok {
			t.problems.add("%smust be an object", pos)
			continue
		}
		start := startTime(o, pos, &t.problems)
		end := timeField(o, "endTime", pos, &t.problems)
		if o.field("body") == nil {
			t.problems.add("%sbody is missing; add the text of the segment", pos)
		}
		stringField(o, "body", pos, &t.problems)
		stringField(o, "speaker", pos, &t.problems)
		if start != nil {
			t.add(i+1, Cue{Start: *start, End: end})
		}
	}
}
