package build

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

// publication copies the local assets of one inventory into one output
// directory. All reads are confined to the media root and all writes to the
// output directory. It never opens an existing file for writing, so a file that
// the output shares with the previous site cannot change.
type publication struct {
	source, output *os.Root
	// previous is the site that will be replaced, and link makes one of its
	// files appear in output without copying it. Both are nil without reuse.
	previous *os.Root
	link     func(destination string) error
	perm     fs.FileMode // of a new file, which depends on the umask

	rerun    string // what to do if a source has changed
	outdated string // what to do about an existing file, appended to the message

	problems content.Problems
	digests  map[string]string // of published files, by output path

	copied, unchanged int
	bytes             int64
}

// publishBuilt adds the feeds and the local assets to the site that a run has
// rendered. Media files that the current site already has are linked, so that a large archive does not
// need a second copy on disk while both sites exist.
func (o *Options) publishBuilt(dir, public string) (map[string]string, error) {
	p := &publication{rerun: "run the command again"}
	profile, err := os.OpenRoot(o.profileDir())
	if err != nil {
		return nil, err
	}
	defer profile.Close()
	// There is no previous site at the first build.
	if previous, err := profile.OpenRoot(publicDir); err == nil {
		defer previous.Close()
		next := path.Join(filepath.Base(dir), publicDir)
		// Written by this run in the same way as the files of the site.
		sample, err := os.Stat(filepath.Join(dir, inventoryFile))
		if err != nil {
			return nil, err
		}
		p.previous, p.perm = previous, sample.Mode().Perm()
		p.link = func(destination string) error {
			return profile.Link(path.Join(publicDir, destination), path.Join(next, destination))
		}
	}
	if err := o.publish(p, dir, public); err != nil {
		return nil, err
	}
	return p.digests, nil
}

// CopyMedia adds the feeds and the local assets to a site that Hugo rendered some time after
// Prepare. It never overwrites a file.
func CopyMedia(o *Options, public string) error {
	if !exists(o.profileDir()) {
		return errNotPrepared(o)
	}
	unlock, err := o.lockProfile()
	if err != nil {
		return err
	}
	defer unlock()
	return o.publish(&publication{
		rerun:    "run prepare again",
		outdated: `; delete it, or render the site again with "hugo --cleanDestinationDir"`,
	}, o.profileDir(), public)
}

// publish copies the feeds in dir and what its inventory lists as local. The
// media root is never listed: the inventory alone says what is published.
func (o *Options) publish(p *publication, dir, public string) error {
	prepared, err := readPrepared(o, dir)
	if err != nil {
		return err
	}
	catalog, inv := prepared.catalog, prepared.inventory
	if p.output, err = os.OpenRoot(public); err != nil {
		return fmt.Errorf("cannot open the rendered site: %w", media.Cause(err))
	}
	defer p.output.Close()
	if len(catalog.Shows) == 0 {
		return nil // so there are no assets either
	}

	// Name conflicts are reported by name before they turn into file errors.
	files, err := listFiles(p.output.FS())
	if err != nil {
		return fmt.Errorf("cannot read the rendered site: %w", err)
	}
	names := newVerifier(public, files)
	names.checkNames(catalog, inv)
	if err := names.problems.Err(); err != nil {
		return err
	}

	if err := p.publishFeeds(prepared); err != nil {
		return err
	}
	var assets []inventory.Asset
	for _, a := range inv.Assets {
		if a.Mode == inventory.Local {
			assets = append(assets, a)
		}
	}
	if len(assets) == 0 {
		return p.problems.Err()
	}
	if p.source, err = o.openMediaRoot(catalog.MediaRoot); err != nil {
		return err
	}
	defer p.source.Close()
	p.digests = map[string]string{}
	for _, a := range assets {
		if err := p.publish(a); err != nil {
			return err
		}
	}
	if err := p.problems.Err(); err != nil {
		return err
	}
	noun := "files"
	if len(assets) == 1 {
		noun = "file"
	}
	fmt.Fprintf(o.Log, "local media: %d %s (%s), %d copied, %d unchanged\n", len(assets), noun, formatSize(p.bytes), p.copied, p.unchanged)
	return nil
}

// publish puts one asset at its destination. Problems of the asset are
// collected; the error is for failures that would affect all of them.
func (p *publication) publish(a inventory.Asset) error {
	owner := inventory.Owner(a.Ref)
	name := filepath.FromSlash(a.Destination)

	// Also a file that needs no copy must still be what the author has.
	src, info, err := media.Open(p.source, a.Source)
	if errors.Is(err, fs.ErrNotExist) {
		p.problems.Add(owner, "", "media file %q has disappeared since the inventory was prepared; %s", a.Source, p.rerun)
		return nil
	}
	if err != nil {
		p.problems.Add(owner, "", "media file %q cannot be opened below the media root: %v", a.Source, media.Cause(err))
		return nil
	}
	defer src.Close()
	if info.Size() != a.Size {
		p.changed(a) // known without reading gigabytes
		return nil
	}

	// Hugo may have written the file already, for example from a static mount.
	switch _, err := p.output.Lstat(name); {
	case err == nil:
		same, err := holds(p.output, a)
		if err != nil {
			return fmt.Errorf("%s: cannot read output file %q: %w", owner, a.Destination, media.Cause(err))
		}
		if !same {
			p.problems.Add(owner, "", "output file %q has different contents%s", a.Destination, p.outdated)
			return nil
		}
		return p.keep(a, src)
	case !errors.Is(err, fs.ErrNotExist):
		p.problems.Add(owner, "", "output file %q cannot be written: %v", a.Destination, media.Cause(err))
		return nil
	}

	if err := p.output.MkdirAll(filepath.FromSlash(path.Dir(a.Destination)), 0o755); err != nil {
		return fmt.Errorf("%s: cannot create the directory of output file %q: %w", owner, a.Destination, media.Cause(err))
	}
	if p.reuse(a) {
		return p.keep(a, src)
	}
	dst, err := p.output.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return fmt.Errorf("%s: cannot create output file %q: %w", owner, a.Destination, media.Cause(err))
	}
	written, err := media.CopyAtMost(dst, src, a.Size+1)
	if err != nil {
		err = media.Cause(err)
		dst.Close()
	} else {
		err = media.Cause(dst.Close())
	}
	if err == nil && written.Size == a.Size && written.Digest == a.Digest {
		p.done(a, &p.copied)
		return nil
	}
	removed := p.output.Remove(name)
	if err != nil {
		return errors.Join(fmt.Errorf("%s: cannot copy media file %q to output file %q: %w", owner, a.Source, a.Destination, err), media.Cause(removed))
	}
	p.changed(a)
	return media.Cause(removed)
}

// keep accepts a file that the output already has, if its source still has the
// same bytes. Only reading the source shows that.
func (p *publication) keep(a inventory.Asset, src io.Reader) error {
	same, err := matches(src, a)
	if err != nil {
		return fmt.Errorf("%s: cannot read media file %q: %w", inventory.Owner(a.Ref), a.Source, media.Cause(err))
	}
	if same {
		p.done(a, &p.unchanged)
	} else {
		p.changed(a)
	}
	return nil
}

func (p *publication) changed(a inventory.Asset) {
	p.problems.Add(inventory.Owner(a.Ref), "", "media file %q has changed since the inventory was prepared; %s", a.Source, p.rerun)
}

// reuse links the file of the previous site into the output. Equal sizes and
// modification times prove nothing, so the bytes are read. A link also has the
// permissions of the old file, so they must be right already. It reports whether
// the output now holds the asset; otherwise nothing is left at its destination.
func (p *publication) reuse(a inventory.Asset) bool {
	if p.previous == nil {
		return false
	}
	name := filepath.FromSlash(a.Destination)
	info, err := p.previous.Lstat(name)
	if err != nil || info.Mode() != p.perm || info.Size() != a.Size || p.link(a.Destination) != nil {
		return false
	}
	if same, err := holds(p.output, a); err == nil && same {
		return true
	}
	// If this fails, creating the file fails and reports it.
	_ = p.output.Remove(name)
	return false
}

func (p *publication) done(a inventory.Asset, counter *int) {
	p.digests[a.Destination] = a.Digest
	p.bytes += a.Size
	*counter++
}

// holds reports whether the asset is at its destination, as a regular file.
func holds(root *os.Root, a inventory.Asset) (bool, error) {
	info, err := root.Lstat(filepath.FromSlash(a.Destination))
	if err != nil || !info.Mode().IsRegular() || info.Size() != a.Size {
		return false, err
	}
	f, _, err := media.Open(root, a.Destination)
	if err != nil {
		return false, err
	}
	defer f.Close()
	return matches(f, a)
}

// matches reports whether r has exactly the bytes of the asset.
func matches(r io.Reader, a inventory.Asset) (bool, error) {
	got, err := media.CopyAtMost(io.Discard, r, a.Size+1)
	return got.Size == a.Size && got.Digest == a.Digest, err
}

// formatSize writes a number of bytes with a decimal unit.
func formatSize(n int64) string {
	if n < 1000 {
		return fmt.Sprintf("%d B", n)
	}
	value, unit := float64(n)/1000, 0
	for value >= 999.95 && unit < 3 { // would be written as 1000.0
		value, unit = value/1000, unit+1
	}
	return fmt.Sprintf("%.1f %s", value, []string{"kB", "MB", "GB", "TB"}[unit])
}
