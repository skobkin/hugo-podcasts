// Package artifact reads the media inventory and the files that it describes,
// and makes sure that only bytes which match the inventory are handed out.
package artifact

import (
	"encoding/hex"
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

const production = "production"

// Load reads and validates a complete production inventory. Local records are
// validated too: a damaged file must not be trusted in part.
func Load(name string) (*inventory.Inventory, error) {
	b, err := readFile(name)
	if err != nil {
		return nil, fmt.Errorf("cannot read the inventory %q: %w; build the site first or pass --inventory", name, media.Cause(err))
	}
	inv := new(inventory.Inventory)
	if err := json.Unmarshal(b, inv, json.RejectUnknownMembers(true)); err != nil {
		return nil, fmt.Errorf("inventory %q: %s; build the site again", name, decodeProblem(err))
	}
	if err := check(inv); err != nil {
		return nil, err
	}
	return inv, nil
}

// Selected returns the records with mode s3, in inventory order.
func Selected(inv *inventory.Inventory) []inventory.Asset {
	var selected []inventory.Asset
	for _, a := range inv.Assets {
		if a.Mode == inventory.S3 {
			selected = append(selected, a)
		}
	}
	return selected
}

// readFile reads a regular file, which may be a symbolic link. It never waits
// for the other end of a named pipe.
func readFile(name string) ([]byte, error) {
	resolved, err := filepath.EvalSymlinks(name)
	if err != nil {
		return nil, err
	}
	dir, err := os.OpenRoot(filepath.Dir(resolved))
	if err != nil {
		return nil, err
	}
	defer dir.Close()
	f, _, err := media.Open(dir, filepath.Base(resolved))
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

// memberNames are the names of the inventory format. Only these may appear in a
// message: any other name is file content and could be a private URL.
var memberNames = []string{
	"schema", "version", "profile", "digestAlgorithm", "assets", "ref", "kind", "mode", "source",
	"destination", "publicUrl", "legacyUrl", "effectiveUrl", "mimeType", "size", "digest", "usedBy",
}

// decodeProblem describes a decoding error without quoting the file.
func decodeProblem(err error) string {
	reason, pointer := "is not valid JSON", jsontext.Pointer("")
	if e, ok := errors.AsType[*json.SemanticError](err); ok {
		reason, pointer = "has a value of the wrong type", e.JSONPointer
	} else if e, ok := errors.AsType[*jsontext.SyntacticError](err); ok {
		pointer = e.JSONPointer
	}
	switch {
	case errors.Is(err, json.ErrUnknownName):
		reason = "has an unknown member"
	case errors.Is(err, jsontext.ErrDuplicateName):
		reason = "has a duplicate member"
	}
	var at strings.Builder
	for token := range pointer.Tokens() {
		if !slices.Contains(memberNames, token) && strings.Trim(token, "0123456789") != "" {
			break
		}
		at.WriteString("/" + token)
	}
	if at.Len() > 0 {
		reason += " at " + at.String()
	}
	return reason
}

func check(inv *inventory.Inventory) error {
	var problems content.Problems
	bad := func(field, format string, args ...any) { problems.Add("inventory", field, format, args...) }
	if inv.Schema != inventory.Schema {
		bad("schema", "must be %q", inventory.Schema)
	}
	if inv.Version != inventory.Version {
		bad("version", "must be %d; use publish-s3 and podcasts of the same release", inventory.Version)
	}
	if inv.DigestAlgorithm != "sha256" {
		bad("digestAlgorithm", `must be "sha256"`)
	}
	switch inv.Profile {
	case production:
	case "preview":
		bad("profile", "this is a preview inventory, which may list unpublished files; build the production site")
	default:
		bad("profile", "must be %q", production)
	}
	if inv.Assets == nil {
		bad("assets", "must be an array")
	}

	refs := map[string]bool{}
	destinations := map[[2]string]string{} // mode and destination to ref
	for i, a := range inv.Assets {
		owner := inventory.Owner(a.Ref)
		if a.Ref == "" {
			owner = fmt.Sprintf("assets[%d]", i)
			problems.Add(owner, "ref", "is empty")
		} else if refs[a.Ref] {
			problems.Add(owner, "ref", "appears more than once")
		}
		refs[a.Ref] = true
		checkAsset(&problems, owner, a)

		key := [2]string{a.Mode, a.Destination}
		if other, ok := destinations[key]; ok {
			problems.Add(owner, "destination", "is also the destination of %s", other)
		}
		destinations[key] = owner
	}
	return problems.Err()
}

// checkAsset checks one record on its own. Messages never repeat a URL.
func checkAsset(problems *content.Problems, owner string, a inventory.Asset) {
	bad := func(field, format string, args ...any) { problems.Add(owner, field, format, args...) }
	switch a.Kind {
	case media.Audio, media.Transcript, media.Chapters, media.Image:
		if !allowedType(a.Kind, a.MIMEType) {
			bad("mimeType", "is not a media type for %s", a.Kind)
		}
	default:
		bad("kind", "is unknown")
	}
	if a.Mode != inventory.Local && a.Mode != inventory.S3 {
		bad("mode", "must be %q or %q", inventory.Local, inventory.S3)
	}
	if err := media.CheckSource(a.Source); err != nil {
		bad("source", "%v", err)
	}
	if err := media.CheckPath(a.Destination); err != nil {
		bad("destination", "%v", err)
	}
	if a.Size <= 0 {
		bad("size", "must be positive")
	}
	if b, err := hex.DecodeString(a.Digest); err != nil || len(b) != 32 || strings.ToLower(a.Digest) != a.Digest {
		bad("digest", "must be 64 lower-case hexadecimal digits")
	}
	// PublicURL of an empty base is the encoded destination with a slash.
	if !strings.HasSuffix(a.PublicURL, media.PublicURL("", a.Destination)) {
		bad("publicUrl", "does not end with the destination")
	}
	if a.Mode == inventory.S3 {
		if err := media.CheckPublicBase(a.PublicURL); err != nil {
			bad("publicUrl", "%v", err)
		}
	}
	effective := a.PublicURL
	if a.LegacyURL != "" {
		effective = a.LegacyURL
		if err := media.CheckLink(a.LegacyURL); err != nil {
			bad("legacyUrl", "%v", err)
		}
	}
	if a.EffectiveURL != effective {
		bad("effectiveUrl", "must equal legacyUrl if set, otherwise publicUrl")
	}
	if len(a.UsedBy) == 0 {
		bad("usedBy", "is empty")
	}
}

// allowedType asks the media package about every format it may know.
func allowedType(kind media.Kind, mimeType string) bool {
	return slices.ContainsFunc([]string{"mp3", "m4a", "srt", "vtt", "json", "html", "jpg", "png", "webp"}, func(format string) bool {
		t, err := media.Type(kind, format)
		return err == nil && t == mimeType
	})
}
