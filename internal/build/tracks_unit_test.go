package build

import (
	"os"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// TestTracksMatchTheInventory changes a file between the inventory and the check,
// which no build does by itself.
func TestTracksMatchTheInventory(t *testing.T) {
	t.Parallel()
	const good = `{"version": "1.2.0", "chapters": [{"startTime": 1}]}`
	for name, tc := range map[string]struct {
		body string // "" removes the file
		size int64
		want string // "" means that the file is accepted
	}{
		"same":        {good, int64(len(good)), ""},
		"same size":   {`{"version": "1.2.0", "chapters": [{"startTime": 2}]}`, int64(len(good)), "has changed since the inventory was made"},
		"grown":       {good + " ", int64(len(good)), "has changed since the inventory was made"},
		"shorter":     {`{}`, int64(len(good)), "has changed since the inventory was made"},
		"disappeared": {"", int64(len(good)), "has disappeared since the inventory was made"},
		"too large":   {good, 64<<20 + 1, "is larger than 64 MiB"},
	} {
		t.Run(name, func(t *testing.T) {
			dir := t.TempDir()
			if tc.body != "" {
				if err := os.WriteFile(dir+"/c.json", []byte(tc.body), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			catalog := &content.Catalog{Shows: []content.Show{{ID: "s", Episodes: []content.Episode{{ID: "a", Chapters: "c"}}}}}
			inv := &inventory.Inventory{Assets: []inventory.Asset{{Ref: "c", Kind: "chapters", Source: "c.json", Size: tc.size, Digest: sum(good)}}}
			chapters, err := (&Options{MediaRoot: dir}).readTracks(catalog, inv)
			if tc.want != "" {
				wantError(t, name, err, `episode "a" of show "s": podcast.chapters: file "c.json": `+tc.want)
			} else if err != nil || len(chapters["c"]) != 1 {
				t.Errorf("chapters = %v, error %v", chapters, err)
			}
		})
	}
}
