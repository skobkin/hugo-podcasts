package build

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

const (
	manifestSchema  = "hugo-podcasts/feeds"
	manifestVersion = 1
)

// manifest says which files prepare has written together. Time may pass before
// copy-media and verify use them, for example between two jobs, so a published
// feed proves nothing if it only equals a prepared file that was damaged. The
// manifest finds mistakes; it is not a signature.
type manifest struct {
	Schema          string            `json:"schema"`
	Version         int               `json:"version"`
	Profile         string            `json:"profile"`
	DigestAlgorithm string            `json:"digestAlgorithm"`
	Catalog         string            `json:"catalog"`   // digest
	Inventory       string            `json:"inventory"` // digest
	Feeds           map[string]string `json:"feeds"`     // digests by show ID
}

// newManifest returns a manifest without any digests.
func newManifest(profile string) manifest {
	return manifest{Schema: manifestSchema, Version: manifestVersion, Profile: profile, DigestAlgorithm: "sha256", Feeds: map[string]string{}}
}

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// prepared is what prepare has written, after a check against the manifest.
type prepared struct {
	catalog   *content.Catalog
	inventory *inventory.Inventory
	feeds     map[string][]byte // by show ID
}

// readPrepared reads the results in dir. It accepts them only as a whole, so
// that nothing is published if one of them is wrong.
func readPrepared(o *Options, dir string) (*prepared, error) {
	catalog, catalogErr := os.ReadFile(filepath.Join(dir, catalogFile))
	inv, invErr := os.ReadFile(filepath.Join(dir, inventoryFile))
	if err := errors.Join(catalogErr, invErr); errors.Is(err, fs.ErrNotExist) {
		return nil, errNotPrepared(o)
	} else if err != nil {
		return nil, err
	}
	list, err := os.ReadFile(filepath.Join(dir, manifestFile))
	if errors.Is(err, fs.ErrNotExist) {
		return nil, fmt.Errorf("the %s %s does not exist; run prepare again", o.Profile(), manifestFile)
	}
	if err != nil {
		return nil, err
	}

	var m manifest
	want := newManifest(o.Profile())
	if err := json.Unmarshal(list, &m); err != nil || m.Schema != want.Schema || m.Version != want.Version || m.DigestAlgorithm != want.DigestAlgorithm {
		return nil, fmt.Errorf("the %s %s is damaged or from another version of this command; run prepare again", o.Profile(), manifestFile)
	}
	if m.Profile != want.Profile {
		return nil, fmt.Errorf("the prepared files of the %s profile are those of %q; run prepare again", o.Profile(), m.Profile)
	}
	var problems content.Problems
	changed := func(name string) {
		problems.Add(fmt.Sprintf("prepared %s file %q", o.Profile(), name), "", "is not the one that prepare has written with the others; run prepare again")
	}
	if digestOf(catalog) != m.Catalog {
		changed(catalogFile)
	}
	if digestOf(inv) != m.Inventory {
		changed(inventoryFile)
	}
	if err := problems.Err(); err != nil {
		return nil, err // the shows are not known for sure
	}

	p := &prepared{catalog: &content.Catalog{}, inventory: &inventory.Inventory{}, feeds: map[string][]byte{}}
	if err := errors.Join(json.Unmarshal(catalog, p.catalog), json.Unmarshal(inv, p.inventory)); err != nil {
		return nil, err
	}
	for _, show := range p.catalog.Shows {
		body, err := os.ReadFile(feedFile(dir, show.ID))
		switch {
		case errors.Is(err, fs.ErrNotExist):
			problems.Add(fmt.Sprintf("show %q", show.ID), "", "its prepared %s feed does not exist; run prepare again", o.Profile())
		case err != nil:
			problems.Add(fmt.Sprintf("show %q", show.ID), "", "its prepared %s feed cannot be read: %v", o.Profile(), media.Cause(err))
		case digestOf(body) != m.Feeds[show.ID]:
			problems.Add(fmt.Sprintf("show %q", show.ID), "", "its prepared %s feed is not the one that prepare has written; run prepare again", o.Profile())
		}
		p.feeds[show.ID] = body
	}
	return p, problems.Err()
}

func errNotPrepared(o *Options) error {
	return fmt.Errorf("the %s catalog or inventory does not exist; run prepare first", o.Profile())
}
