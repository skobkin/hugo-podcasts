package main

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"slices"
	"strings"
	"testing"
)

// committed maps each set of fixtures to the directory that holds its files.
var committed = map[string]string{
	"example": "../../exampleSite/media",
	"local":   "../../exampleLocalSite/media",
}

func read(t *testing.T, dir string) map[string][]byte {
	t.Helper()
	files := map[string][]byte{}
	root := os.DirFS(dir)
	err := fs.WalkDir(root, ".", func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || name == "README.md" {
			return err
		}
		files[name], err = fs.ReadFile(root, name)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	return files
}

func TestCommittedFixtures(t *testing.T) {
	for site, committedDir := range committed {
		t.Run(site, func(t *testing.T) {
			dir := t.TempDir()
			if err := generate(site, dir); err != nil {
				t.Fatal(err)
			}
			want, got := read(t, dir), read(t, committedDir)
			if w, g := slices.Sorted(maps.Keys(want)), slices.Sorted(maps.Keys(got)); !slices.Equal(w, g) {
				t.Fatalf("files in %s:\n got %q\nwant %q", committedDir, g, w)
			}
			for name, content := range want {
				if !bytes.Equal(got[name], content) {
					t.Errorf("%s differs; run: go run ./internal/fixtures %s %s", name, site, strings.TrimPrefix(committedDir, "../../"))
				}
			}
		})
	}
}

// Files of different sites differ too, so a mix-up cannot go unnoticed.
func TestFixturesAreDistinct(t *testing.T) {
	seen := map[string]string{}
	for site := range committed {
		files, err := fixtures(site)
		if err != nil {
			t.Fatal(err)
		}
		for name, content := range files {
			name = site + "/" + name
			if other, ok := seen[string(content)]; ok {
				t.Errorf("%s and %s are identical", name, other)
			}
			seen[string(content)] = name
		}
	}
}
