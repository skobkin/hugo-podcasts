package artifact

import (
	"encoding/json/v2"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	catalog "git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

// OpenMediaRoot returns the directory that all media is read from. An override
// is relative to the working directory and may point anywhere. Otherwise the
// root comes from the catalog next to the inventory and must be inside site.
func OpenMediaRoot(site, override, inventoryFile string) (*os.Root, error) {
	// Opening a named pipe would block, so look first.
	if override != "" {
		if info, err := os.Stat(override); err == nil && !info.IsDir() {
			return nil, fmt.Errorf("media root %q is not a directory", override)
		}
		return os.OpenRoot(override)
	}
	name := filepath.Join(filepath.Dir(inventoryFile), "catalog.json")
	configured, err := mediaRoot(name)
	if err == nil {
		var root *os.Root
		if root, err = openInside(site, configured); err == nil {
			return root, nil
		}
	}
	return nil, fmt.Errorf("cannot take the media root from %q: %w; pass --media-root", name, err)
}

func mediaRoot(name string) (string, error) {
	b, err := readFile(name)
	if err != nil {
		return "", media.Cause(err)
	}
	var c catalog.Catalog
	if err := json.Unmarshal(b, &c); err != nil {
		return "", errors.New("it is not a valid catalog")
	}
	if c.Schema != catalog.CatalogSchema || c.Version != catalog.CatalogVersion || c.Profile != production {
		return "", fmt.Errorf("it is not a %s catalog of version %d", production, catalog.CatalogVersion)
	}
	return c.MediaRoot, nil
}

// openInside opens a directory which must not lead outside site.
func openInside(site, configured string) (*os.Root, error) {
	if err := media.CheckSource(configured); err != nil {
		return nil, fmt.Errorf("mediaRoot: %w", err)
	}
	s, err := os.OpenRoot(site)
	if err != nil {
		return nil, err
	}
	defer s.Close()
	name := filepath.FromSlash(configured)
	if info, err := s.Stat(name); err == nil && info.IsDir() {
		if root, err := s.OpenRoot(name); err == nil {
			return root, nil
		}
	}
	return nil, fmt.Errorf("directory %q does not exist in the site directory or leads outside it", configured)
}
