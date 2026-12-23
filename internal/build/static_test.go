package build

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

// Equal sizes and modification times say nothing about the contents, for
// example in a reproducible build or a restored archive.
func TestSameFile(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) string {
		p := filepath.Join(dir, name)
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
		at := time.Date(2020, 1, 1, 0, 0, 0, 0, time.UTC)
		if err := os.Chtimes(p, at, at); err != nil {
			t.Fatal(err)
		}
		return p
	}
	a := write("a", "same bytes")
	for body, want := range map[string]bool{"same bytes": true, "diff bytes": false, "shorter": false} {
		if got, err := sameFile(a, write("b", body)); err != nil || got != want {
			t.Errorf("%q: got %v, %v; want %v", body, got, err, want)
		}
	}
	if got, err := sameFile(a, filepath.Join(dir, "missing")); err != nil || got {
		t.Errorf("missing file: got %v, %v", got, err)
	}
}

// Only the helper's own catalogs are special. Their names are not reserved.
func TestFilesNamedLikeTheCatalog(t *testing.T) {
	for _, inSubdir := range []bool{false, true} {
		t.Run(map[bool]string{false: "default at root", true: "default in subdirectory"}[inSubdir], func(t *testing.T) {
			s := newSite(t)
			if inSubdir {
				s.replace("hugo.toml", "defaultContentLanguage = ", "defaultContentLanguageInSubdir = true\ndefaultContentLanguage = ")
			}
			names := []string{"podcasts-catalog.html", "docs/podcasts-catalog.html", "en/podcasts-catalog.html", "ru/podcasts-catalog.html"}
			for _, name := range names {
				s.write("static/"+name, "unrelated "+name)
			}
			out := tree(t, s.build())
			for _, name := range names {
				if got := out[name]; got != "unrelated "+name {
					t.Errorf("%s: got %q", name, got)
				}
			}
		})
	}
}

func TestCatalogNameCollisions(t *testing.T) {
	for _, tc := range []struct{ name, page, url, target string }{
		{"root", "content/en/posts/a.md", "/podcasts-catalog.html", "podcasts-catalog.html"},
		{"nested", "content/en/posts/a.md", "/docs/podcasts-catalog.html", "docs/podcasts-catalog.html"},
		{"translation", "content/ru/posts/a.md", "docs/podcasts-catalog.html", "ru/docs/podcasts-catalog.html"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSite(t)
			s.page(tc.page, "title: A\nurl: "+tc.url)
			if _, ok := tree(t, s.build())[tc.target]; !ok {
				t.Fatalf("control: the page was not written to %s", tc.target)
			}
			s.write("static/"+tc.target, "static")
			s.fail(tc.target)
		})
	}
}
