package feedcheck

import (
	"bytes"
	"encoding/xml"
	"io"
	"regexp"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
)

// The namespaces and the prefixes that stand for them here, whatever the feed
// calls them. They are literals on purpose and not those of the writer, so that
// a wrong address there is found.
var namespaces = map[string]string{
	"":                            "",
	"http://www.w3.org/2005/Atom": "atom:",
	"http://purl.org/rss/1.0/modules/content/":   "content:",
	"http://www.itunes.com/dtds/podcast-1.0.dtd": "itunes:",
	"https://podcastindex.org/namespace/1.0":     "podcast:",
}

// unknown stands for every name that is not of this module. A report must not
// repeat such a name, so it is not kept.
const unknown = "?"

type element struct {
	name     string // such as "itunes:author"
	line     int
	attrs    []attribute // without namespace declarations
	text     []byte      // directly inside, decoded
	children []*element
}

type attribute struct{ name, value string }

// declaration is what the XML declaration may contain. The decoder looks only for
// the version and the encoding in it, and accepts anything around them.
var declaration = regexp.MustCompile(`^version="1\.0"([ \t\r\n]+encoding="(?i:utf-8)")?([ \t\r\n]+standalone="(yes|no)")?[ \t\r\n]*$`)

// parse reads the whole document. It returns the root, or the line at which the
// document is malformed. The decoder's own message is dropped, because it can
// quote the document.
func parse(feed []byte) (*element, int) {
	d := xml.NewDecoder(bytes.NewReader(feed))
	var root *element
	var open []*element
	for {
		offset := d.InputOffset()
		start, _ := d.InputPos()
		token, err := d.Token()
		if err == io.EOF && root != nil {
			return root, 0 // an unclosed element gives another error
		}
		line, _ := d.InputPos()
		if err != nil {
			return nil, line
		}
		switch t := token.(type) {
		case xml.StartElement:
			e, ok := newElement(t, start)
			switch {
			case !ok:
				return nil, line
			case len(open) > 0:
				parent := open[len(open)-1]
				parent.children = append(parent.children, e)
			case root != nil:
				return nil, line // a second root
			default:
				root = e
			}
			open = append(open, e)
		case xml.EndElement:
			open = open[:len(open)-1] // the decoder has matched the names
		case xml.CharData:
			if len(open) > 0 {
				e := open[len(open)-1]
				e.text = append(e.text, t...)
			} else if !blank(string(t)) {
				return nil, line
			}
		case xml.Comment:
			// The decoder does not look at the characters of a comment.
			if content.CheckText(string(t)) != nil {
				return nil, line
			}
		case xml.ProcInst:
			// Only the XML declaration, which may only start the document.
			if offset != 0 || t.Target != "xml" || !declaration.Match(t.Inst) {
				return nil, line
			}
		case xml.Directive:
			return nil, line
		}
	}
}

// newElement resolves the names of a start tag. It adds the checks of XML and of
// its namespaces that the decoder leaves out.
func newElement(t xml.StartElement, line int) (*element, bool) {
	if strings.Contains(t.Name.Local, ":") {
		return nil, false
	}
	e := &element{name: name(t.Name), line: line}
	seen := map[xml.Name]bool{}
	for _, a := range t.Attr {
		if seen[a.Name] || strings.Contains(a.Name.Local, ":") {
			return nil, false
		}
		seen[a.Name] = true
		switch {
		case a.Name.Space == "xmlns":
			// The prefixes xml and xmlns are reserved. A prefix cannot be
			// undeclared, and the decoder would take the names of one bound to
			// "" or "xmlns" for something else.
			if a.Name.Local == "xml" || a.Name.Local == "xmlns" || a.Value == "" || a.Value == "xmlns" {
				return nil, false
			}
		case a.Name == xml.Name{Local: "xmlns"}:
		case a.Name.Space == "":
			e.attrs = append(e.attrs, attribute{a.Name.Local, a.Value})
		default:
			e.attrs = append(e.attrs, attribute{unknown, a.Value})
		}
	}
	return e, true
}

// name gives an undeclared prefix, which the decoder leaves as the namespace,
// no meaning.
func name(n xml.Name) string {
	prefix, ok := namespaces[n.Space]
	if !ok {
		return unknown
	}
	return prefix + n.Local
}

// blank reports whether a text has only the white space of XML.
func blank(s string) bool { return strings.Trim(s, " \t\r\n") == "" }

func (e *element) all(name string) []*element {
	var out []*element
	for _, c := range e.children {
		if c.name == name {
			out = append(out, c)
		}
	}
	return out
}

// first returns the first child of a name, or nil.
func (e *element) first(name string) *element {
	for _, c := range e.children {
		if c.name == name {
			return c
		}
	}
	return nil
}

// value returns the text of an element, or nil if there is none.
func (e *element) value() *string {
	if e == nil {
		return nil
	}
	return some(string(e.text))
}

// attr returns an attribute, or nil if the element or the attribute is missing.
func (e *element) attr(name string) *string {
	if e == nil {
		return nil
	}
	for _, a := range e.attrs {
		if a.name == name {
			return some(a.value)
		}
	}
	return nil
}

func some(s string) *string { return &s }
