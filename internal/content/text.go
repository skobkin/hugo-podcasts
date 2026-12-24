package content

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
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

// IsWebURL reports whether the identifier can be opened in a browser. It accepts
// more than a valid URL, because old identifiers cannot be corrected.
func (g *GUID) IsWebURL() bool {
	u, err := url.Parse(g.Value)
	return err == nil && (strings.EqualFold(u.Scheme, "http") || strings.EqualFold(u.Scheme, "https")) && u.Host != ""
}
