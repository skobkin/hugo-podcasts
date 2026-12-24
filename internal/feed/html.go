package feed

import (
	"errors"
	"fmt"
	"html"
	"net/url"
	"regexp"
	"slices"
	"strings"
)

// urlAttributes hold one address each, on any element.
var urlAttributes = []string{"href", "xlink:href", "src", "poster", "cite", "action", "formaction", "background", "longdesc"}

// hugoAttributes are those of them in which canonifyURLs and relativeURLs change
// an address with a leading slash. Hugo looks for "src=", "href=", "url=",
// "action=" and "srcset=", also at the end of a longer name.
var hugoAttributes = []string{"href", "xlink:href", "src", "action", "formaction"}

// The contents of these elements are not markup. Scripts and style sheets do
// nothing in a podcast app, or show up there as text.
var (
	droppedElements = []string{"script", "style"}
	textElements    = []string{"textarea", "title", "iframe", "xmp", "noembed", "noframes"}
)

const space = " \t\n\f\r"

// standalone makes rendered content independent of its page: relative addresses
// become absolute, and scripts, style sheets and comments are removed. All other
// markup and text stays byte for byte, apart from line endings, which XML would
// change anyway, and a "<" that is not markup, which is escaped.
//
// It follows the tokenization rules of the HTML standard as far as they matter
// here. A complete parser would be a dependency with six more modules, all of
// which Hugo would download for every site.
func standalone(source string, resolve resolver) (string, error) {
	rest := strings.NewReplacer("\r\n", "\n", "\r", "\n").Replace(source)
	var out strings.Builder
	drawing := 0 // depth of open <svg> and <math> elements
	for {
		start := strings.IndexByte(rest, '<')
		if start < 0 {
			out.WriteString(rest)
			return strings.TrimSpace(out.String()), nil
		}
		out.WriteString(rest[:start])
		rest = rest[start:]
		switch {
		case len(rest) == 1 || !isLetter(rest[1]) && strings.IndexByte("!?/", rest[1]) < 0:
			// A character of the text. Written like this, it cannot become markup
			// when a comment after it is removed.
			out.WriteString("&lt;")
			rest = rest[1:]
		case strings.HasPrefix(rest, "<!--"):
			end := commentEnd.FindStringIndex(rest)
			if end == nil {
				return "", errors.New("the HTML has a comment without an end")
			}
			rest = rest[end[1]:]
		case isLetter(rest[1]) || rest[1] == '/' && len(rest) > 2 && isLetter(rest[2]):
			t, ok := scanTag(rest)
			if !ok {
				return "", fmt.Errorf("the HTML ends within the tag <%s", t.name)
			}
			raw := rest[:t.end]
			rest = rest[t.end:]
			dropped := slices.Contains(droppedElements, t.name)
			if !dropped {
				rewritten, err := t.rewrite(raw, resolve)
				if err != nil {
					return "", err
				}
				out.WriteString(rewritten)
			}
			// Only here does "/>" end an element. In HTML, the slash has no meaning.
			empty := t.selfClosing && drawing > 0
			if t.name == "svg" || t.name == "math" {
				if t.closing {
					drawing = max(drawing-1, 0)
				} else if !t.selfClosing {
					drawing++
				}
			}
			if t.closing || empty || !dropped && !slices.Contains(textElements, t.name) {
				continue
			}
			end := endTag(rest, t.name)
			if end < 0 {
				return "", fmt.Errorf("the HTML element <%s> has no end tag", t.name)
			}
			if !dropped {
				out.WriteString(rest[:end])
			}
			rest = rest[end:]
		default:
			// Browsers treat these as comments, too.
			end := strings.IndexByte(rest, '>')
			if end < 0 {
				return "", errors.New("the HTML has a declaration without an end")
			}
			rest = rest[end+1:]
		}
	}
}

// commentEnd also covers the empty comments "<!-->" and "<!--->".
var commentEnd = regexp.MustCompile(`^<!---?>|--!?>`)

func isLetter(c byte) bool { return 'a' <= c|0x20 && c|0x20 <= 'z' }

// endTag returns the position of the end tag of an element without markup.
func endTag(s, name string) int {
	for offset := 0; ; {
		i := strings.Index(s[offset:], "</")
		if i < 0 {
			return -1
		}
		offset += i
		after := offset + 2 + len(name)
		if after < len(s) && strings.EqualFold(s[offset+2:after], name) && strings.IndexByte(space+"/>", s[after]) >= 0 {
			return offset
		}
		offset += 2
	}
}

// tag is a start or end tag. Positions count from its "<".
type tag struct {
	name        string // lower case
	closing     bool
	selfClosing bool // ends with "/>"
	attributes  []attribute
	end         int
}

type attribute struct {
	name       string // lower case
	start, end int    // of the value, including quotes
}

// scanTag reads the tag at the start of s. It reports false if s ends first.
func scanTag(s string) (t tag, ok bool) {
	i := 1
	if s[i] == '/' {
		t.closing = true
		i++
	}
	// until returns the position of the first of some characters after from.
	until := func(from int, chars string) int {
		if n := strings.IndexAny(s[from:], chars); n >= 0 {
			return from + n
		}
		return len(s)
	}
	skip := func(from int, chars string) int {
		return len(s) - len(strings.TrimLeft(s[from:], chars))
	}
	end := until(i, space+"/>")
	t.name = strings.ToLower(s[i:end])
	valueEnd := 0 // a slash before it belongs to an unquoted value
	for i = skip(end, space+"/"); i < len(s); i = skip(i, space+"/") {
		if s[i] == '>' {
			t.end = i + 1
			t.selfClosing = s[i-1] == '/' && i > valueEnd
			return t, true
		}
		end := until(i+1, space+"/>=") // a name may start with "="
		a := attribute{name: strings.ToLower(s[i:end])}
		if i = skip(end, space); i >= len(s) || s[i] != '=' {
			continue
		}
		a.start = skip(i+1, space)
		if a.start >= len(s) {
			break
		}
		if quote := s[a.start]; quote == '"' || quote == '\'' {
			a.end = min(until(a.start+1, string(quote))+1, len(s))
		} else {
			a.end = until(a.start, space+">")
		}
		valueEnd = a.end
		if i = a.end; i < len(s) {
			t.attributes = append(t.attributes, a)
		}
	}
	return t, false
}

// rewrite returns the tag with absolute addresses.
func (t *tag) rewrite(raw string, resolve resolver) (string, error) {
	if t.closing {
		return raw, nil
	}
	var out strings.Builder
	done := 0
	for _, a := range t.attributes {
		value := raw[a.start:a.end]
		if quote := value[:min(1, len(value))]; quote == `"` || quote == "'" {
			value = value[1 : len(value)-1]
		}
		value = unescapeAttribute(value)
		var absolute string
		var err error
		switch {
		case a.name == "srcset" || a.name == "imagesrcset":
			// Hugo leaves the whole list alone if it does not start with a slash.
			slash := strings.HasPrefix(value, "/") && !strings.HasPrefix(value, "//")
			absolute, err = resolveSrcset(value, func(address string) (string, error) { return resolve(address, slash) })
		case slices.Contains(urlAttributes, a.name), a.name == "data" && t.name == "object":
			// Only links lead to a part of the page. Other elements, such as
			// those of an inline SVG, refer to a part of the same content.
			if strings.HasPrefix(strings.TrimLeft(value, space), "#") && t.name != "a" && t.name != "area" {
				continue
			}
			absolute, err = resolve(value, slices.Contains(hugoAttributes, a.name))
		default:
			continue
		}
		if err != nil {
			return "", err
		}
		if absolute == value {
			continue
		}
		out.WriteString(raw[done:a.start])
		out.WriteString(`"` + html.EscapeString(absolute) + `"`)
		done = a.end
	}
	out.WriteString(raw[done:])
	return out.String(), nil
}

var referencePattern = regexp.MustCompile(`&(?:#[0-9A-Za-z]+|[A-Za-z][0-9A-Za-z]*)(?:;|=?)`)

// unescapeAttribute decodes character references. In an attribute, a name
// without a semicolon is not a reference if a letter, a digit or "=" follows, so
// that "?a=1&copy=2" keeps its meaning. html.UnescapeString is for text.
func unescapeAttribute(s string) string {
	return referencePattern.ReplaceAllStringFunc(s, func(m string) string {
		if m[1] == '#' {
			return html.UnescapeString(m)
		}
		if strings.HasSuffix(m, "=") {
			return m
		}
		// Known only by a part of the name if the semicolon is still there.
		name := strings.TrimSuffix(m, ";")
		complete := html.UnescapeString(name + ";")
		if strings.HasSuffix(complete, ";") && name != "&semi" || name == m && html.UnescapeString(m) != complete {
			return m
		}
		return complete
	})
}

// resolveSrcset resolves the addresses in a list of image candidates. An address
// ends at white space, so it may contain commas, but not at its end.
func resolveSrcset(list string, resolve func(address string) (string, error)) (string, error) {
	original := list
	var out []string
	changed := false
	for {
		list = strings.TrimLeft(list, space+",")
		if list == "" {
			if !changed {
				return original, nil
			}
			return strings.Join(out, ", "), nil
		}
		address, descriptor := list, ""
		if end := strings.IndexAny(list, space); end >= 0 {
			address, list = list[:end], list[end:]
		} else {
			list = ""
		}
		if trimmed := strings.TrimRight(address, ","); trimmed != address {
			address = trimmed
		} else {
			descriptor, list, _ = strings.Cut(list, ",")
		}
		absolute, err := resolve(address)
		if err != nil {
			return "", err
		}
		changed = changed || absolute != address
		out = append(out, strings.TrimSpace(absolute+" "+strings.Trim(descriptor, space)))
	}
}

// resolver returns the absolute form of an address in the content of a page.
// hugo says that the address is in a place where Hugo's settings apply.
type resolver func(address string, hugo bool) (string, error)

// slashMode is the meaning of an address with a leading slash on the page.
type slashMode int

const (
	slashIsRoot   slashMode = iota // the server root, as in any HTML
	slashIsBase                    // the base URL
	slashIsInBase                  // the base URL, whose path may be there already
)

var schemePattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9+.-]*:`)

func newResolver(page, site string, slash slashMode) (resolver, error) {
	base, err := url.Parse(page)
	if err != nil {
		return nil, errors.New("is not a valid URL")
	}
	siteURL, err := url.Parse(site)
	if err != nil {
		return nil, errors.New("is below a base URL that is not valid")
	}
	root := strings.TrimSuffix(siteURL.Path, "/") + "/"
	return func(address string, hugo bool) (string, error) {
		trimmed := strings.Trim(address, space)
		switch {
		case schemePattern.MatchString(trimmed):
			return address, nil // also "mailto:" and "data:"
		case hugo && slash != slashIsRoot && strings.HasPrefix(trimmed, "/") && !strings.HasPrefix(trimmed, "//"):
			if below, ok := strings.CutPrefix(trimmed, root); ok && slash == slashIsInBase {
				trimmed = "/" + below
			}
			return strings.TrimSuffix(site, "/") + encode(trimmed), nil
		}
		u, err := url.Parse(encode(trimmed))
		if err != nil {
			return "", fmt.Errorf("the relative address %q is not a valid URL", trimmed)
		}
		return base.ResolveReference(u).String(), nil
	}, nil
}

// encode does what a browser does with characters that a URL cannot contain. An
// address with such characters would otherwise be encoded anew as a whole, which
// turns "%2B" into "+".
func encode(address string) string {
	var out strings.Builder
	for i := range len(address) {
		if c := address[i]; c <= ' ' || c >= 0x7F || strings.IndexByte("\"<>\\^`{|}", c) >= 0 {
			fmt.Fprintf(&out, "%%%02X", c)
		} else {
			out.WriteByte(c)
		}
	}
	return out.String()
}
