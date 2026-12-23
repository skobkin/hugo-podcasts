package artifact

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOpenMediaRoot(t *testing.T) {
	const good = `{"schema":"hugo-podcasts/catalog","version":1,"profile":"production","mediaRoot":"media","shows":[]}`
	for name, tc := range map[string]struct {
		catalog, override string
		ok                bool
	}{
		"catalog":          {catalog: good, ok: true},
		"override":         {override: "other", ok: true},
		"override outside": {override: "../outside", ok: true},
		"override wins":    {catalog: "broken", override: "other", ok: true},
		"override missing": {catalog: good, override: "nothing"},
		"override a file":  {catalog: good, override: "file"},
		"no catalog":       {},
		"broken":           {catalog: "{"},
		"schema":           {catalog: strings.Replace(good, "/catalog", "/other", 1)},
		"version":          {catalog: strings.Replace(good, `"version":1`, `"version":2`, 1)},
		"preview":          {catalog: strings.Replace(good, "production", "preview", 1)},
		"no media root":    {catalog: strings.Replace(good, `"media"`, `""`, 1)},
		"outside":          {catalog: strings.Replace(good, `"media"`, `"../outside"`, 1)},
		"absolute":         {catalog: strings.Replace(good, `"media"`, `"/"`, 1)},
		"link outside":     {catalog: strings.Replace(good, `"media"`, `"link"`, 1)},
		"not a directory":  {catalog: strings.Replace(good, `"media"`, `"file"`, 1)},
		"missing":          {catalog: strings.Replace(good, `"media"`, `"nothing"`, 1)},
	} {
		t.Run(name, func(t *testing.T) {
			top := t.TempDir()
			site := filepath.Join(top, "site")
			for _, d := range []string{"site/media", "site/other", "site/build", "outside"} {
				if err := os.MkdirAll(filepath.Join(top, d), 0o755); err != nil {
					t.Fatal(err)
				}
			}
			t.Chdir(site)
			if err := os.WriteFile("file", []byte("x"), 0o644); err != nil {
				t.Fatal(err)
			}
			if name == "link outside" {
				if err := os.Symlink(filepath.Join(top, "outside"), "link"); err != nil {
					t.Skip(err)
				}
			}
			if tc.catalog != "" {
				if err := os.WriteFile("build/catalog.json", []byte(tc.catalog), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			root, err := OpenMediaRoot(site, tc.override, filepath.Join(site, "build", "inventory.json"))
			if err == nil {
				root.Close()
			}
			if (err == nil) != tc.ok {
				t.Fatalf("OpenMediaRoot = %v", err)
			}
			if err != nil && tc.override == "" && !strings.Contains(err.Error(), "--media-root") {
				t.Errorf("error does not mention --media-root: %v", err)
			}
		})
	}
}
