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
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/routes"
)

// Names of generated files. Templates read the first two, by default from
// build/podcasts/<profile>/, so the paths must match layouts/_partials.
const (
	outputDir     = "build/podcasts"
	catalogFile   = "catalog.json"
	inventoryFile = "inventory.json"
	publicDir     = "public"
	previousDir   = "public.previous" // exists only while public is replaced
	staticDir     = "static"          // copy of the static files, never published
	runTemp       = "run-*"           // results of a run until they are complete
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

	dataDir string // where templates find the data of this run, relative to Site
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
	return o.run(func(dir string) error { return o.prepare(dir) })
}

// Build prepares, renders and verifies the site. The finished site replaces
// the previous one only if every step succeeds. It returns its directory.
func Build(o *Options) (string, error) {
	err := o.run(func(dir string) error {
		if err := o.prepare(dir); err != nil {
			return err
		}
		public := filepath.Join(dir, publicDir)
		if err := os.Mkdir(public, 0o755); err != nil {
			return err
		}
		if err := o.render(public); err != nil {
			return err
		}
		if err := checkStatic(filepath.Join(dir, staticDir), public); err != nil {
			return err
		}
		digests, err := o.publishBuilt(dir, public)
		if err != nil {
			return err
		}
		return verifyOutput(o, dir, public, digests)
	})
	if err != nil {
		return "", err
	}
	return filepath.Join(o.profileDir(), publicDir), nil
}

// run executes one operation that replaces results of the profile. Operations
// on one profile run one after another. Each works in its own directory, whose
// contents become the results only if work succeeds.
func (o *Options) run(work func(dir string) error) error {
	profile := o.profileDir()
	unlock, err := o.lockProfile()
	if err != nil {
		return err
	}
	defer unlock()
	if err := os.MkdirAll(profile, 0o755); err != nil {
		return err
	}
	if err := cleanUp(profile); err != nil {
		return err
	}
	dir, err := os.MkdirTemp(profile, runTemp)
	if err != nil {
		return err
	}
	defer os.RemoveAll(dir)
	o.dataDir = path.Join(outputDir, o.Profile(), filepath.Base(dir))
	defer func() { o.dataDir = "" }()
	if err := work(dir); err != nil {
		return err
	}
	return install(dir, profile)
}

// prepare writes the catalog, the inventory and a copy of the static files.
func (o *Options) prepare(dir string) error {
	if o.Clock == "" {
		o.Clock = time.Now().Format(time.RFC3339) // the same for all Hugo runs
	}
	// Without pages, Hugo writes only static files next to the catalog.
	static := filepath.Join(dir, staticDir)
	source, err := o.readCatalog(static)
	if err != nil {
		return err
	}
	if slices.ContainsFunc(source.Pages, func(p content.SourcePage) bool { return p.Kind == "home" && len(p.Resources) > 0 }) {
		// Files bundled with a home page came along and may have replaced
		// static files.
		if err := os.RemoveAll(static); err != nil {
			return err
		}
		// Hugo creates it only if there are static files.
		if err := os.Mkdir(static, 0o755); err != nil {
			return err
		}
		if err := o.copyStatic(static); err != nil {
			return err
		}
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
	staticClaims, err := claimStatic(static, inv)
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
	if err := media.CheckSource(configured); err != nil {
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
// asset at the same path if the bytes are identical.
func claimStatic(dir string, inv *inventory.Inventory) ([]routes.Claim, error) {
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

// checkStatic compares the rendered site with the static files alone. A
// difference means that Hugo has written another file to the same path: a file
// of a page bundle, a processed resource or a page that is not in the catalog.
func checkStatic(static, public string) error {
	files, err := listFiles(os.DirFS(static))
	if err != nil {
		return err
	}
	var problems content.Problems
	for _, f := range files {
		same, err := sameFile(filepath.Join(static, filepath.FromSlash(f.path)), filepath.Join(public, filepath.FromSlash(f.path)))
		if err != nil {
			return err
		}
		if !same {
			problems.Add(fmt.Sprintf("static file %q", f.path), "", "Hugo also writes another file to output path %q, such as a file bundled with a page or a generated 404.html or robots.txt; rename or remove one of them", "/"+f.path)
		}
	}
	return problems.Err()
}

// sameFile reports whether b exists and has the contents of a. Sizes are
// compared first; equal sizes and modification times prove nothing.
func sameFile(a, b string) (bool, error) {
	infoA, err := os.Stat(a)
	if err != nil {
		return false, err
	}
	infoB, err := os.Stat(b)
	if errors.Is(err, fs.ErrNotExist) {
		return false, nil
	}
	if err != nil || infoA.Size() != infoB.Size() {
		return false, err
	}
	digestA, errA := media.DigestFile(a)
	digestB, errB := media.DigestFile(b)
	return digestA == digestB, errors.Join(errA, errB)
}

// Serve prepares a preview and runs Hugo's development server. The server reads
// its data for as long as it runs, so it has its own directory, which no other
// command changes.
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
	name := fmt.Sprintf("serve-%d", port)
	dir := filepath.Join(o.Site, filepath.FromSlash(outputDir), name)
	if err := os.MkdirAll(filepath.Dir(dir), 0o755); err != nil {
		return err
	}
	lock, err := tryLock(dir + lockSuffix)
	if err != nil {
		return err
	}
	if lock == nil {
		return fmt.Errorf("another server for this site already uses port %d", port)
	}
	defer lock.Close()
	if err := os.RemoveAll(dir); err != nil {
		return err
	}
	if err := os.Mkdir(dir, 0o755); err != nil {
		return err
	}
	o.dataDir = path.Join(outputDir, name)
	if err := o.prepare(dir); err != nil {
		return errors.Join(err, os.RemoveAll(dir))
	}
	if err := os.RemoveAll(filepath.Join(dir, staticDir)); err != nil {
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
	return os.WriteFile(name, b.Bytes(), 0o644)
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
