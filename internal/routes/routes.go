// Package routes detects output files that more than one owner would write.
package routes

import (
	"fmt"
	"net/url"
	"path"
	"slices"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

// Claim says that an owner writes a file in the public output.
type Claim struct {
	// Path is the raw output file path relative to the site root, for example
	// "about/index.html". Use OutputFile to obtain it from a URL path.
	Path string
	// Owner is a description for diagnostics.
	Owner string
	// Podcast marks claims of this module. Paths that differ only by letter
	// case are rejected if at least one of the owners is a podcast claim, so
	// existing sites are not held to a rule that Hugo does not have.
	Podcast bool
}

// OutputFile converts a decoded URL path relative to the site root to the file
// Hugo writes for it. "x/", "x/index.html" and "/x/" are the same file.
func OutputFile(p string) string {
	directory := p == "" || strings.HasSuffix(p, "/")
	p = strings.TrimPrefix(path.Clean("/"+p), "/")
	if directory {
		return path.Join(p, "index.html")
	}
	return p
}

// ResourceDir returns the directory for the files bundled with a page, given the
// output file of its HTML version: "x" for both "x/index.html" and "x.html".
func ResourceDir(file string) string {
	if path.Base(file) == "index.html" {
		return path.Dir(file)
	}
	return strings.TrimSuffix(file, path.Ext(file))
}

// AliasFile converts a decoded alias to the redirect page Hugo writes for it.
// Hugo treats an alias as a directory unless it ends with an HTML suffix.
func AliasFile(p string) string {
	if strings.HasSuffix(p, ".html") || strings.HasSuffix(p, ".htm") {
		return OutputFile(p)
	}
	return OutputFile(p + "/")
}

// Relative returns the decoded path of an absolute URL below the base URL. It
// reports false if the address is outside the base.
func Relative(base, address string) (string, bool) {
	b, err := url.Parse(base)
	if err != nil {
		return "", false
	}
	u, err := url.Parse(address)
	if err != nil || u.Host != b.Host || u.Scheme != b.Scheme {
		return "", false
	}
	return RelativePath(base, u.Path)
}

// RelativePath does the same for a decoded path that starts at the server root.
func RelativePath(base, rawPath string) (string, bool) {
	b, err := url.Parse(base)
	if err != nil {
		return "", false
	}
	return strings.CutPrefix(rawPath, strings.TrimSuffix(b.Path, "/")+"/")
}

// Conflicts returns one message per pair of claims that cannot coexist. The
// result does not depend on the order of claims.
func Conflicts(claims []Claim) []string {
	claims = slices.Clone(claims)
	slices.SortFunc(claims, func(a, b Claim) int {
		return strings.Compare(a.Path+"\x00"+a.Owner, b.Path+"\x00"+b.Owner)
	})

	var messages []string
	files := make(map[string]Claim, len(claims))             // exact path
	folded := make(map[string]Claim, len(claims))            // case-folded path
	directories := make(map[string]Claim, len(claims))       // exact parent directories
	foldedDirectories := make(map[string]Claim, len(claims)) // folded ones, podcast claims preferred
	for _, c := range claims {
		fold := media.FoldPath(c.Path)
		if other, ok := files[c.Path]; ok {
			messages = append(messages, fmt.Sprintf("output path %q is claimed by both %s and %s", "/"+c.Path, other.Owner, c.Owner))
			continue
		}
		files[c.Path] = c
		if other, ok := folded[fold]; !ok {
			folded[fold] = c
		} else if c.Podcast || other.Podcast {
			messages = append(messages, fmt.Sprintf("output paths %q (%s) and %q (%s) differ only by letter case", "/"+other.Path, other.Owner, "/"+c.Path, c.Owner))
		}
		for dir := path.Dir(c.Path); dir != "."; dir = path.Dir(dir) {
			if _, ok := directories[dir]; ok {
				break
			}
			directories[dir] = c
		}
		for dir := path.Dir(fold); dir != "."; dir = path.Dir(dir) {
			if other, ok := foldedDirectories[dir]; ok && (other.Podcast || !c.Podcast) {
				break
			}
			foldedDirectories[dir] = c
		}
	}
	for _, c := range claims {
		below, ok := directories[c.Path]
		if !ok {
			below, ok = foldedDirectories[media.FoldPath(c.Path)]
			ok = ok && (c.Podcast || below.Podcast)
		}
		if ok {
			messages = append(messages, fmt.Sprintf("output path %q (%s) is a file, but %q (%s) needs a directory with that name", "/"+c.Path, c.Owner, "/"+below.Path, below.Owner))
		}
	}
	return messages
}
