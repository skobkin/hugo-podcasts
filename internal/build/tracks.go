package build

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/internal/tracks"
)

// maxTrackSize limits what is read into memory. A complete transcript of a day
// has a few megabytes, so a larger file is a mistake.
const maxTrackSize = 64 << 20

// trackReader checks the chapters and transcripts of all episodes. A shared file
// is checked for each episode that uses it, because their durations differ. No
// file stays in memory, since an archive can have many long transcripts.
type trackReader struct {
	root     *os.Root
	assets   map[string]inventory.Asset
	chapters map[string][]tracks.Chapter

	problems, warnings content.Problems
}

// readTracks returns the chapters by asset reference. It reads the same bytes
// that the inventory describes, or fails.
func (o *Options) readTracks(catalog *content.Catalog, inv *inventory.Inventory) (map[string][]tracks.Chapter, error) {
	r := &trackReader{assets: map[string]inventory.Asset{}, chapters: map[string][]tracks.Chapter{}}
	for _, a := range inv.Assets {
		if a.Kind == media.Chapters || a.Kind == media.Transcript {
			r.assets[a.Ref] = a
		}
	}
	if len(r.assets) == 0 {
		return nil, nil
	}
	var err error
	if r.root, err = o.openMediaRoot(catalog.MediaRoot); err != nil {
		return nil, err
	}
	defer r.root.Close()
	for _, show := range catalog.Shows {
		for _, e := range show.Episodes {
			r.episode(fmt.Sprintf("episode %q of show %q", e.ID, show.ID), e)
		}
	}
	if err := r.problems.Err(); err != nil {
		return nil, err
	}
	o.warn(r.warnings)
	return r.chapters, nil
}

func (r *trackReader) episode(owner string, e content.Episode) {
	if e.Chapters != "" {
		report := r.reporter(owner, "podcast.chapters", e.Chapters)
		if b, err := r.read(e.Chapters); err != nil {
			report(&r.problems, err.Error())
		} else {
			chapters, problems := tracks.ParseChapters(b)
			if len(problems) == 0 && e.Duration != nil {
				problems = tracks.ChaptersBeyond(chapters, *e.Duration)
			}
			report(&r.problems, problems...)
			r.chapters[e.Chapters] = chapters
		}
	}
	for i, t := range e.Transcripts {
		if t.Format == "html" {
			continue // it has no times, and any text is valid
		}
		report := r.reporter(owner, fmt.Sprintf("podcast.transcripts[%d]", i), t.Asset)
		b, err := r.read(t.Asset)
		if err != nil {
			report(&r.problems, err.Error())
			continue
		}
		cues, warnings, problems := tracks.ParseTranscript(t.Format, b)
		if len(problems) == 0 && e.Duration != nil {
			problems = tracks.CuesBeyond(cues, *e.Duration)
		}
		report(&r.problems, problems...)
		report(&r.warnings, warnings...)
	}
}

// reporter adds messages that name the file besides the episode and the field.
func (r *trackReader) reporter(owner, field, ref string) func(*content.Problems, ...string) {
	return func(to *content.Problems, messages ...string) {
		for _, m := range messages {
			to.Add(owner, field, "file %q: %s", r.assets[ref].Source, m)
		}
	}
}

func (r *trackReader) read(ref string) ([]byte, error) {
	a := r.assets[ref]
	if a.Size > maxTrackSize {
		return nil, fmt.Errorf("is larger than %d MiB, which is too large for chapters or a transcript", maxTrackSize>>20)
	}
	f, _, err := media.Open(r.root, a.Source)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, errors.New("has disappeared since the inventory was made; run the command again")
	}
	if err != nil {
		return nil, fmt.Errorf("cannot be opened: %w", media.Cause(err))
	}
	defer f.Close()
	b, err := io.ReadAll(io.LimitReader(f, a.Size+1))
	if err != nil {
		return nil, fmt.Errorf("cannot be read: %w", media.Cause(err))
	}
	if digestOf(b) != a.Digest {
		return nil, errors.New("has changed since the inventory was made; run the command again")
	}
	return b, nil
}
