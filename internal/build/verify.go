package build

import (
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/feedcheck"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/routes"
)

const creditsIndex = "the credits index" // in diagnostics

// Verify checks a site that was rendered some time after Prepare. In addition
// to the output, it checks that the media files are still the same.
func Verify(o *Options, public string) error {
	if !exists(o.profileDir()) {
		return errNotPrepared(o)
	}
	unlock, err := o.lockProfile()
	if err != nil {
		return err
	}
	defer unlock()
	if err := verifySources(o); err != nil {
		return err
	}
	return verifyOutput(o, o.profileDir(), public, nil)
}

func verifySources(o *Options) error {
	p, err := readPrepared(o, o.profileDir())
	if err != nil || len(p.inventory.Assets) == 0 {
		return err
	}
	root, err := o.openMediaRoot(p.catalog.MediaRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	var problems content.Problems
	for _, a := range p.inventory.Assets {
		info, err := media.Inspect(root, a.Source, a.MIMEType)
		if err != nil {
			problems.Add(inventory.Owner(a.Ref), "", "%v", err)
		} else if info.Size != a.Size || info.Digest != a.Digest {
			problems.Add(inventory.Owner(a.Ref), "", "media file %q has changed since the inventory was prepared; run prepare again", a.Source)
		}
	}
	return problems.Err()
}

// verifyOutput compares a rendered site with the catalog and inventory in dir.
// It finds problems that are only visible in the output: missing podcast pages,
// missing or overwritten assets, links and files that should not be public. It
// also checks what the published feeds say.
// digests holds those of output files that are already known; it may be nil.
func verifyOutput(o *Options, dir, public string, digests map[string]string) error {
	prepared, err := readPrepared(o, dir)
	if err != nil {
		return err
	}
	catalog, inv := prepared.catalog, prepared.inventory
	files, err := listFiles(os.DirFS(public))
	if err != nil {
		return fmt.Errorf("cannot read the rendered site: %w", err)
	}
	v := newVerifier(public, files)
	checker := feedcheck.New(catalog, inv)
	maps.Copy(v.digests, digests)
	if err := v.checkLinks(); err != nil {
		return fmt.Errorf("cannot read the rendered site: %w", err)
	}

	for _, show := range catalog.Shows {
		v.checkPages(catalog.BaseURL, fmt.Sprintf("show %q", show.ID), show.Pages)
		for _, e := range show.Episodes {
			v.checkPages(catalog.BaseURL, fmt.Sprintf("episode %q of show %q", e.ID, show.ID), e.Pages)
		}
		for _, c := range companions(show) {
			v.checkPages(catalog.BaseURL, c.owner, c.pages)
		}
		if err := v.checkFeed(checker, show, prepared.feeds[show.ID]); err != nil {
			return err
		}
	}
	if catalog.CreditsIndex != nil {
		v.checkPages(catalog.BaseURL, creditsIndex, catalog.CreditsIndex.Pages)
	}
	if err := v.checkOldFeeds(catalog); err != nil {
		return err
	}
	v.checkNames(catalog, inv)
	for _, a := range inv.Assets {
		if a.Mode != inventory.Local {
			continue
		}
		if _, ok := v.sizes[a.Destination]; !ok {
			v.problems.Add(inventory.Owner(a.Ref), "", "output file %q is missing; local files are published by \"podcasts build\", or by \"podcasts copy-media\" after hugo", a.Destination)
		} else if digest, err := v.digest(a.Destination); err != nil {
			return err
		} else if digest != a.Digest || v.sizes[a.Destination] != a.Size {
			v.problems.Add(inventory.Owner(a.Ref), "", "output file %q has different contents", a.Destination)
		}
	}
	if err := v.checkPrivate(o, dir, catalog, inv); err != nil {
		return err
	}
	return v.problems.Err()
}

type verifier struct {
	public   string
	problems content.Problems
	sizes    map[string]int64  // by output path
	digests  map[string]string // by output path, computed on demand
}

func newVerifier(public string, files []file) *verifier {
	v := &verifier{public: public, sizes: map[string]int64{}, digests: map[string]string{}}
	for _, f := range files {
		v.sizes[f.path] = f.size
	}
	return v
}

// checkLinks rejects symbolic links: a published site must not depend on files
// outside it. The output directory itself may be a link.
func (v *verifier) checkLinks() error {
	return fs.WalkDir(os.DirFS(v.public), ".", func(p string, d fs.DirEntry, err error) error {
		if err == nil && d.Type()&fs.ModeSymlink != 0 {
			v.problems = append(v.problems, fmt.Sprintf("output file %q is a symbolic link; the published site must be self-contained", p))
		}
		return err
	})
}

func (v *verifier) digest(p string) (string, error) {
	if d, ok := v.digests[p]; ok {
		return d, nil
	}
	info, err := media.DigestFile(filepath.Join(v.public, filepath.FromSlash(p)))
	v.digests[p] = info.Digest
	return info.Digest, err
}

func (v *verifier) checkPages(base, owner string, pages map[string]content.Page) {
	for language, page := range pages {
		rel, ok := routes.Relative(base, page.URL)
		if !ok {
			continue
		}
		if _, ok := v.sizes[routes.OutputFile(rel)]; !ok {
			v.problems.Add(owner, "", "the page for language %q was not rendered at %q", language, routes.OutputFile(rel))
		}
	}
}

// companion is one of the other pages of a show, in all its languages.
type companion struct {
	owner string // in diagnostics
	pages map[string]content.Page
}

func companions(show content.Show) []companion {
	var out []companion
	for _, c := range []struct {
		name string
		set  *content.PageSet
	}{
		{"the archive", show.Archive},
		{"the links", show.Links},
		{"the follow instructions", show.Follow},
	} {
		if c.set != nil {
			out = append(out, companion{fmt.Sprintf("%s of show %q", c.name, show.ID), c.set.Pages})
		}
	}
	return out
}

// checkNames compares the paths of all output files with those of podcast pages,
// feeds and local assets. It finds names that only some file systems and servers
// keep apart, and files in the way of a directory. Prepare has done the same for
// the files it knows of, but not for bundled files and processed resources.
func (v *verifier) checkNames(catalog *content.Catalog, inv *inventory.Inventory) {
	owners := map[string]string{}
	pages := func(owner string, pages map[string]content.Page) {
		for _, page := range pages {
			if rel, ok := routes.Relative(catalog.BaseURL, page.URL); ok {
				owners[routes.OutputFile(rel)] = "a page of " + owner
			}
		}
	}
	for _, show := range catalog.Shows {
		pages(fmt.Sprintf("show %q", show.ID), show.Pages)
		owners[show.Feed.Path] = fmt.Sprintf("the feed of show %q", show.ID)
		for _, e := range show.Episodes {
			pages(fmt.Sprintf("episode %q of show %q", e.ID, show.ID), e.Pages)
		}
		for _, c := range companions(show) {
			pages(c.owner, c.pages)
		}
	}
	if catalog.CreditsIndex != nil {
		pages(creditsIndex, catalog.CreditsIndex.Pages)
	}
	for _, a := range inv.Assets {
		if a.Mode == inventory.Local {
			owners[a.Destination] = inventory.Owner(a.Ref)
		}
	}
	claims := make([]routes.Claim, 0, len(owners)+len(v.sizes))
	for p, owner := range owners {
		claims = append(claims, routes.Claim{Path: p, Owner: owner, Podcast: true})
	}
	for p := range v.sizes {
		if _, ok := owners[p]; !ok {
			claims = append(claims, routes.Claim{Path: p, Owner: "an output file"})
		}
	}
	v.problems = append(v.problems, routes.Conflicts(claims)...)
}

// checkPrivate looks for output files with the same bytes as an S3 asset, an
// unselected file from the media root, the catalog, the inventory or the
// manifest. Sizes are compared first, so large files are read only if a leak is
// likely.
func (v *verifier) checkPrivate(o *Options, dir string, catalog *content.Catalog, inv *inventory.Inventory) error {
	bySize := map[int64][]string{}
	for p, size := range v.sizes {
		if size > 0 {
			bySize[size] = append(bySize[size], p)
		}
	}
	published := map[string]string{}       // output path to digest
	local := map[string]bool{}             // sources
	remote := map[string]inventory.Asset{} // S3 assets by source
	for _, a := range inv.Assets {
		if a.Mode == inventory.Local {
			published[a.Destination] = a.Digest
			local[a.Source] = true
		} else {
			remote[a.Source] = a
		}
	}
	check := func(size int64, name string, digest func() (string, error)) error {
		if len(bySize[size]) == 0 {
			return nil
		}
		private, err := digest()
		if err != nil {
			return err
		}
		for _, p := range bySize[size] {
			d, err := v.digest(p)
			if err != nil {
				return err
			}
			if d == private && published[p] != d {
				v.problems.Add(fmt.Sprintf("output file %q", p), "", "publishes %s, which must not be in the site output", name)
			}
		}
		return nil
	}

	for _, name := range []string{catalogFile, inventoryFile, manifestFile} {
		info, err := media.DigestFile(filepath.Join(dir, name))
		if err != nil {
			return err
		}
		if err := check(info.Size, "the internal "+name, func() (string, error) { return info.Digest, nil }); err != nil {
			return err
		}
	}
	if o.MediaRoot == "" && !exists(filepath.Join(o.Site, filepath.FromSlash(catalog.MediaRoot))) {
		return nil // a site without media
	}
	root, err := o.openMediaRoot(catalog.MediaRoot)
	if err != nil {
		return err
	}
	defer root.Close()
	sources, err := listFiles(root.FS())
	if err != nil {
		return fmt.Errorf("cannot list the media root: %w", err)
	}
	for _, s := range sources {
		if local[s.path] {
			continue
		}
		err := check(s.size, fmt.Sprintf("media file %q", s.path), func() (string, error) {
			if a, ok := remote[s.path]; ok && a.Size == s.size {
				return a.Digest, nil // large files are not read again
			}
			info, err := media.Inspect(root, s.path, "")
			return info.Digest, err
		})
		if err != nil {
			return err
		}
	}
	return nil
}
