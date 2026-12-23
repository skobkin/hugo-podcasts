// Package inventory resolves asset declarations into the media inventory: the
// one list of files that templates link to and a publication step may copy.
package inventory

import (
	"cmp"
	"fmt"
	"os"
	"slices"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/routes"
)

// Schema and Version identify the format of the inventory file.
const (
	Schema  = "hugo-podcasts/inventory"
	Version = 1
)

// The two publishing modes.
const (
	Local = "local"
	S3    = "s3"
)

// Inventory lists every asset selected by published content exactly once.
type Inventory struct {
	Schema          string  `json:"schema"`
	Version         int     `json:"version"`
	Profile         string  `json:"profile"`
	DigestAlgorithm string  `json:"digestAlgorithm"`
	Assets          []Asset `json:"assets"` // ordered by Ref
}

// Asset is one file to publish.
type Asset struct {
	Ref          string     `json:"ref"`
	Kind         media.Kind `json:"kind"`
	Mode         string     `json:"mode"`
	Source       string     `json:"source"`      // relative to the media root
	Destination  string     `json:"destination"` // raw local output path or raw object key
	PublicURL    string     `json:"publicUrl"`
	LegacyURL    string     `json:"legacyUrl,omitempty"`
	EffectiveURL string     `json:"effectiveUrl"` // LegacyURL if set, otherwise PublicURL
	MIMEType     string     `json:"mimeType"`
	Size         int64      `json:"size"`
	Digest       string     `json:"digest"`
	UsedBy       []string   `json:"usedBy"`
}

// Build resolves all uses. Files are read below root only. It returns the
// output paths of local assets as route claims, or content.Problems.
func Build(r *content.Result, root *os.Root) (*Inventory, []routes.Claim, error) {
	var problems content.Problems
	settings := r.Settings.Media
	inv := &Inventory{
		Schema: Schema, Version: Version, Profile: r.Catalog.Profile,
		DigestAlgorithm: "sha256", Assets: []Asset{},
	}
	if err := checkMode(settings.Mode); err != nil {
		problems.Add("site configuration", "params.podcasts.media.mode", "%v", err)
	}
	if settings.S3.PublicBaseURL != "" {
		if err := media.CheckPublicBase(settings.S3.PublicBaseURL); err != nil {
			problems.Add("site configuration", "params.podcasts.media.s3.publicBaseURL", "%v", err)
		}
	}
	if prefix := media.JoinPrefix(settings.S3.Prefix, ""); prefix != "" {
		if err := media.CheckPath(prefix[:len(prefix)-1]); err != nil {
			problems.Add("site configuration", "params.podcasts.media.s3.prefix", "%v", err)
		}
	}
	if len(problems) > 0 {
		return nil, nil, problems
	}

	byRef := map[string]*Asset{}
	failed := map[string]bool{}
	for _, use := range r.Assets {
		if failed[use.Ref] {
			continue
		}
		if err := media.CheckSource(use.Asset.Source); err != nil {
			problems.Add(use.Owner, join(use.Field, "source"), "%v", err)
			continue
		}
		mimeType, err := typeOf(use)
		if err != nil {
			problems.Add(use.Owner, use.Field, "%v", err)
			continue
		}
		if known, ok := byRef[use.Ref]; ok {
			if known.Kind != use.Kind || known.MIMEType != mimeType {
				problems.Add(use.Owner, use.Field, "is used both as %s (%s) by %s and as %s (%s) by %s",
					known.Kind, known.MIMEType, known.UsedBy[0], use.Kind, mimeType, use.UsedBy)
			} else {
				known.UsedBy = append(known.UsedBy, use.UsedBy)
			}
			continue
		}
		before := len(problems)
		a := resolve(&problems, use, settings, r.Catalog.BaseURL)
		if len(problems) == before {
			info, err := media.Inspect(root, a.Source, mimeType)
			if err != nil {
				problems.Add(use.Owner, use.Field, "%v", err)
			}
			a.Size, a.Digest = info.Size, info.Digest
		}
		if len(problems) > before {
			failed[use.Ref] = true
			continue
		}
		a.MIMEType = mimeType
		byRef[use.Ref] = a
	}

	var claims []routes.Claim
	keys := map[string]string{}
	for _, a := range byRef {
		slices.Sort(a.UsedBy)
		inv.Assets = append(inv.Assets, *a)
	}
	slices.SortFunc(inv.Assets, func(a, b Asset) int { return cmp.Compare(a.Ref, b.Ref) })
	for _, a := range inv.Assets {
		if a.Mode == Local {
			claims = append(claims, routes.Claim{Path: a.Destination, Owner: Owner(a.Ref), Podcast: true})
			continue
		}
		if other, ok := keys[a.Destination]; ok {
			problems.Add(Owner(a.Ref), "", "object key %q is also the destination of %s; declare the file once in data/podcasts/assets and use ref", a.Destination, Owner(other))
		}
		keys[a.Destination] = a.Ref
	}
	checkURLs(&problems, inv.Assets)
	if err := problems.Err(); err != nil {
		return nil, nil, err
	}
	return inv, claims, nil
}

// checkURLs makes sure that no address stands for two assets. Storage paths may
// differ and still lead to one address, through a legacy URL or an S3 base URL
// on the site itself. Messages name the fields but do not repeat the address,
// because a legacy URL may contain a query that is nobody's business.
func checkURLs(problems *content.Problems, assets []Asset) {
	type use struct {
		asset *Asset
		what  string
	}
	seen := map[string]use{}
	for i := range assets {
		a := &assets[i]
		for _, address := range []struct{ what, url string }{{"public URL", a.PublicURL}, {"legacyURL", a.LegacyURL}} {
			if address.url == "" {
				continue
			}
			key, err := media.SameURLKey(address.url)
			if err != nil {
				problems.Add(Owner(a.Ref), address.what, "%v", err)
				continue
			}
			other, ok := seen[key]
			switch {
			case !ok:
				seen[key] = use{a, address.what}
			case other.asset == a:
				// A legacy URL may repeat the asset's own public URL.
			case other.asset.Mode == a.Mode && other.asset.Destination == a.Destination && other.what == address.what:
				// The common destination is reported instead.
			default:
				problems.Add(Owner(a.Ref), "", "its %s is also the %s of %s, so one address would stand for two files; change one of them, or declare a common file once in data/podcasts/assets and use ref",
					address.what, other.what, Owner(other.asset.Ref))
			}
		}
	}
}

// Owner names an asset in diagnostics.
func Owner(ref string) string { return fmt.Sprintf("asset %q", ref) }

func typeOf(use content.AssetUse) (string, error) {
	format := use.Format
	if format == "" {
		format = media.Extension(use.Asset.Source)
	}
	return media.Type(use.Kind, format)
}

// resolve derives everything that does not depend on the bytes of the file.
func resolve(problems *content.Problems, use content.AssetUse, settings content.MediaSettings, siteBase string) *Asset {
	field := func(name string) string { return join(use.Field, name) }
	a := &Asset{
		Ref: use.Ref, Kind: use.Kind, Source: use.Asset.Source, Destination: use.Asset.Destination,
		Mode: cmp.Or(use.Asset.Mode, settings.Mode), LegacyURL: use.Asset.LegacyURL, UsedBy: []string{use.UsedBy},
	}
	if a.Destination == "" {
		a.Destination = media.Normalize(a.Source)
	}
	if err := media.CheckPath(a.Destination); err != nil {
		problems.Add(use.Owner, field("destination"), "%v", err)
		return a
	}
	if err := checkMode(a.Mode); err != nil {
		problems.Add(use.Owner, field("mode"), "%v", err)
		return a
	}
	base := siteBase
	if a.Mode == S3 {
		base = settings.S3.PublicBaseURL
		if err := media.CheckPublicBase(base); err != nil {
			problems.Add("site configuration", "params.podcasts.media.s3.publicBaseURL", "%v", err)
			return a
		}
		a.Destination = media.JoinPrefix(settings.S3.Prefix, a.Destination)
		if err := media.CheckPath(a.Destination); err != nil {
			problems.Add(use.Owner, field("destination"), "%v", err)
			return a
		}
	}
	a.PublicURL = media.PublicURL(base, a.Destination)
	a.EffectiveURL = a.PublicURL
	if a.LegacyURL != "" {
		if err := media.CheckLink(a.LegacyURL); err != nil {
			problems.Add(use.Owner, field("legacyURL"), "%v", err)
		}
		a.EffectiveURL = a.LegacyURL
	}
	return a
}

// join extends a field path. Shared assets have no enclosing field.
func join(field, name string) string {
	return strings.TrimPrefix(field+"."+name, ".")
}

func checkMode(mode string) error {
	if mode != Local && mode != S3 {
		return fmt.Errorf("unknown publishing mode %q; use %q or %q", mode, Local, S3)
	}
	return nil
}
