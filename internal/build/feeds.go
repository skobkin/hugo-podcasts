package build

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"slices"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/feed"
	"git.skobk.in/skobkin/hugo-podcasts/internal/feedcheck"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

// feedFile is the prepared feed of a show in the directory of a run or profile.
func feedFile(dir, show string) string { return filepath.Join(dir, feedsDir, show+".xml") }

// prepareFeeds writes the finished feeds next to the catalog. They are made
// before the site is rendered, so that every way to publish it can compare the
// output with them. The catalog and the inventory must be in dir already. It
// returns the feeds by show ID.
func (o *Options) prepareFeeds(config *siteConfig, dir string, catalog *content.Catalog, inv *inventory.Inventory, chapters map[string][]tracks.Chapter) (map[string][]byte, error) {
	if len(catalog.Shows) == 0 {
		return nil, nil
	}
	texts, err := o.readTexts(config, dir)
	if err != nil {
		return nil, err
	}
	feeds, warnings, err := feed.Build(feed.Input{
		Catalog: catalog, Inventory: inv, Texts: texts, Chapters: chapters,
		CanonifyURLs: config.CanonifyURLs, RelativeURLs: config.RelativeURLs, Serving: o.serving,
	})
	if err != nil {
		return nil, err
	}
	o.warn(warnings)
	if err := os.Mkdir(filepath.Join(dir, feedsDir), 0o755); err != nil {
		return nil, err
	}
	for show, body := range feeds {
		if err := os.WriteFile(feedFile(dir, show), body, 0o644); err != nil {
			return nil, err
		}
	}
	return feeds, nil
}

// readTexts lets Hugo render the content of all podcast pages, with the same
// shortcodes and hooks as in the site. Whatever else this run publishes, such as
// processed images, is thrown away: the site gets it when it is rendered.
func (o *Options) readTexts(config *siteConfig, dir string) (map[string]feed.Text, error) {
	destination, err := os.MkdirTemp(dir, "texts-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(destination)
	name, err := o.renderFormat(config, textsFormat, "render the texts of the feeds", destination)
	if err != nil {
		return nil, err
	}
	texts := map[string]feed.Text{}
	err = takeFiles(destination, name, func(b []byte) error {
		var pages []struct {
			Path, File, Language string
			HTML, Description    []byte // Base64 in JSON
		}
		if err := json.Unmarshal(b, &pages); err != nil {
			return fmt.Errorf("unexpected texts from hugo: %w", err)
		}
		for _, p := range pages {
			texts[p.Language+":"+p.Path] = feed.Text{
				Owner: content.PageName(p.File, p.Path, p.Language), HTML: string(p.HTML), Description: string(p.Description),
			}
		}
		return nil
	})
	return texts, err
}

// publishFeeds puts the prepared feeds at their public paths. A file that is
// already there stays as it is, and is an error unless it has the same bytes.
func (p *publication) publishFeeds(prepared *prepared) error {
	for _, show := range prepared.catalog.Shows {
		body := prepared.feeds[show.ID]
		name := filepath.FromSlash(show.Feed.Path)
		failed := func(err error) error {
			return fmt.Errorf("show %q: cannot write its feed to output file %q: %w", show.ID, show.Feed.Path, media.Cause(err))
		}
		switch info, err := p.output.Lstat(name); {
		case err == nil:
			var old []byte
			if info.Mode().IsRegular() && info.Size() == int64(len(body)) {
				if old, err = p.output.ReadFile(name); err != nil {
					return fmt.Errorf("show %q: cannot read output file %q: %w", show.ID, show.Feed.Path, media.Cause(err))
				}
			}
			if !bytes.Equal(old, body) {
				p.problems.Add(fmt.Sprintf("show %q", show.ID), "", "output file %q occupies the path reserved for its feed%s", show.Feed.Path, p.outdated)
			}
			continue
		case !errors.Is(err, fs.ErrNotExist):
			return failed(err)
		}
		if err := p.output.MkdirAll(filepath.FromSlash(path.Dir(show.Feed.Path)), 0o755); err != nil {
			return failed(err)
		}
		f, err := p.output.OpenFile(name, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
		if err != nil {
			return failed(err)
		}
		_, err = f.Write(body)
		if err = errors.Join(err, f.Close()); err != nil {
			return errors.Join(failed(err), media.Cause(p.output.Remove(name)))
		}
	}
	return nil
}

// checkFeed compares the published feed with the prepared one. If they are equal,
// it checks what the published file says against the catalog and the inventory,
// so that a mistake of the writer does not pass with both.
func (v *verifier) checkFeed(checker *feedcheck.Checker, show content.Show, want []byte) error {
	owner := fmt.Sprintf("show %q", show.ID)
	size, ok := v.sizes[show.Feed.Path]
	if !ok {
		v.problems.Add(owner, "", "its feed %q is missing; feeds are published by \"podcasts build\", or by \"podcasts copy-media\" after hugo", show.Feed.Path)
		return nil
	}
	var got []byte
	if size == int64(len(want)) {
		var err error
		if got, err = os.ReadFile(filepath.Join(v.public, filepath.FromSlash(show.Feed.Path))); err != nil {
			return err
		}
	}
	if !bytes.Equal(got, want) {
		v.problems.Add(owner, "", "output file %q occupies the path reserved for its feed, but is not the feed that was prepared", show.Feed.Path)
		return nil
	}
	v.problems = append(v.problems, checker.Check(&show, got)...)
	return nil
}

// checkOldFeeds finds feeds of removed shows and at earlier feed paths. Apps that
// still read them would never see another episode.
func (v *verifier) checkOldFeeds(catalog *content.Catalog) error {
	current := map[string]bool{}
	for _, show := range catalog.Shows {
		current[show.Feed.Path] = true
	}
	for _, p := range slices.Sorted(maps.Keys(v.sizes)) {
		if current[p] {
			continue
		}
		f, err := os.Open(filepath.Join(v.public, filepath.FromSlash(p)))
		if err != nil {
			return err
		}
		old, err := feed.IsGenerated(f)
		f.Close()
		if err != nil {
			return err
		}
		if old {
			v.problems.Add(fmt.Sprintf("output file %q", p), "", "is a feed that this module has written, but no show has its feed there; remove it, for example with \"hugo --cleanDestinationDir\"")
		}
	}
	return nil
}
