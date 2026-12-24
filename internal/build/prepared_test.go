package build

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestDamagedPreparedFiles changes what prepare has written, and not the
// output. Before copy-media, nothing may be published. Afterwards, verify must
// fail although the same damage is in the output, where the two would be equal.
func TestDamagedPreparedFiles(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for _, preview := range []bool{true, false} {
		o := s.options()
		o.Clock, o.Preview = ownClock, preview
		if err := Prepare(o); err != nil {
			t.Fatal(err)
		}
	}
	if out, err := s.ownHugo(); err != nil {
		t.Fatalf("hugo: %v\n%s", err, out)
	}
	rendered, complete := s.path("public"), s.path("complete")
	copyTree(t, rendered, complete)
	if err := errors.Join(CopyMedia(s.options(), complete), Verify(s.options(), complete)); err != nil {
		t.Fatal(err)
	}

	const (
		production, preview = "build/podcasts/production/", "build/podcasts/preview/"
		field, example      = "feeds/field-notes.xml", "feeds/example-show.xml"
		badField            = `show "field-notes": its prepared production feed`
		badExample          = `show "example-show": its prepared production feed`
	)
	intact := tree(t, s.path(production))
	before, after := tree(t, rendered), tree(t, complete)
	drafts := tree(t, s.path(preview))
	if drafts[example] == intact[example] {
		t.Fatal("the preview feed equals the production feed")
	}
	other := newSite(t)
	other.replace(dawnFile, "title: Dawn", "title: Daybreak")
	if err := Prepare(other.options()); err != nil {
		t.Fatal(err)
	}
	stale := tree(t, other.path(production))

	outdated := func(name string) string { return `prepared production file "` + name + `": is not the one` }
	swap := func(name, old, new string) map[string]string {
		body := strings.Replace(intact[name], old, new, 1)
		if body == intact[name] {
			t.Fatalf("%s does not contain %q", name, old)
		}
		return map[string]string{name: body}
	}
	const missing = "\x00" // removes the file
	for name, tc := range map[string]struct {
		change map[string]string
		want   []string
	}{
		"missing feed":          {map[string]string{field: missing}, []string{badField + " does not exist"}},
		"empty feed":            {map[string]string{field: ""}, []string{badField}},
		"truncated feed":        {map[string]string{field: intact[field][:len(intact[field])/2]}, []string{badField}},
		"one changed character": {swap(field, "Dawn", "Down"), []string{badField}},
		"appended space":        {map[string]string{field: intact[field] + "\n"}, []string{badField}},
		"exchanged feeds":       {map[string]string{field: intact[example], example: intact[field]}, []string{badField, badExample}},
		"preview feed":          {map[string]string{example: drafts[example]}, []string{badExample}},
		"feeds and manifest of the preview": {
			map[string]string{example: drafts[example], field: drafts[field], manifestFile: drafts[manifestFile]}, []string{"production profile", `"preview"`},
		},
		"everything of the preview": {drafts, []string{"production profile", `"preview"`}},
		"feeds and manifest of other content": {
			map[string]string{example: stale[example], field: stale[field], manifestFile: stale[manifestFile]}, []string{outdated(catalogFile)},
		},
		"changed catalog":    {swap(catalogFile, "Dawn", "Down"), []string{outdated(catalogFile)}},
		"truncated catalog":  {map[string]string{catalogFile: intact[catalogFile][:100]}, []string{outdated(catalogFile)}},
		"changed inventory":  {swap(inventoryFile, "audio/mpeg", "audio/mp4"), []string{outdated(inventoryFile)}},
		"missing manifest":   {map[string]string{manifestFile: missing}, []string{manifestFile + " does not exist"}},
		"empty manifest":     {map[string]string{manifestFile: ""}, []string{manifestFile + " is damaged"}},
		"truncated manifest": {map[string]string{manifestFile: intact[manifestFile][:100]}, []string{manifestFile + " is damaged"}},
		"other version":      {swap(manifestFile, `"version": 1`, `"version": 2`), []string{manifestFile + " is damaged"}},
		"feed not listed":    {swap(manifestFile, `"field-notes"`, `"other"`), []string{badField}},
	} {
		write := func(files map[string]string) {
			t.Helper()
			for name, body := range files {
				if _, ok := intact[name]; !ok {
					continue // only what production has too
				}
				file := s.path(production + name)
				var err error
				if body == missing {
					err = os.Remove(file)
				} else {
					err = os.WriteFile(file, []byte(body), 0o644)
				}
				if err != nil {
					t.Fatal(err)
				}
			}
		}
		write(tc.change)
		wantError(t, name+": copy-media", CopyMedia(s.options(), rendered), append(tc.want, "run prepare again")...)
		sameTree(t, name+": output of copy-media", before, tree(t, rendered))

		for file, public := range map[string]string{field: fieldFeed, example: exampleFeed} {
			if body, ok := tc.change[file]; ok && body != missing {
				if err := os.WriteFile(filepath.Join(complete, public), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
		}
		wantError(t, name+": verify", Verify(s.options(), complete), append(tc.want, "run prepare again")...)
		write(intact)
		for _, public := range []string{fieldFeed, exampleFeed} {
			if err := os.WriteFile(filepath.Join(complete, public), []byte(after[public]), 0o644); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := errors.Join(Verify(s.options(), complete), CopyMedia(s.options(), rendered), Verify(s.options(), rendered)); err != nil {
		t.Errorf("with intact files: %v", err)
	}
}

func TestManifestIsReproducible(t *testing.T) {
	t.Parallel()
	a, b := newSite(t), newSite(t)
	const name = "build/podcasts/production/" + manifestFile
	for _, s := range []*site{a, b} {
		o := s.options()
		o.Clock = ownClock
		if err := Prepare(o); err != nil {
			t.Fatal(err)
		}
	}
	if first, second := a.read(name), b.read(name); first != second {
		t.Errorf("the manifests differ:\n%s\n%s", first, second)
	}
}
