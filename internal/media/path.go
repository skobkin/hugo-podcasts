// Package media defines how asset paths, storage keys, public URLs, media
// types and content digests are derived. It is the only place that builds URLs.
package media

import (
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"golang.org/x/text/unicode/norm"
)

// maxKeyBytes is the longest object key accepted by S3.
const maxKeyBytes = 1024

// CheckPath validates a raw path that is published: a local destination, an
// object key or a feed path. In addition to the rules of CheckSource it must be
// in Unicode NFC, so that two different paths never look the same.
func CheckPath(p string) error {
	if err := CheckSource(p); err != nil {
		return err
	}
	if !norm.NFC.IsNormalString(p) {
		return fmt.Errorf("path %q is not in the composed Unicode form (NFC); write it as %+q", p, Normalize(p))
	}
	return nil
}

// Normalize returns the published form of a source path.
func Normalize(p string) string { return norm.NFC.String(p) }

// CheckSource validates a raw, slash-separated relative path of an existing
// file. Characters are literal: "%20" means a percent sign followed by "20".
// Any Unicode form is valid, because the name must match the file system.
func CheckSource(p string) error {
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

// FoldPath maps paths that differ only by letter case or Unicode normalization
// to one value, which is only good for comparison. It uses Unicode simple
// folding, which does not depend on a locale.
func FoldPath(p string) string {
	folded := strings.Map(func(r rune) rune {
		lowest := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			lowest = min(lowest, f)
		}
		return lowest
	}, norm.NFD.String(p))
	return norm.NFD.String(folded)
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
