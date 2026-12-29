package feedcheck

import (
	"bytes"
	"encoding/xml"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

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

// reference finds the numeric character references in bytes that the decoder has
// accepted.
var reference = regexp.MustCompile(`&#(x?)([0-9a-fA-F]+);`)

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
		// The decoder gives what a token means. Some rules of XML are about how
		// it is written.
		raw := feed[offset:d.InputOffset()]
		switch t := token.(type) {
		case xml.StartElement:
			e, ok := newElement(t, start)
			switch {
			case !ok || !spaced(raw) || refersToSurrogate(raw):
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
			// In CDATA what looks like a reference is ordinary text.
			if !bytes.HasPrefix(raw, []byte("<![CDATA[")) && refersToSurrogate(raw) {
				return nil, line
			}
			if len(open) > 0 {
				e := open[len(open)-1]
				e.text = append(e.text, t...)
			} else if !blank(string(raw)) {
				// Only white space itself: no reference to it and no CDATA.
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

// spaced reports whether white space divides the attributes of a start tag,
// which the decoder does not require. It has checked the rest of the tag, so a
// quote only opens or closes a value, and the tag ends with ">".
func spaced(tag []byte) bool {
	var quote byte // of the value that is open
	for i, b := range tag {
		switch {
		case quote == 0 && (b == '"' || b == '\''):
			quote = b
		case b == quote:
			quote = 0
			if !strings.ContainsRune(" \t\r\n/>", rune(tag[i+1])) {
				return false
			}
		}
	}
	return true
}

// refersToSurrogate reports a reference to half of a surrogate pair. XML forbids
// it, but the decoder reads it as U+FFFD.
func refersToSurrogate(raw []byte) bool {
	for _, m := range reference.FindAllSubmatch(raw, -1) {
		base := 10
		if len(m[1]) > 0 {
			base = 16
		}
		n, err := strconv.ParseUint(string(m[2]), base, 32)
		if err != nil || !utf8.ValidRune(rune(n)) {
			return true
		}
	}
	return false
}

// reserved reports a namespace that only the prefixes xml and xmlns stand for.
func reserved(namespace string) bool {
	return namespace == "http://www.w3.org/XML/1998/namespace" || namespace == "http://www.w3.org/2000/xmlns/"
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
			// The prefixes xml and xmlns are reserved, and so are their
			// namespaces. A prefix cannot be undeclared, and the decoder would
			// take the names of one bound to "" or "xmlns" for something else.
			// It also accepts a prefix that starts like no name, such as "1".
			first, _ := utf8.DecodeRuneInString(a.Name.Local)
			if a.Name.Local == "xml" || a.Name.Local == "xmlns" || a.Value == "" || a.Value == "xmlns" ||
				reserved(a.Value) || first != '_' && !unicode.In(first, unicode.L, unicode.Nl) {
				return nil, false
			}
		case a.Name == xml.Name{Local: "xmlns"}:
			if reserved(a.Value) {
				return nil, false
			}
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
