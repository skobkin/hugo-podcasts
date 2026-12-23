package artifact

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

const (
	marker = "private-marker"
	base   = "https://media.example.org/podcasts"
)

func digestOf(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func asset(ref, mode, destination string) inventory.Asset {
	a := inventory.Asset{
		Ref: ref, Kind: media.Audio, Mode: mode, Source: "shows/" + ref + ".mp3", Destination: destination,
		PublicURL: media.PublicURL(base, destination), MIMEType: "audio/mpeg", Size: 3, Digest: digestOf([]byte("abc")),
		UsedBy: []string{"sample/one"},
	}
	a.EffectiveURL = a.PublicURL
	return a
}

func valid() *inventory.Inventory {
	legacy := asset("b", inventory.S3, "shows/Part 1+2.mp3")
	legacy.LegacyURL = "https://old.example.org/a.mp3?x=" + marker
	legacy.EffectiveURL = legacy.LegacyURL
	local := asset("c", inventory.Local, "shows/a.mp3")
	local.PublicURL = media.PublicURL("http://localhost:1313/radio/", local.Destination)
	local.EffectiveURL = local.PublicURL
	return &inventory.Inventory{
		Schema: inventory.Schema, Version: inventory.Version, Profile: "production", DigestAlgorithm: "sha256",
		Assets: []inventory.Asset{asset("a", inventory.S3, "shows/a.mp3"), legacy, local},
	}
}

func write(t *testing.T, name string, b []byte) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
	return p
}

func marshal(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestLoad(t *testing.T) {
	want := valid()
	got, err := Load(write(t, "inventory.json", marshal(t, want)))
	if err != nil {
		t.Fatal(err)
	}
	if len(got.Assets) != 3 || got.Assets[1].LegacyURL != want.Assets[1].LegacyURL {
		t.Errorf("Load = %+v", got)
	}
	s := Selected(got)
	if len(s) != 2 || s[0].Ref != "a" || s[1].Ref != "b" {
		t.Errorf("Selected = %+v", s)
	}
}

// TestLoadGenerated reads a file in the shape that podcasts writes.
func TestLoadGenerated(t *testing.T) {
	const file = `{
  "schema": "hugo-podcasts/inventory",
  "version": 1,
  "profile": "production",
  "digestAlgorithm": "sha256",
  "assets": [
    {
      "ref": "sample-transcript",
      "kind": "transcript",
      "mode": "s3",
      "source": "texts/one.srt",
      "destination": "podcasts/texts/one.srt",
      "publicUrl": "https://media.example.org/podcasts/texts/one.srt",
      "effectiveUrl": "https://media.example.org/podcasts/texts/one.srt",
      "mimeType": "application/x-subrip",
      "size": 10,
      "digest": "ba7816bf8f01cfea414140de5dae2223b00361a396177a9cb410ff61f20015ad",
      "usedBy": ["sample/one"]
    }
  ]
}
`
	if _, err := Load(write(t, "inventory.json", []byte(file))); err != nil {
		t.Fatal(err)
	}
}

func TestLoadRules(t *testing.T) {
	type inv = inventory.Inventory
	first := func(f func(*inventory.Asset)) func(*inv) { return func(i *inv) { f(&i.Assets[0]) } }
	for name, tc := range map[string]struct {
		change func(*inv)
		want   string
	}{
		"schema":      {func(i *inv) { i.Schema = "other" }, "schema"},
		"version":     {func(i *inv) { i.Version = 2 }, "version"},
		"algorithm":   {func(i *inv) { i.DigestAlgorithm = "md5" }, "digestAlgorithm"},
		"preview":     {func(i *inv) { i.Profile = "preview" }, "preview"},
		"profile":     {func(i *inv) { i.Profile = "" }, "profile"},
		"null assets": {func(i *inv) { i.Assets = nil }, ""},
		"empty ref":   {first(func(a *inventory.Asset) { a.Ref = "" }), "assets[0]: ref"},
		"same ref":    {func(i *inv) { i.Assets[1].Ref = "a" }, `asset "a": ref`},
		"kind":        {first(func(a *inventory.Asset) { a.Kind = "video" }), `asset "a": kind`},
		"mode":        {first(func(a *inventory.Asset) { a.Mode = "ftp" }), `asset "a": mode`},
		"source":      {first(func(a *inventory.Asset) { a.Source = "../x" }), `asset "a": source`},
		"destination": {first(func(a *inventory.Asset) { a.Destination = "/x" }), `asset "a": destination`},
		"not NFC":     {first(func(a *inventory.Asset) { a.Destination = "e\u0301" }), `asset "a": destination`},
		"mimeType":    {first(func(a *inventory.Asset) { a.MIMEType = "image/png" }), `asset "a": mimeType`},
		"size":        {first(func(a *inventory.Asset) { a.Size = 0 }), `asset "a": size`},
		"digest":      {first(func(a *inventory.Asset) { a.Digest = strings.ToUpper(a.Digest) }), `asset "a": digest`},
		"short":       {first(func(a *inventory.Asset) { a.Digest = "ab" }), `asset "a": digest`},
		"not hex":     {first(func(a *inventory.Asset) { a.Digest = strings.Repeat("g", 64) }), `asset "a": digest`},
		"public path": {first(func(a *inventory.Asset) {
			a.PublicURL = base + "/other.mp3?" + marker
			a.EffectiveURL = a.PublicURL
		}), `asset "a": publicUrl`},
		"public http": {first(func(a *inventory.Asset) {
			a.PublicURL = "http://media.example.org/" + marker + "/shows/a.mp3"
			a.EffectiveURL = a.PublicURL
		}), `asset "a": publicUrl`},
		"legacy": {first(func(a *inventory.Asset) {
			a.LegacyURL = "ftp://example.org/" + marker
			a.EffectiveURL = a.LegacyURL
		}), `asset "a": legacyUrl`},
		"effective":   {first(func(a *inventory.Asset) { a.EffectiveURL = base + "/" + marker }), `asset "a": effectiveUrl`},
		"usedBy":      {first(func(a *inventory.Asset) { a.UsedBy = []string{} }), `asset "a": usedBy`},
		"same key":    {func(i *inv) { i.Assets[1] = asset("b", inventory.S3, "shows/a.mp3") }, `asset "b": destination`},
		"same path":   {func(i *inv) { i.Assets[0] = asset("a", inventory.Local, "shows/a.mp3") }, `asset "c": destination`},
		"all at once": {func(i *inv) { i.Version = 2; i.Assets[2].Size = -1 }, "version"},
	} {
		t.Run(name, func(t *testing.T) {
			i := valid()
			tc.change(i)
			b := marshal(t, i)
			if name == "null assets" {
				b = []byte(strings.Replace(string(b), `"assets":[]`, `"assets":null`, 1))
				tc.want = "assets"
			}
			got, err := Load(write(t, "inventory.json", b))
			if err == nil || got != nil {
				t.Fatalf("Load = %v, %v; want an error", got, err)
			}
			if !strings.Contains(err.Error(), tc.want) {
				t.Errorf("error %q does not contain %q", err, tc.want)
			}
			if strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), "://") {
				t.Errorf("error repeats a URL: %v", err)
			}
			if name == "all at once" && !strings.Contains(err.Error(), "\n"+`asset "c": size`) && !strings.HasPrefix(err.Error(), `asset "c": size`) {
				t.Errorf("not all problems are reported: %v", err)
			}
		})
	}
}

func TestLoadDecoding(t *testing.T) {
	good := string(marshal(t, valid()))
	replace := func(old, new string) string { return strings.Replace(good, old, new, 1) }
	url := `"https://example.org/?` + marker + `"`
	for name, file := range map[string]string{
		"unknown member":      replace(`{`, `{`+url+`:1,`),
		"unknown in record":   replace(`"ref":"a"`, `"ref":"a",`+url+`:1`),
		"other case":          replace(`"ref":"a"`, `"Ref":"a"`),
		"duplicate member":    replace(`"ref":"a"`, `"ref":"a","ref":`+url),
		"duplicate unknown":   replace(`{`, `{`+url+`:1,`+url+`:1,`),
		"wrong type":          replace(`"size":3`, `"size":`+url),
		"number out of range": replace(`"size":3`, `"size":99999999999999999999`),
		"trailing data":       good + url,
		"truncated":           good[:len(good)-3],
		"no assets":           `{"schema":"hugo-podcasts/inventory","version":1,"profile":"production","digestAlgorithm":"sha256"}`,
		"empty file":          "",
		"null":                "null",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Load(write(t, "inventory.json", []byte(file)))
			if err == nil {
				t.Fatal("Load = nil error")
			}
			if strings.Contains(err.Error(), marker) || strings.Contains(err.Error(), "999999") {
				t.Errorf("error repeats file contents: %v", err)
			}
		})
	}
}

func TestLoadNotAFile(t *testing.T) {
	for _, name := range []string{t.TempDir(), filepath.Join(t.TempDir(), "missing.json")} {
		if _, err := Load(name); err == nil {
			t.Errorf("Load(%q) = nil error", name)
		}
	}
}
