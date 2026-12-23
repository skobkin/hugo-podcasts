package inventory_test

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/routes"
)

const (
	base     = "https://site.example.org/radio/"
	s3Block  = `"s3": {"publicBaseURL": "https://media.example.org/", "prefix": "shows/"}`
	audioRef = "episode/s/a/audio"
)

// fixture is a site with one show and a media root in a temporary directory.
type fixture struct {
	t        *testing.T
	dir      string // contains the media root "media"
	settings string
	shared   map[string]json.RawMessage
	episodes []string // podcast metadata
}

func newFixture(t *testing.T, settings string) *fixture {
	f := &fixture{t: t, dir: t.TempDir(), settings: settings, shared: map[string]json.RawMessage{}}
	f.write("media/.keep", "")
	return f
}

func (f *fixture) write(name, body string) {
	f.t.Helper()
	name = filepath.Join(f.dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
		f.t.Fatal(err)
	}
}

// episode adds an episode; fields are the JSON fields besides id and guid.
func (f *fixture) episode(id, fields string) {
	f.episodes = append(f.episodes, `{"id": "`+id+`", "guid": "urn:example:`+id+`", `+fields+`}`)
}

func (f *fixture) resolve() *content.Result {
	f.t.Helper()
	src := &content.Source{
		BaseURL:   base,
		Languages: []content.Language{{Key: "en", Locale: "en-GB", BaseURL: base}},
		Settings:  json.RawMessage(f.settings),
	}
	src.Data.Assets = f.shared
	add := func(pagePath, kind, pageType, podcast string) {
		p := content.SourcePage{
			Path: pagePath, File: pagePath[1:] + ".md", Language: "en", Kind: kind, Type: pageType,
			Title: "Page " + pagePath, TranslationKey: pagePath, PublishDate: time.Date(2024, 1, 1, 0, 0, 0, 0, time.UTC),
			Podcast: json.RawMessage(podcast),
		}
		outputs := `{"outputs": [{"format": "html", "url": "` + base + pagePath[1:] + `/"}]}`
		if err := json.Unmarshal([]byte(outputs), &p); err != nil {
			f.t.Fatal(err)
		}
		src.Pages = append(src.Pages, p)
	}
	add("/s", "section", content.ShowPageType, `{"id": "s", "author": "Example"}`)
	for i, podcast := range f.episodes {
		add(fmt.Sprintf("/s/e%d", i), "page", content.EpisodePageType, podcast)
	}
	r, err := content.Resolve(src, false)
	if err != nil {
		f.t.Fatalf("Resolve: %v", err)
	}
	return r
}

func (f *fixture) build() (*inventory.Inventory, []routes.Claim, error) {
	f.t.Helper()
	r := f.resolve()
	root, err := os.OpenRoot(filepath.Join(f.dir, "media"))
	if err != nil {
		f.t.Fatal(err)
	}
	defer root.Close()
	return inventory.Build(r, root)
}

func (f *fixture) assets() map[string]inventory.Asset {
	f.t.Helper()
	inv, _, err := f.build()
	if err != nil {
		f.t.Fatalf("Build: %v", err)
	}
	m := map[string]inventory.Asset{}
	for _, a := range inv.Assets {
		m[a.Ref] = a
	}
	return m
}

// fails expects one diagnostic line with all parts and no machine path in any.
func (f *fixture) fails(parts ...string) string {
	f.t.Helper()
	inv, claims, err := f.build()
	if err == nil {
		f.t.Fatalf("Build succeeded; want a diagnostic with %q", parts)
	}
	if inv != nil || claims != nil {
		f.t.Error("a failed build must not return results")
	}
	message := err.Error()
	if strings.Contains(message, f.dir) {
		f.t.Errorf("error leaks the directory: %v", err)
	}
	for line := range strings.SplitSeq(message, "\n") {
		if !slices.ContainsFunc(parts, func(p string) bool { return !strings.Contains(line, p) }) {
			return message
		}
	}
	f.t.Errorf("no diagnostic contains all of %q:\n%v", parts, err)
	return message
}

func TestModes(t *testing.T) {
	const (
		localURL = base + "a.mp3"
		s3URL    = "https://media.example.org/shows/a.mp3"
	)
	for _, tc := range []struct{ name, settings, audio, mode, destination, url string }{
		{"default", `{}`, `"a.mp3"`, "local", "a.mp3", localURL},
		{"default ignores the s3 block", `{"media": {` + s3Block + `}}`, `"a.mp3"`, "local", "a.mp3", localURL},
		{"site s3", `{"media": {"mode": "s3", ` + s3Block + `}}`, `"a.mp3"`, "s3", "shows/a.mp3", s3URL},
		{"site s3, asset local", `{"media": {"mode": "s3", ` + s3Block + `}}`, `{"source": "a.mp3", "mode": "local"}`, "local", "a.mp3", localURL},
		{"site local, asset s3", `{"media": {"mode": "local", ` + s3Block + `}}`, `{"source": "a.mp3", "mode": "s3"}`, "s3", "shows/a.mp3", s3URL},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, tc.settings)
			f.write("media/a.mp3", "audio")
			f.episode("a", `"audio": `+tc.audio)
			a := f.assets()[audioRef]
			if a.Mode != tc.mode || a.Destination != tc.destination || a.PublicURL != tc.url || a.EffectiveURL != tc.url ||
				a.Source != "a.mp3" || a.LegacyURL != "" || a.Kind != "audio" || a.MIMEType != "audio/mpeg" {
				t.Errorf("asset = %+v", a)
			}
		})
	}
}

// The worked example of the specification.
func TestAcceptanceExample(t *testing.T) {
	const legacy = base + "audio/old-name.mp3"
	f := newFixture(t, `{"media": {`+s3Block+`}}`)
	f.write("media/texts/one.srt", "1")
	f.write("media/example/Part 1+2.mp3", "audio")
	f.episode("a", `"audio": {"source": "example/Part 1+2.mp3", "destination": "sample/Part 1+2.mp3", "mode": "s3", "legacyURL": "`+legacy+`"},
		"transcripts": [{"source": "texts/one.srt", "language": "en"}]`)
	assets := f.assets()

	audio := assets[audioRef]
	if audio.Destination != "shows/sample/Part 1+2.mp3" ||
		audio.PublicURL != "https://media.example.org/shows/sample/Part%201%2B2.mp3" ||
		audio.LegacyURL != legacy || audio.EffectiveURL != legacy {
		t.Errorf("audio = %+v", audio)
	}
	text := assets["episode/s/a/transcript/en.srt"]
	if text.Mode != "local" || text.Destination != "texts/one.srt" || text.PublicURL != base+"texts/one.srt" ||
		text.MIMEType != "application/x-subrip" {
		t.Errorf("transcript = %+v", text)
	}
}

func TestLegacyURLKeepsDestination(t *testing.T) {
	const legacy = "http://old.example.net/a%20b+c.mp3?x=1"
	for _, mode := range []string{"local", "s3"} {
		build := func(extra string) inventory.Asset {
			f := newFixture(t, `{"media": {`+s3Block+`}}`)
			f.write("media/a.mp3", "audio")
			f.episode("a", `"audio": {"source": "a.mp3", "mode": "`+mode+`"`+extra+`}`)
			return f.assets()[audioRef]
		}
		without, with := build(""), build(`, "legacyURL": "`+legacy+`"`)
		if with.Destination != without.Destination || with.PublicURL != without.PublicURL {
			t.Errorf("%s: legacyURL changed the destination: %+v, %+v", mode, without, with)
		}
		if with.EffectiveURL != legacy || with.LegacyURL != legacy || without.EffectiveURL != without.PublicURL {
			t.Errorf("%s: effective URL %q, %q", mode, with.EffectiveURL, without.EffectiveURL)
		}
	}
}

func TestInvalidAssets(t *testing.T) {
	const page = "s/e0.md"
	for _, tc := range []struct {
		name, settings, audio string
		want                  []string
	}{
		{"missing public base", `{}`, `{"source": "a.mp3", "mode": "s3"}`, []string{"params.podcasts.media.s3.publicBaseURL", "required"}},
		{"site mode", `{"media": {"mode": "r2"}}`, `"a.mp3"`, []string{"params.podcasts.media.mode", `"r2"`}},
		{"asset mode", `{}`, `{"source": "a.mp3", "mode": "ftp"}`, []string{page, "podcast.audio.mode", `"ftp"`}},
		{"source traversal", `{}`, `"../secret.mp3"`, []string{page, "podcast.audio.source", ".."}},
		{"absolute source", `{}`, `"/a.mp3"`, []string{page, "podcast.audio.source", "relative"}},
		{"destination traversal", `{}`, `{"source": "a.mp3", "destination": "x/../../a.mp3"}`, []string{page, "podcast.audio.destination", ".."}},
		{"prefix", `{"media": {"s3": {"prefix": "../up/"}}}`, `"a.mp3"`, []string{"params.podcasts.media.s3.prefix", ".."}},
		{"missing file", `{}`, `"gone.mp3"`, []string{page, "podcast.audio", `"gone.mp3"`, "does not exist"}},
		{"format", `{}`, `"a.wav"`, []string{page, "podcast.audio", `"wav"`}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, tc.settings)
			f.write("media/a.mp3", "audio")
			f.write("secret.mp3", "secret")
			f.episode("a", `"audio": `+tc.audio)
			f.fails(tc.want...)
		})
	}
}

func TestSymlinkEscape(t *testing.T) {
	for _, kind := range []string{"relative", "absolute"} {
		t.Run(kind, func(t *testing.T) {
			f := newFixture(t, `{}`)
			f.write("secret.mp3", "secret")
			target := "../secret.mp3"
			if kind == "absolute" {
				target = filepath.Join(f.dir, "secret.mp3")
			}
			if err := os.Symlink(target, filepath.Join(f.dir, "media", "a.mp3")); err != nil {
				t.Fatal(err)
			}
			f.episode("a", `"audio": "a.mp3"`)
			f.fails("s/e0.md", "podcast.audio", `"a.mp3"`)
		})
	}
}

func TestDuplicateObjectKey(t *testing.T) {
	f := newFixture(t, `{"media": {"mode": "s3", `+s3Block+`}}`)
	f.write("media/a.mp3", "a")
	f.write("media/b.mp3", "b")
	f.episode("a", `"audio": {"source": "a.mp3", "destination": "same.mp3"}`)
	f.episode("b", `"audio": {"source": "b.mp3", "destination": "same.mp3"}`)
	f.fails(audioRef, "episode/s/b/audio", `"shows/same.mp3"`)
}

func TestDuplicateLocalDestination(t *testing.T) {
	f := newFixture(t, `{}`)
	f.write("media/a.mp3", "a")
	f.write("media/b.mp3", "b")
	f.episode("a", `"audio": {"source": "a.mp3", "destination": "same.mp3"}`)
	f.episode("b", `"audio": {"source": "b.mp3", "destination": "same.mp3"}`)
	_, claims, err := f.build()
	if err != nil {
		t.Fatal(err)
	}
	got := routes.Conflicts(claims)
	if len(claims) != 2 || len(got) != 1 {
		t.Fatalf("claims = %+v, conflicts = %q", claims, got)
	}
	for _, part := range []string{`"/same.mp3"`, audioRef, "episode/s/b/audio"} {
		if !strings.Contains(got[0], part) {
			t.Errorf("conflict %q does not name %q", got[0], part)
		}
	}
}

func TestSharedAsset(t *testing.T) {
	f := newFixture(t, `{}`)
	f.write("media/a.mp3", "a")
	f.write("media/c.png", "\x89PNG\r\n\x1a\nsynthetic")
	f.shared["cover"] = json.RawMessage(`{"source": "c.png"}`)
	// Added in reverse order of the IDs.
	f.episode("b", `"audio": "a.mp3", "artwork": {"ref": "cover"}`)
	f.episode("a", `"audio": {"source": "a.mp3", "destination": "other.mp3"}, "artwork": {"ref": "cover"}`)
	inv, claims, err := f.build()
	if err != nil {
		t.Fatal(err)
	}
	var refs []string
	for _, a := range inv.Assets {
		refs = append(refs, a.Ref)
	}
	if want := []string{audioRef, "episode/s/b/audio", "shared/cover"}; !slices.Equal(refs, want) {
		t.Fatalf("refs = %q, want %q", refs, want)
	}
	cover := inv.Assets[2]
	if want := []string{"episode/s/a/artwork", "episode/s/b/artwork"}; !slices.Equal(cover.UsedBy, want) {
		t.Errorf("usedBy = %q, want %q", cover.UsedBy, want)
	}
	if len(claims) != 3 {
		t.Errorf("claims = %+v", claims)
	}
}

func TestOneRefTwoKinds(t *testing.T) {
	f := newFixture(t, `{}`)
	f.write("media/a.mp3", "a")
	f.write("media/c.json", "{}")
	f.shared["notes"] = json.RawMessage(`{"source": "c.json"}`)
	f.episode("a", `"audio": "a.mp3", "chapters": {"ref": "notes"}, "transcripts": [{"ref": "notes"}]`)
	f.fails(`data/podcasts/assets "notes"`, "chapters", "application/json+chapters", "episode/s/a/chapters",
		"transcript", "episode/s/a/transcript/en-GB.json")
}

func TestSizeAndDigest(t *testing.T) {
	f := newFixture(t, `{}`)
	f.episode("a", `"audio": "a.mp3"`)
	check := func(body string) inventory.Asset {
		t.Helper()
		f.write("media/a.mp3", body)
		a := f.assets()[audioRef]
		sum := sha256.Sum256([]byte(body))
		if a.Size != int64(len(body)) || a.Digest != hex.EncodeToString(sum[:]) {
			t.Errorf("size %d, digest %s", a.Size, a.Digest)
		}
		return a
	}
	body := strings.Repeat("synthetic audio ", 50_000)
	before := check(body)
	after := check("S" + body[1:])
	if before.Size != after.Size || before.Digest == after.Digest {
		t.Error("a same-size change must change only the digest")
	}
}

func TestReproducible(t *testing.T) {
	encode := func() string {
		f := newFixture(t, `{"media": {`+s3Block+`}}`)
		for _, id := range []string{"c", "a", "b"} {
			f.write("media/"+id+".mp3", id)
			f.episode(id, `"audio": {"source": "`+id+`.mp3", "mode": "s3"}`)
		}
		inv, _, err := f.build()
		if err != nil {
			t.Fatal(err)
		}
		if inv.Schema != inventory.Schema || inv.Version != inventory.Version ||
			inv.Profile != "production" || inv.DigestAlgorithm != "sha256" {
			t.Errorf("header = %+v", inv)
		}
		b, err := json.Marshal(inv)
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(string(b), f.dir) {
			t.Error("the inventory contains a machine path")
		}
		return string(b)
	}
	if first, second := encode(), encode(); first != second {
		t.Errorf("builds differ:\n%s\n%s", first, second)
	}
}

func TestErrorsDoNotRepeatSecrets(t *testing.T) {
	const secret = "s3cr3t-value"
	for name, tc := range map[string]struct{ settings, audio string }{
		"user in public base":  {`{"media": {"s3": {"publicBaseURL": "https://user:` + secret + `@media.example.org/"}}}`, `"a.mp3"`},
		"query in public base": {`{"media": {"mode": "s3", "s3": {"publicBaseURL": "https://media.example.org/?key=` + secret + `"}}}`, `"a.mp3"`},
		"user in legacy URL":   {`{}`, `{"source": "a.mp3", "legacyURL": "https://user:` + secret + `@example.org/a.mp3"}`},
		"signed legacy URL":    {`{}`, `{"source": "a.mp3", "legacyURL": "https://example.org/a.mp3?X-Amz-Signature=` + secret + `"}`},
		"malformed legacy URL": {`{}`, `{"source": "a.mp3", "legacyURL": "https://example.org/%zz` + secret + `"}`},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t, tc.settings)
			f.write("media/a.mp3", "audio")
			f.episode("a", `"audio": `+tc.audio)
			if message := f.fails("URL"); strings.Contains(message, secret) {
				t.Errorf("error repeats the secret: %s", message)
			}
		})
	}
}

// TestEquivalentURLs covers spellings that lead to the same file.
func TestEquivalentURLs(t *testing.T) {
	for _, legacy := range []string{
		"https://site.example.org/radio/b%20c.mp3",
		"https://SITE.example.org:443/radio/x/../%62%20c.mp3#t=10",
	} {
		f := newFixture(t, `{}`)
		f.write("media/a.mp3", "a")
		f.write("media/b c.mp3", "b")
		f.episode("a", `"audio": {"source": "a.mp3", "legacyURL": "`+legacy+`"}`)
		f.episode("b", `"audio": "b c.mp3"`)
		f.fails(`"episode/s/a/audio"`, `"episode/s/b/audio"`, "legacyURL", "public URL")
	}
}

// TestDistinctURLs covers addresses that look related but are not a conflict.
func TestDistinctURLs(t *testing.T) {
	f := newFixture(t, `{}`)
	for _, name := range []string{"a", "b", "c", "d"} {
		f.write("media/"+name+".mp3", name)
	}
	f.write("media/cover.png", "\x89PNG\r\n\x1a\n")
	f.shared["cover"] = json.RawMessage(`{"source": "cover.png", "legacyURL": "https://old.example.org/cover.png"}`)
	f.episode("a", `"artwork": {"ref": "cover"}, "audio": {"source": "a.mp3", "legacyURL": "https://old.example.org/get?id=1"}`)
	f.episode("b", `"artwork": {"ref": "cover"}, "audio": {"source": "b.mp3", "legacyURL": "https://old.example.org/get?id=2"}`)
	f.episode("c", `"audio": {"source": "c.mp3", "legacyURL": "https://site.example.org/radio/c.mp3"}`)
	f.episode("d", `"audio": {"source": "d.mp3", "legacyURL": "https://old.example.org/C.mp3"}`)
	if got := len(f.assets()); got != 5 {
		t.Errorf("%d assets, want 5", got)
	}
}

func TestURLConflictDoesNotRepeatTheURL(t *testing.T) {
	f := newFixture(t, `{}`)
	f.write("media/a.mp3", "a")
	f.write("media/b.mp3", "b")
	for _, id := range []string{"a", "b"} {
		f.episode(id, `"audio": {"source": "`+id+`.mp3", "legacyURL": "https://old.example.org/hunter1/x.mp3?member=hunter2"}`)
	}
	if message := f.fails(`"episode/s/a/audio"`, `"episode/s/b/audio"`, "legacyURL"); strings.Contains(message, "hunter") {
		t.Errorf("the message repeats the URL: %s", message)
	}
}

// TestUnicodeForms uses file names as they are, but publishes only NFC.
func TestUnicodeForms(t *testing.T) {
	const nfc, nfd = "caf\u00e9.mp3", "cafe\u0301.mp3"
	for _, mode := range []string{"local", "s3"} {
		f := newFixture(t, `{"media": {"mode": "`+mode+`", `+s3Block+`}}`)
		f.write("media/"+nfd, "decomposed")
		f.episode("a", `"audio": "`+nfd+`"`)
		a := f.assets()[audioRef]
		if a.Source != nfd || !strings.HasSuffix(a.Destination, nfc) || !strings.HasSuffix(a.PublicURL, "/caf%C3%A9.mp3") {
			t.Errorf("%s: %+q was published as %+q, %s", mode, a.Source, a.Destination, a.PublicURL)
		}
	}

	f := newFixture(t, `{"media": {"mode": "s3", `+s3Block+`}}`)
	f.write("media/"+nfd, "decomposed")
	f.write("media/"+nfc, "composed")
	f.episode("a", `"audio": "`+nfd+`"`)
	f.episode("b", `"audio": "`+nfc+`"`)
	f.fails("object key", `"episode/s/a/audio"`, `"episode/s/b/audio"`)

	f = newFixture(t, `{}`)
	f.write("media/a.mp3", "a")
	f.episode("a", `"audio": {"source": "a.mp3", "destination": "`+nfd+`"}`)
	f.fails("podcast.audio.destination", "NFC", `caf\u00e9.mp3`)
}
