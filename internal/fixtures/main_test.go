package main

import (
	"bytes"
	"io/fs"
	"maps"
	"os"
	"slices"
	"testing"
)

const committed = "../../exampleSite/media"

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
	dir := t.TempDir()
	if err := generate(dir); err != nil {
		t.Fatal(err)
	}
	want, got := read(t, dir), read(t, committed)
	if w, g := slices.Sorted(maps.Keys(want)), slices.Sorted(maps.Keys(got)); !slices.Equal(w, g) {
		t.Fatalf("files in %s:\n got %q\nwant %q", committed, g, w)
	}
	for name, content := range want {
		if !bytes.Equal(got[name], content) {
			t.Errorf("%s differs; run: go run ./internal/fixtures exampleSite/media", name)
		}
	}
}

func TestFixturesAreDistinct(t *testing.T) {
	files, err := fixtures()
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]string{}
	for name, content := range files {
		if other, ok := seen[string(content)]; ok {
			t.Errorf("%s and %s are identical", name, other)
		}
		seen[string(content)] = name
	}
}
