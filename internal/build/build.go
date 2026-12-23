// Package build runs Hugo and connects its parsed content to validation, the
// media inventory and the checks of the finished site.
package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/routes"
)

// Names of generated files. The templates read the first two from
// build/podcasts/<profile>/, so the paths must match layouts/_partials.
const (
	outputDir     = "build/podcasts"
	catalogFile   = "catalog.json"
	inventoryFile = "inventory.json"
	publicDir     = "public"
	staticTemp    = "static-*"
	publicTemp    = "public-*"
)

// hugoDirectories hold files that Hugo publishes or parses by itself.
var hugoDirectories = []string{"archetypes", "assets", "build", "content", "data", "i18n", "layouts", "public", "resources", "static", "themes"}

// Options select a site and how to build it.
type Options struct {
	Site        string // site directory
	Hugo        string // Hugo executable
	Preview     bool   // include drafts, future and expired content
	BaseURL     string // overrides the configured base URL
	Environment string // Hugo environment
	Clock       string // RFC 3339 time for Hugo; empty means now
	MediaRoot   string // overrides the configured media root
	Log         io.Writer
}

// Profile returns the name of the output profile.
func (o *Options) Profile() string {
	if o.Preview {
		return "preview"
	}
	return "production"
}

func (o *Options) profileDir() string {
	return filepath.Join(o.Site, filepath.FromSlash(outputDir), o.Profile())
}

// Prepare validates the site and writes the catalog and the inventory. It
// removes the previous ones first, so a failure never leaves outdated files.
func Prepare(o *Options) error {
	dir := o.profileDir()
	if err := removePrepared(dir); err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	// An interrupted run may have left its temporary directories.
	entries, err := os.ReadDir(dir)
	if err != nil {
		return err
	}
	for _, e := range entries {
		for _, pattern := range []string{staticTemp, publicTemp} {
			// The pattern covers the name only: the path may contain brackets.
			if ok, err := filepath.Match(pattern, e.Name()); err != nil {
				return err
			} else if !ok {
				continue
			}
			if err := os.RemoveAll(filepath.Join(dir, e.Name())); err != nil {
				return err
			}
		}
	}
	if o.Clock == "" {
		o.Clock = time.Now().Format(time.RFC3339) // the same for all Hugo runs
	}

	// Without pages, Hugo writes only static files next to the catalog.
	static, err := os.MkdirTemp(dir, staticTemp)
	if err != nil {
		return err
	}
	defer os.RemoveAll(static)
	source, err := o.readCatalog(static)
	if err != nil {
		return err
	}
	result, err := content.Resolve(source, o.Preview)
	if err != nil {
		return err
	}
	for _, w := range result.Warnings {
		fmt.Fprintln(o.Log, "warning:", w)
	}

	inv, assetClaims, err := o.inventory(result)
	if err != nil {
		return err
	}
	staticClaims, err := claimStatic(static, inv, result.HomeFiles)
	if err != nil {
		return err
	}
	if conflicts := routes.Conflicts(slices.Concat(result.Claims, assetClaims, staticClaims)); len(conflicts) > 0 {
		return content.Problems(conflicts)
	}
	if err := writeJSON(filepath.Join(dir, catalogFile), result.Catalog); err != nil {
		return err
	}
	return writeJSON(filepath.Join(dir, inventoryFile), inv)
}

func removePrepared(dir string) error {
	for _, name := range []string{catalogFile, inventoryFile} {
		if err := os.Remove(filepath.Join(dir, name)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
	}
	return nil
}

func (o *Options) inventory(result *content.Result) (*inventory.Inventory, []routes.Claim, error) {
	var root *os.Root
	if len(result.Assets) > 0 {
		var err error
		if root, err = o.openMediaRoot(result.Settings.Media.Root); err != nil {
			return nil, nil, err
		}
		defer root.Close()
	}
	return inventory.Build(result, root)
}

// openMediaRoot confines all media access to one directory. A configured root
// must be inside the site; only the command line may point elsewhere.
func (o *Options) openMediaRoot(configured string) (*os.Root, error) {
	if o.MediaRoot != "" {
		return os.OpenRoot(o.MediaRoot)
	}
	invalid := func(reason string) error {
		return fmt.Errorf("site configuration: params.podcasts.media.root: %s", reason)
	}
	if err := media.CheckPath(configured); err != nil {
		return nil, invalid(err.Error())
	}
	if first, _, _ := strings.Cut(configured, "/"); slices.Contains(hugoDirectories, first) {
		return nil, invalid(fmt.Sprintf("%q is processed by Hugo; keep media in a separate directory", first))
	}
	site, err := os.OpenRoot(o.Site)
	if err != nil {
		return nil, err
	}
	defer site.Close()
	root, err := site.OpenRoot(filepath.FromSlash(configured))
	if err != nil {
		return nil, invalid(fmt.Sprintf("directory %q does not exist in the site directory or leads outside it", configured))
	}
	return root, nil
}

// claimStatic claims every static file. A static file may stand in for a local
// asset at the same path if the bytes are identical. Files bundled with a home
// page are in dir as well, but they are not static files.
func claimStatic(dir string, inv *inventory.Inventory, homeFiles map[string]bool) ([]routes.Claim, error) {
	assets := map[string]string{}
	for _, a := range inv.Assets {
		if a.Mode == inventory.Local {
			assets[a.Destination] = a.Digest
		}
	}
	files, err := listFiles(os.DirFS(dir))
	if err != nil {
		return nil, err
	}
	var claims []routes.Claim
	for _, f := range files {
		if filepath.Base(f.path) == catalogOutput || homeFiles[f.path] {
			continue
		}
		if want, ok := assets[f.path]; ok {
			info, err := media.DigestFile(filepath.Join(dir, filepath.FromSlash(f.path)))
			if err != nil {
				return nil, err
			}
			if info.Digest == want {
				continue
			}
		}
		claims = append(claims, routes.Claim{Path: f.path, Owner: fmt.Sprintf("static file %q", f.path)})
	}
	return claims, nil
}

// Build prepares, renders and verifies the site. The finished site replaces
// the previous one only if every step succeeds. It returns its directory.
func Build(o *Options) (_ string, err error) {
	if err := Prepare(o); err != nil {
		return "", err
	}
	defer func() {
		if err != nil {
			// Nobody should publish media for a site that failed its checks.
			err = errors.Join(err, removePrepared(o.profileDir()))
		}
	}()
	next, err := os.MkdirTemp(o.profileDir(), publicTemp)
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(next)
	if err := os.Chmod(next, 0o755); err != nil {
		return "", err
	}
	if err := o.render(next); err != nil {
		return "", err
	}
	if err := verifyOutput(o, next); err != nil {
		return "", err
	}
	public := filepath.Join(o.profileDir(), publicDir)
	if err := os.RemoveAll(public); err != nil {
		return "", err
	}
	return public, os.Rename(next, public)
}

// Serve prepares a preview and runs Hugo's development server.
func Serve(o *Options, port int) error {
	o.Preview = true
	if o.Environment == "" && os.Getenv("HUGO_ENVIRONMENT") == "" && os.Getenv("HUGO_ENV") == "" {
		// The default of Hugo's server. Prepare must read the same configuration.
		o.Environment = "development"
	}
	if o.BaseURL == "" {
		configured, err := o.siteConfig()
		if err != nil {
			return err
		}
		u, err := url.Parse(configured.BaseURL)
		if err != nil {
			return errors.New("site configuration: baseURL: is not a valid URL")
		}
		o.BaseURL = fmt.Sprintf("http://localhost:%d/%s", port, strings.TrimPrefix(u.Path, "/"))
	}
	if err := Prepare(o); err != nil {
		return err
	}
	return o.runServer(port)
}

func writeJSON(name string, value any) error {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	e.SetIndent("", "  ")
	if err := e.Encode(value); err != nil {
		return err
	}
	temporary := name + ".tmp"
	if err := os.WriteFile(temporary, b.Bytes(), 0o644); err != nil {
		return err
	}
	return os.Rename(temporary, name)
}

func readJSON(name string, target any) error {
	b, err := os.ReadFile(name)
	if err != nil {
		return err
	}
	return json.Unmarshal(b, target)
}

type file struct {
	path string // slash-separated, relative
	size int64
}

// listFiles returns all regular files in lexical order.
func listFiles(fsys fs.FS) ([]file, error) {
	var files []file
	err := fs.WalkDir(fsys, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil || !d.Type().IsRegular() {
			return err
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		files = append(files, file{path: p, size: info.Size()})
		return nil
	})
	return files, err
}
