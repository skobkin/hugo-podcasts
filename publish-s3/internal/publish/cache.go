package publish

import (
	"path"
	"strings"
)

// The rule is fixed, because another header would make every object that is
// already in the bucket differ.
const (
	versioned = "public, max-age=31536000, immutable"
	stable    = "public, max-age=86400"
)

// CacheControl returns the header for the object at key. A file name that
// carries at least the first 8 hex digits of the file's own SHA-256, between
// dots, hyphens or underscores, gets a new name with every change, so it can be
// cached forever.
func CacheControl(key, digest string) string {
	separator := func(r rune) bool { return r == '.' || r == '-' || r == '_' }
	for _, token := range strings.FieldsFunc(path.Base(key), separator) {
		if len(token) >= 8 && strings.HasPrefix(digest, token) {
			return versioned
		}
	}
	return stable
}
