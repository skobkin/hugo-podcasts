// Package media defines how asset paths, storage keys, public URLs, media
// types and content digests are derived. It is the only place that builds URLs.
package media

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"
)

// maxKeyBytes is the longest object key accepted by S3.
const maxKeyBytes = 1024

// CheckPath validates a raw, slash-separated relative path. The same rules
// apply to media sources, local destinations, object keys and feed paths.
// Characters are literal: "%20" means a percent sign followed by "20".
func CheckPath(p string) error {
	switch {
	case p == "":
		return errors.New("path is empty")
	case !utf8.ValidString(p):
		return errors.New("path is not valid UTF-8")
	case len(p) > maxKeyBytes:
		return fmt.Errorf("path is longer than %d bytes", maxKeyBytes)
	case strings.HasPrefix(p, "/"):
		return fmt.Errorf("path %q must be relative, without a leading slash", p)
	case strings.Contains(p, `\`):
		return fmt.Errorf("path %q contains a backslash; use forward slashes", p)
	}
	for _, r := range p {
		if unicode.IsControl(r) {
			return fmt.Errorf("path %q contains a control character", p)
		}
		if isDecomposed(r) {
			return fmt.Errorf("path %q contains a separate combining character (%U); use the precomposed (NFC) form", p, r)
		}
	}
	for segment := range strings.SplitSeq(p, "/") {
		switch segment {
		case "":
			return fmt.Errorf("path %q contains an empty segment", p)
		case ".", "..":
			return fmt.Errorf("path %q contains a %q segment", p, segment)
		}
		if strings.TrimSpace(segment) != segment {
			return fmt.Errorf("path %q has a segment that starts or ends with whitespace", p)
		}
	}
	return nil
}

// isDecomposed reports whether r only appears in the decomposed (NFD) form of
// Latin, Greek, Cyrillic, Japanese and Korean text. Rejecting these characters
// keeps visually identical paths identical without a normalization library.
func isDecomposed(r rune) bool {
	return r >= 0x0300 && r <= 0x036F || // combining diacritical marks
		r == 0x3099 || r == 0x309A || // combining kana voicing marks
		r >= 0x1100 && r <= 0x11FF // conjoining Hangul jamo
}

// FoldPath maps paths that differ only by letter case to one value. It uses
// Unicode simple folding, which does not depend on a locale.
func FoldPath(p string) string {
	return strings.Map(func(r rune) rune {
		lowest := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			lowest = min(lowest, f)
		}
		return lowest
	}, p)
}

// JoinPrefix joins an optional directory-like prefix and a path below it. A
// trailing slash on the prefix makes no difference.
func JoinPrefix(prefix, p string) string {
	prefix = strings.TrimSuffix(prefix, "/")
	if prefix == "" {
		return p
	}
	return prefix + "/" + p
}
