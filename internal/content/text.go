package content

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

// CheckText makes sure that XML can represent a text. Replacing or dropping a
// character could change an identifier, so the author has to decide.
func CheckText(s string) error {
	if !utf8.ValidString(s) {
		return errors.New("is not valid UTF-8")
	}
	for _, r := range s {
		if r < ' ' && r != '\t' && r != '\n' && r != '\r' || r == 0xFFFE || r == 0xFFFF {
			return fmt.Errorf("contains the character U+%04X, which is not allowed in a feed; remove it", r)
		}
	}
	return nil
}

// IsBlank reports whether a text is empty or has only whitespace, control and
// format characters, such as a zero-width space.
func IsBlank(s string) bool { return trimBlank(s) == "" }

// trimBlank removes such characters from both ends of a text.
func trimBlank(s string) string {
	return strings.TrimFunc(s, func(r rune) bool { return unicode.IsSpace(r) || unicode.In(r, unicode.Cc, unicode.Cf) })
}

// IsWebURL reports whether the identifier is an HTTP(S) address with a host name.
// It looks at nothing after the host and the port: an old identifier cannot be
// corrected, so a path that is not a valid URL, such as "100%", is accepted.
func (g *GUID) IsWebURL() bool {
	scheme, rest, ok := strings.Cut(g.Value, "://")
	if !ok || !strings.EqualFold(scheme, "http") && !strings.EqualFold(scheme, "https") {
		return false
	}
	if i := strings.IndexAny(rest, "/?#"); i >= 0 {
		rest = rest[:i]
	}
	u, err := url.Parse("http://" + rest)
	if err != nil {
		return false
	}
	if port := u.Port(); port != "" && !isPort(port) {
		return false
	}
	host := u.Hostname()
	if strings.HasPrefix(u.Host, "[") {
		ip, err := netip.ParseAddr(host)
		return err == nil && ip.Is6()
	}
	return isHostName(strings.TrimSuffix(host, "."))
}

func isPort(s string) bool {
	_, err := strconv.ParseUint(s, 10, 16)
	return err == nil
}

// isHostName reports whether every label of a name has a letter or a number and
// only characters of host names.
func isHostName(name string) bool {
	for label := range strings.SplitSeq(name, ".") {
		if !strings.ContainsFunc(label, letterOrNumber) || strings.ContainsFunc(label, notInHostName) {
			return false
		}
	}
	return true
}

func letterOrNumber(r rune) bool { return unicode.In(r, unicode.L, unicode.N) }

// notInHostName knows international names in Unicode, which may contain marks
// and joiners, and the underscore, which exists in practice.
func notInHostName(r rune) bool {
	return r != '-' && r != '_' && r != '\u200c' && r != '\u200d' && !unicode.In(r, unicode.L, unicode.M, unicode.N)
}
