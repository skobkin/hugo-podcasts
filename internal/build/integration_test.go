package build

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io/fs"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// These tests run the pinned Hugo on copies of the example site.

const (
	hugoVersion = "v0.173.0"
	repository  = "../.."
	pilotFile   = "content/en/@example-show/episodes/getting-started.md"
	mixingFile  = "content/en/@example-show/episodes/part-one-and-two.md"
	dawnFile    = "content/en/field-notes/episodes/dawn.md"
	marker      = "SYNTHETIC-PRIVATE-MARKER"
)

var hugoPath, _ = filepath.Abs(filepath.Join(repository, ".tools/bin/hugo"))

func TestMain(m *testing.M) {
	if out, err := exec.Command(hugoPath, "version").Output(); err != nil || !bytes.HasPrefix(out, []byte("hugo "+hugoVersion)) {
		fmt.Fprintf(os.Stderr, "these tests need Hugo %s in .tools/bin; run \"make setup\"\n", hugoVersion)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

// site is an isolated copy of the module and its example site.
type site struct {
	t   *testing.T
	dir string // of the example site
	log bytes.Buffer
}

func newSite(t *testing.T) *site { return copySite(t, "exampleSite") }

// copySite copies the module and one of its example sites.
func copySite(t *testing.T, example string) *site {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"go.mod", "go.sum", "hugo.toml", "layouts", "assets", "i18n", "cmd", "internal", example} {
		copyTree(t, filepath.Join(repository, name), filepath.Join(root, name))
	}
	return &site{t: t, dir: filepath.Join(root, example)}
}

func copyTree(t *testing.T, from, to string) {
	t.Helper()
	err := filepath.WalkDir(from, func(name string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(from, name)
		if d.IsDir() {
			if rel == "build" && strings.HasPrefix(filepath.Base(from), "example") {
				return filepath.SkipDir
			}
			return os.MkdirAll(filepath.Join(to, rel), 0o755)
		}
		b, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		return os.WriteFile(filepath.Join(to, rel), b, 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
}

func (s *site) options() *Options {
	return &Options{Site: s.dir, Hugo: hugoPath, Log: &s.log}
}

func (s *site) build() string {
	s.t.Helper()
	public, err := Build(s.options())
	if err != nil {
		s.t.Fatalf("build failed: %v\n%s", err, &s.log)
	}
	return public
}

// fail builds the site and checks that the error mentions every given text.
func (s *site) fail(want ...string) {
	s.t.Helper()
	_, err := Build(s.options())
	if err == nil {
		s.t.Fatalf("the build succeeded, want an error with %q", want)
	}
	for _, text := range want {
		if !strings.Contains(err.Error(), text) {
			s.t.Errorf("error does not mention %q:\n%v", text, err)
		}
	}
	if strings.Contains(err.Error(), s.dir) && !strings.Contains(err.Error(), "hugo cannot") {
		s.t.Errorf("error contains an absolute path:\n%v", err)
	}
}

func (s *site) path(name string) string { return filepath.Join(s.dir, filepath.FromSlash(name)) }

func (s *site) read(name string) string {
	s.t.Helper()
	b, err := os.ReadFile(s.path(name))
	if err != nil {
		s.t.Fatal(err)
	}
	return string(b)
}

func (s *site) write(name, body string) {
	s.t.Helper()
	if err := os.MkdirAll(filepath.Dir(s.path(name)), 0o755); err != nil {
		s.t.Fatal(err)
	}
	if err := os.WriteFile(s.path(name), []byte(body), 0o644); err != nil {
		s.t.Fatal(err)
	}
}

// script creates hugo.sh, which stands in for Hugo. No other test may start a
// process meanwhile: it would inherit the open file, and Linux refuses to execute
// a file that is open for writing.
func (s *site) script(body string) {
	s.t.Helper()
	syscall.ForkLock.RLock()
	defer syscall.ForkLock.RUnlock()
	if err := os.WriteFile(s.path("hugo.sh"), []byte("#!/bin/sh\n"+body), 0o755); err != nil {
		s.t.Fatal(err)
	}
}

// replace changes the only occurrence of a text in a file.
func (s *site) replace(name, old, new string) {
	s.t.Helper()
	body := s.read(name)
	if n := strings.Count(body, old); n != 1 {
		s.t.Fatalf("%s contains %q %d times, want once", name, old, n)
	}
	s.write(name, strings.Replace(body, old, new, 1))
}

func (s *site) page(name, frontMatter string) {
	s.t.Helper()
	s.write(name, "---\n"+strings.TrimSpace(frontMatter)+"\n---\n")
}

func (s *site) inventory(profile string) map[string]inventory.Asset {
	s.t.Helper()
	var inv inventory.Inventory
	if err := json.Unmarshal([]byte(s.read("build/podcasts/"+profile+"/inventory.json")), &inv); err != nil {
		s.t.Fatal(err)
	}
	assets := map[string]inventory.Asset{}
	for _, a := range inv.Assets {
		if _, ok := assets[a.Ref]; ok {
			s.t.Errorf("asset %s is listed twice", a.Ref)
		}
		assets[a.Ref] = a
	}
	return assets
}

func (s *site) catalog() content.Catalog {
	s.t.Helper()
	var c content.Catalog
	if err := json.Unmarshal([]byte(s.read("build/podcasts/production/catalog.json")), &c); err != nil {
		s.t.Fatal(err)
	}
	return c
}

// tree returns the contents of all files below dir.
func tree(t *testing.T, dir string) map[string]string {
	t.Helper()
	files := map[string]string{}
	list, err := listFiles(os.DirFS(dir))
	if err != nil {
		t.Fatal(err)
	}
	for _, f := range list {
		b, err := os.ReadFile(filepath.Join(dir, filepath.FromSlash(f.path)))
		if err != nil {
			t.Fatal(err)
		}
		files[f.path] = string(b)
	}
	return files
}

func sum(b string) string {
	h := sha256.Sum256([]byte(b))
	return hex.EncodeToString(h[:])
}

func sameTree(t *testing.T, what string, a, b map[string]string) {
	t.Helper()
	for name := range maps.Keys(a) {
		if other, ok := b[name]; !ok {
			t.Errorf("%s: %s is missing", what, name)
		} else if other != a[name] {
			t.Errorf("%s: %s differs", what, name)
		}
	}
	for name := range maps.Keys(b) {
		if _, ok := a[name]; !ok {
			t.Errorf("%s: %s is unexpected", what, name)
		}
	}
}

func TestReproducibleFromAnyPath(t *testing.T) {
	t.Parallel()
	a, b := newSite(t), newSite(t)
	authored := tree(t, a.dir)
	a.build()
	b.build()
	first := tree(t, a.path("build/podcasts/production"))
	sameTree(t, "another checkout path", first, tree(t, b.path("build/podcasts/production")))

	for name, body := range first {
		for _, secret := range []string{filepath.Dir(a.dir), hugoPath, os.TempDir() + "/"} {
			if strings.Contains(body, secret) {
				t.Errorf("%s contains the machine path %s", name, secret)
			}
		}
	}

	a.build()
	sameTree(t, "repeated build", first, tree(t, a.path("build/podcasts/production")))
	after := tree(t, a.dir)
	for _, files := range []map[string]string{authored, after} {
		// Hugo's lock may already be in the example site that was copied.
		maps.DeleteFunc(files, func(name, _ string) bool {
			return strings.HasPrefix(name, "build/podcasts/") || name == ".hugo_build.lock"
		})
	}
	sameTree(t, "authored files after a build", authored, after)
}

// TestConsumerCommand uses the module exactly as documented for other sites.
func TestConsumerCommand(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	cmd := exec.Command("go", "run", "git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts", "build", "--hugo", hugoPath)
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=-mod=readonly")
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for _, page := range []string{"index.html", "about/index.html", "ru/about/index.html", "@example-show/index.html", "field-notes/index.html"} {
		if body := s.read("build/podcasts/production/public/" + page); !strings.Contains(body, "<h1") {
			t.Errorf("%s has no heading", page)
		}
	}
}

// TestEmptyModuleCache is what a new checkout looks like without "make setup".
func TestEmptyModuleCache(t *testing.T) {
	t.Setenv("HUGO_CACHEDIR", filepath.Join(t.TempDir(), "cache"))
	newSite(t).fail("module cache", "hugo config")
}

func TestIdentityAndOrder(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.build()
	catalog := s.catalog()
	if len(catalog.Shows) != 2 {
		t.Fatalf("got %d shows, want 2", len(catalog.Shows))
	}
	show := catalog.Shows[0]
	ids := make([]string, 0, len(show.Episodes))
	episodes := map[string]content.Episode{}
	for _, e := range show.Episodes {
		ids = append(ids, e.ID)
		episodes[e.ID] = e
	}
	// "mixing" and "outtakes" are published at the same instant. The order by
	// ID alone would be different.
	if want := []string{"mixing", "outtakes", "pilot", "intro"}; !slices.Equal(ids, want) {
		t.Errorf("episodes are ordered %q, want %q", ids, want)
	}
	if !episodes["mixing"].PublishedAt.Equal(episodes["outtakes"].PublishedAt) {
		t.Error("the example should contain two episodes with equal publication times")
	}

	pilot := episodes["pilot"]
	const oldURL = "https://site.example.org/radio/@example-show/episodes/pilot/"
	if pilot.GUID.Value != oldURL || pilot.GUID.IsPermaLink != nil {
		t.Errorf("pilot GUID = %+v, want the old address without a flag", pilot.GUID)
	}
	if got := pilot.Pages["en"].URL; got != "https://site.example.org/radio/@example-show/episodes/getting-started/" {
		t.Errorf("pilot URL = %s", got)
	}
	if redirect := s.read("build/podcasts/production/public/@example-show/episodes/pilot/index.html"); !strings.Contains(redirect, pilot.Pages["en"].URL) {
		t.Error("the old route does not redirect to the new one")
	}
	if len(pilot.Pages) != 2 || len(show.Pages) != 2 {
		t.Error("the pilot and its show should each have two translations")
	}

	describe := func(b *bool) string {
		if b == nil {
			return "null"
		}
		return fmt.Sprint(*b)
	}
	for id, want := range map[string]string{"pilot": "false false", "mixing": "null true", "outtakes": "true true"} {
		if got := describe(episodes[id].Explicit) + " " + describe(episodes[id].EffectiveExplicit); got != want {
			t.Errorf("%s: stated and effective explicit = %s, want %s", id, got, want)
		}
	}
	wantCredits := []content.Credit{{Person: "ada", Group: "cast", Role: "host"}, {Person: "ada", Group: "crew", Role: "composer"}, {Person: "casey", Group: "cast", Role: "guest"}}
	if !slices.Equal(pilot.Credits, wantCredits) {
		t.Errorf("pilot credits = %+v, want %+v", pilot.Credits, wantCredits)
	}
	if episodes["outtakes"].License != nil || episodes["mixing"].License == nil {
		t.Error("the license should be inherited by mixing and declined by outtakes")
	}

	// The rendered list has the same order, in both languages.
	link := regexp.MustCompile(`data-podcast-episode="([^"]+)"`)
	for _, page := range []string{"@example-show/index.html", "ru/@example-show/index.html"} {
		var got []string
		for _, m := range link.FindAllStringSubmatch(s.read("build/podcasts/production/public/"+page), -1) {
			got = append(got, m[1])
		}
		if !slices.Equal(got, ids) {
			t.Errorf("%s lists %q, want %q", page, got, ids)
		}
	}
	if _, err := os.Stat(s.path("build/podcasts/production/public/legacy/dusk.html")); err != nil {
		t.Error("the explicit legacy path was not kept")
	}
}

// TestRename moves an episode page and expects only its address to change.
func TestRename(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.build()
	before := s.catalog().Shows[1].Episodes
	assets := s.read("build/podcasts/production/inventory.json")

	body := s.read(dawnFile)
	if err := os.Remove(s.path(dawnFile)); err != nil {
		t.Fatal(err)
	}
	s.write("content/en/field-notes/episodes/first-light.md", strings.Replace(body, "aliases:", "aliases:\n  - /field-notes/episodes/dawn/", 1))
	s.build()
	after := s.catalog().Shows[1].Episodes
	if s.read("build/podcasts/production/inventory.json") != assets {
		t.Error("renaming a page changed the media inventory")
	}
	for i := range after {
		if after[i].ID == "dawn" {
			if got := after[i].Pages["en"].URL; !strings.HasSuffix(got, "/field-notes/episodes/first-light/") {
				t.Errorf("new URL = %s", got)
			}
		}
		after[i].Pages = before[i].Pages
	}
	if a, b := mustJSON(t, before), mustJSON(t, after); a != b {
		t.Errorf("renaming changed more than the address:\n%s\n%s", a, b)
	}
	if _, err := os.Stat(s.path("build/podcasts/production/public/field-notes/episodes/dawn/index.html")); err != nil {
		t.Error("the old route has no redirect")
	}
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestInvalidSites(t *testing.T) {
	t.Parallel()
	const episode = `
title: Extra
date: 2024-06-01T00:00:00Z
type: podcast-episode
podcast:
  id: extra
  guid: extra
  audio: field-notes/dawn.mp3
`
	extra := "content/en/field-notes/episodes/extra.md"
	for name, tc := range map[string]struct {
		change func(*site)
		want   []string
	}{
		"duplicate episode ID": {
			func(s *site) { s.page(extra, strings.Replace(episode, "id: extra", "id: dawn", 1)) },
			[]string{"duplicate episode ID \"dawn\"", "episodes/extra.md", "episodes/dawn.md"},
		},
		"duplicate GUID in a show": {
			func(s *site) {
				s.page(extra, strings.Replace(episode, "guid: extra", `guid: "http://old.example.net/?p=12"`, 1))
			},
			[]string{"podcast.guid", "is already used by episode", "of the same show"},
		},
		"duplicate show ID": {
			func(s *site) {
				s.page("content/en/other/_index.md", "title: Other\ntype: podcast-show\npodcast:\n  id: field-notes")
			},
			[]string{"duplicate show ID \"field-notes\"", "other/_index.md", "field-notes/_index.md"},
		},
		"missing person": {
			func(s *site) { s.page(extra, episode+"  credits: [{person: nobody, roles: [host]}]") },
			[]string{"episodes/extra.md", "podcast.credits[0].person", `"nobody"`},
		},
		"missing media file": {
			func(s *site) { s.page(extra, strings.Replace(episode, "dawn.mp3", "absent.mp3", 1)) },
			[]string{"episodes/extra.md", "podcast.audio", "field-notes/absent.mp3"},
		},
		"missing shared asset": {
			func(s *site) { s.page(extra, episode+"  artwork: {ref: absent}") },
			[]string{"podcast.artwork.ref", `"absent"`},
		},
		"source traversal": {
			func(s *site) { s.page(extra, strings.Replace(episode, "field-notes/dawn.mp3", "../hugo.toml", 1)) },
			[]string{"podcast.audio.source", `".."`},
		},
		"destination traversal": {
			func(s *site) {
				s.page(extra, strings.Replace(episode, "field-notes/dawn.mp3", "{source: field-notes/dawn.mp3, destination: ../../x.mp3}", 1))
			},
			[]string{"podcast.audio.destination", `".."`},
		},
		"unknown mode": {
			func(s *site) {
				s.page(extra, strings.Replace(episode, "field-notes/dawn.mp3", "{source: field-notes/dawn.mp3, mode: r2}", 1))
			},
			[]string{"podcast.audio.mode", `"r2"`, `"local"`, `"s3"`},
		},
		"two assets with one destination": {
			func(s *site) { s.page(extra, episode) },
			[]string{"/field-notes/dawn.mp3", "episode/field-notes/dawn/audio", "episode/field-notes/extra/audio"},
		},
		"alias on a page": {
			func(s *site) { s.page("content/en/clash.md", "title: Clash\naliases: [/field-notes/episodes/dawn/]") },
			[]string{"/field-notes/episodes/dawn/index.html", "an alias of content file clash.md", "content file field-notes/episodes/dawn.md"},
		},
		"alias spelled as an index file": {
			func(s *site) { s.page("content/en/clash.md", "title: Clash\naliases: [/about/index.html]") },
			[]string{"/about/index.html", "an alias of content file clash.md", "content file about.md"},
		},
		"page on a translated route": {
			func(s *site) { s.page("content/en/clash.md", "title: Clash\nurl: /ru/about/") },
			[]string{"/ru/about/index.html", "clash.md (en)", "about.md (ru)"},
		},
		"ordinary page on a show": {
			func(s *site) { s.page("content/en/clash.md", "title: Clash\nurl: /@example-show/") },
			[]string{"/@example-show/index.html", "clash.md", "@example-show/_index.md"},
		},
		"page differs from a podcast page by case": {
			func(s *site) { s.page("content/en/clash.md", "title: Clash\nurl: /Field-Notes/") },
			[]string{"letter case", "clash.md", "field-notes/_index.md"},
		},
		"static file on a feed": {
			func(s *site) { s.write("static/feeds/field-notes.xml", "x") },
			[]string{"/feeds/field-notes.xml", "static file", `the feed of show "field-notes"`},
		},
		"static file on a page": {
			func(s *site) { s.write("static/about/index.html", "x") },
			[]string{"/about/index.html", "static file", "about.md"},
		},
		"static file on a local asset": {
			func(s *site) { s.write("static/texts/dawn.srt", "x") },
			[]string{"/texts/dawn.srt", "static file", "episode/field-notes/dawn/transcript/en.srt"},
		},
		"feed on Hugo's own feed": {
			func(s *site) { s.replace("content/en/field-notes/_index.md", "/feeds/field-notes.xml", "index.xml") },
			[]string{"/field-notes/index.xml", `the feed of show "field-notes"`, "field-notes/_index.md"},
		},
		"asset in the way of a directory": {
			func(s *site) {
				s.page(extra, strings.Replace(episode, "field-notes/dawn.mp3", "{source: field-notes/dawn.mp3, destination: about}", 1))
			},
			[]string{"needs a directory", "about.md", "episode/field-notes/extra/audio"},
		},
		"audio in a page bundle": {
			func(s *site) {
				s.page("content/en/field-notes/episodes/extra/index.md", episode)
				s.write("content/en/field-notes/episodes/extra/raw.mp3", "x")
			},
			[]string{`"raw.mp3"`, "media root"},
		},
		"audio beside the episodes of an archive section": {
			func(s *site) { s.write("content/en/@example-show/episodes/raw.mp3", "x") },
			[]string{`"raw.mp3"`, "media root", "episodes/_index.md"},
		},
		"credentials in the configuration": {
			func(s *site) {
				s.replace("hugo.toml", `publicBaseURL = "https://media.example.org/"`, "publicBaseURL = \"https://media.example.org/\"\nsecretAccessKey = \"hunter2\"")
			},
			[]string{"params.podcasts", "unknown field"},
		},
		"media root in a Hugo directory": {
			func(s *site) {
				s.replace("hugo.toml", "[params.podcasts.media]", "[params.podcasts.media]\nroot = \"static/media\"")
			},
			[]string{"params.podcasts.media.root", `"static"`},
		},
		"media root outside the site": {
			func(s *site) {
				s.replace("hugo.toml", "[params.podcasts.media]", "[params.podcasts.media]\nroot = \"../media\"")
			},
			[]string{"params.podcasts.media.root"},
		},
		"symlink out of the media root": {
			func(s *site) {
				if err := os.Symlink("../../hugo.toml", s.path("media/texts/escape.srt")); err != nil {
					s.t.Fatal(err)
				}
				s.page(extra, episode+"  transcripts: [{source: texts/escape.srt}]")
			},
			[]string{"podcast.transcripts[0]", "texts/escape.srt"},
		},
		"separate base URL for a language": {
			func(s *site) {
				s.replace("hugo.toml", "[languages.ru]", "[languages.ru]\nbaseURL = \"https://ru.example.org/\"")
			},
			[]string{"languages.ru.baseURL"},
		},
		"separate settings for a language": {
			func(s *site) {
				s.write("hugo.toml", s.read("hugo.toml")+"\n[languages.ru.params.podcasts.media]\nmode = \"s3\"\n")
			},
			[]string{"languages.ru.params.podcasts", "cannot differ"},
		},
		"show as the home page": {
			func(s *site) { s.page("content/en/_index.md", "title: Home\ntype: podcast-show\npodcast:\n  id: home") },
			[]string{"below the home page"},
		},
		"relative base URL": {
			func(s *site) { s.replace("hugo.toml", "https://site.example.org/radio/", "/radio/") },
			[]string{"baseURL", "absolute"},
		},
		"output that Hugo does not list": {
			// Hugo renders the page but hides it from the catalog.
			func(s *site) {
				s.page("content/en/clash.md", "title: Clash\nurl: /about/\nbuild: {list: never}")
			},
			[]string{"more than once", "about/index.html"},
		},
		"media root is a symlink out of the site": {
			func(s *site) {
				outside := filepath.Join(filepath.Dir(s.dir), "elsewhere")
				if err := errors.Join(os.Rename(s.path("media"), outside), os.Symlink(outside, s.path("media"))); err != nil {
					s.t.Fatal(err)
				}
			},
			[]string{"params.podcasts.media.root", "leads outside"},
		},
		"translation without its primary page": {
			func(s *site) { s.replace(pilotFile, "type: podcast-episode", "type: podcast-episode\ndraft: true") },
			[]string{"getting-started.md (ru)", "draft"},
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			tc.change(s)
			_, err := Build(s.options())
			if err != nil && strings.Contains(err.Error(), "hunter2") {
				t.Error("the error repeats a secret")
			}
			s.fail(tc.want...)
			if exists(s.path("build/podcasts/production/inventory.json")) || exists(s.path("build/podcasts/production/public")) {
				t.Error("a failed build left results behind")
			}
		})
	}
}

// TestModes compares the inventory with what the templates render.
func TestModes(t *testing.T) {
	t.Parallel()
	const (
		siteBase  = "https://site.example.org/radio/"
		mediaBase = "https://media.example.org/"
	)
	for name, tc := range map[string]struct {
		change func(*site)
		modes  map[string]string // reference to mode
	}{
		"mixed": {func(*site) {}, map[string]string{
			"episode/example-show/pilot/audio": "s3", "episode/example-show/pilot/transcript/en.srt": "local", "episode/field-notes/dawn/audio": "local",
		}},
		"site default s3 with local overrides": {func(s *site) {
			s.replace("hugo.toml", `mode = "local"`, `mode = "s3"`)
			s.replace(dawnFile, "audio: field-notes/dawn.mp3", "audio: {source: field-notes/dawn.mp3, mode: local}")
		}, map[string]string{
			"episode/example-show/pilot/audio": "s3", "episode/example-show/pilot/transcript/en.srt": "s3", "episode/field-notes/dawn/audio": "local", "person/ada/avatar": "s3",
		}},
		"s3 only": {func(s *site) { s.replace("hugo.toml", `mode = "local"`, `mode = "s3"`) }, nil},
		"local only": {func(s *site) {
			for _, e := range []string{"getting-started", "part-one-and-two", "outtakes", "trailer"} {
				s.replace("content/en/@example-show/episodes/"+e+".md", "mode: s3", "mode: local")
			}
			s.replace("content/en/@example-show/_index.md", "mode: s3", "mode: local")
		}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			tc.change(s)
			public := s.build()
			assets := s.inventory("production")
			for ref, mode := range tc.modes {
				if assets[ref].Mode != mode {
					t.Errorf("%s has mode %q, want %q", ref, assets[ref].Mode, mode)
				}
			}
			for ref, a := range assets {
				if want, only := strings.CutSuffix(name, " only"); only && a.Mode != want {
					t.Errorf("%s has mode %q, want %q", ref, a.Mode, want)
				}
				base := siteBase
				if a.Mode == "s3" {
					base = mediaBase
					if !strings.HasPrefix(a.Destination, "shows/") {
						t.Errorf("%s: object key %q lacks the prefix", ref, a.Destination)
					}
				}
				if !strings.HasPrefix(a.PublicURL, base) {
					t.Errorf("%s: public URL %s is not below %s", ref, a.PublicURL, base)
				}
				body := s.read("media/" + a.Source)
				if a.Size != int64(len(body)) || a.Digest != sum(body) {
					t.Errorf("%s: size or digest does not match %s", ref, a.Source)
				}
			}
			checkRenderedAssets(t, public, assets)
			checkPublishedAssets(t, s, public, assets)
		})
	}
}

var (
	assetElement = regexp.MustCompile(`<[a-z]+[^>]*data-podcast-asset="([^"]+)"[^>]*>`)
	linkTarget   = regexp.MustCompile(`(?:href|src)="([^"]*)"`)
)

// checkRenderedAssets expects each asset in the HTML with its effective URL.
func checkRenderedAssets(t *testing.T, public string, assets map[string]inventory.Asset) {
	t.Helper()
	rendered := map[string]bool{}
	for name, body := range tree(t, public) {
		if path.Ext(name) != ".html" {
			continue
		}
		for _, m := range assetElement.FindAllStringSubmatch(body, -1) {
			ref := html.UnescapeString(m[1])
			a, ok := assets[ref]
			if !ok {
				t.Errorf("%s refers to %s, which is not in the inventory", name, ref)
				continue
			}
			target := linkTarget.FindStringSubmatch(m[0])
			if target == nil {
				t.Errorf("%s has no address in %s", ref, m[0])
				continue
			}
			rendered[ref] = true
			if got := html.UnescapeString(target[1]); got != a.EffectiveURL {
				t.Errorf("%s links %s to %s, want %s", name, ref, got, a.EffectiveURL)
			}
		}
		for _, a := range assets {
			if a.Kind == "audio" && strings.Contains(body, a.Digest) && !strings.Contains(body, fmt.Sprint(a.Size)) {
				t.Errorf("%s shows the digest of %s without its size", name, a.Ref)
			}
		}
	}
	feed := readFile(t, filepath.Join(public, exampleFeed))
	for ref, a := range assets {
		if strings.HasPrefix(ref, "show/example-show/trailer/") {
			// A trailer that is not an episode is in the feed only.
			if rendered[ref] || !strings.Contains(feed, `<podcast:trailer url="`+a.EffectiveURL+`"`) {
				t.Errorf("%s is on a page or not in the feed", ref)
			}
		} else if !rendered[ref] && a.Kind == "audio" {
			t.Errorf("%s is not linked from any page", ref)
		}
	}
}

func TestWorkedExample(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.build()
	assets := s.inventory("production")
	mixing := assets["episode/example-show/mixing/audio"]
	if mixing.Destination != "shows/sample/Part 1+2-v2.mp3" || mixing.PublicURL != "https://media.example.org/shows/sample/Part%201%2B2-v2.mp3" || mixing.MIMEType != "audio/mpeg" {
		t.Errorf("mixing audio = %+v", mixing)
	}
	pilot := assets["episode/example-show/pilot/audio"]
	if pilot.LegacyURL != "https://site.example.org/radio/audio/old-name.mp3" || pilot.EffectiveURL != pilot.LegacyURL || pilot.Destination != "shows/example-show/pilot.mp3" {
		t.Errorf("pilot audio = %+v", pilot)
	}
	text := assets["episode/example-show/pilot/transcript/en.srt"]
	if text.PublicURL != "https://site.example.org/radio/texts/pilot.en.srt" || text.MIMEType != "application/x-subrip" {
		t.Errorf("pilot transcript = %+v", text)
	}
	if got := assets["episode/example-show/pilot/chapters"].MIMEType; got != "application/json+chapters" {
		t.Errorf("chapters type = %q", got)
	}
	if got := assets["shared/bonus-cover"].UsedBy; !slices.Equal(got, []string{"episode/example-show/intro/artwork", "episode/example-show/outtakes/artwork"}) {
		t.Errorf("the shared cover is used by %q", got)
	}
}

// publishedExampleObjects lists every object which the example site has ever
// published to S3, with its SHA-256. A bucket may still hold any of them.
var publishedExampleObjects = map[string]string{
	"shows/example-show/outtakes.mp3": "32fb63f37efbd189eca8b72ea4e2d5e834bbde6d5e104e9ebd813e78041e08dd",
	"shows/example-show/pilot.mp3":    "1312d81615b5dc7185c073aa56e943c0764749689f66dbb22271f7c739599a12",
	"shows/example-show/teaser.mp3":   "19ae8c7912abed2df0544bc03ea7542036511e5b6582fcb48d79fdf457f0d427",
	"shows/example-show/trailer.mp3":  "bdbb4733a2ec7f3f192cee96ae28c6cc61b8ac086b8b8fbc2809dd5cd38eda81",
	"shows/sample/Part 1+2.mp3":       "2fe03dbb21c89121652025498dc0d2dc6d7ddc8422029f19110d20d1aa5a0b8f", // retired
	"shows/sample/Part 1+2-v2.mp3":    "8f1a3edc2a617589209f7cbee5c4eb4e8af4f04b9749698c35b2532cfffeb1ae",
}

// TestExampleObjectsAreNeverReplaced keeps the example publishable over what an
// older version of it has published.
func TestExampleObjectsAreNeverReplaced(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.build()
	for ref, a := range s.inventory("production") {
		if a.Mode == inventory.S3 && publishedExampleObjects[a.Destination] != a.Digest {
			t.Errorf("%s: %q with SHA-256 %s is not in publishedExampleObjects. Published objects are never overwritten: "+
				"give changed contents a new destination and add a line; never edit a line.", ref, a.Destination, a.Digest)
		}
	}
}

func TestChangedAndRemovedMedia(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.build()
	const ref = "episode/field-notes/dawn/transcript/en.srt"
	before := s.inventory("production")[ref]

	body := []byte(s.read("media/texts/dawn.srt"))
	body[len(body)-2] ^= 1
	s.write("media/texts/dawn.srt", string(body))
	s.build()
	after := s.inventory("production")[ref]
	if after.Size != before.Size || after.Digest == before.Digest || after.Digest != sum(string(body)) {
		t.Errorf("after a same-size change: %+v, before: %+v", after, before)
	}

	if err := os.Remove(s.path(dawnFile)); err != nil {
		t.Fatal(err)
	}
	s.build()
	for ref := range s.inventory("production") {
		if strings.HasPrefix(ref, "episode/field-notes/dawn/") {
			t.Errorf("%s survived the removal of its episode", ref)
		}
	}
	if exists(s.path("build/podcasts/production/public/field-notes/episodes/dawn")) {
		t.Error("the page of a removed episode survived")
	}
	fresh := newSite(t)
	fresh.write("media/texts/dawn.srt", string(body))
	if err := os.Remove(fresh.path(dawnFile)); err != nil {
		t.Fatal(err)
	}
	fresh.build()
	sameTree(t, "clean and repeated build", tree(t, fresh.path("build")), tree(t, s.path("build")))
}

func TestNothingPrivateIsPublished(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	output := tree(t, s.build())
	assets := s.inventory("production")
	for ref, a := range assets {
		if strings.HasPrefix(a.Source, "private/") {
			t.Errorf("%s selects %s for publication", ref, a.Source)
		}
	}
	digests := map[string]string{}
	for name, body := range tree(t, s.path("media")) {
		digests[sum(body)] = name
	}
	digests[sum(s.read("build/podcasts/production/inventory.json"))] = "the inventory"
	digests[sum(s.read("build/podcasts/production/catalog.json"))] = "the catalog"
	digests[sum(s.read("build/podcasts/production/feeds.json"))] = "the manifest"
	for name, body := range output {
		// Only a selected local asset may repeat a file of the media root.
		if private, ok := digests[sum(body)]; ok && !isLocalDestination(assets, name, sum(body)) {
			t.Errorf("%s publishes %s", name, private)
		}
		for _, text := range []string{marker, "private/", "hugo-podcasts/inventory", "podcasts-catalog"} {
			if strings.Contains(body, text) {
				t.Errorf("%s contains %q", name, text)
			}
		}
	}
	checkPublishedAssets(t, s, s.path("build/podcasts/production/public"), assets)
}

func TestVerifyFindsLeaks(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ from, to string }{
		"unreferenced media": {"media/private/unreferenced.mp3", "static/files/a.mp3"},
		"draft media":        {"media/private/unreleased.mp3", "static/files/a.bin"},
		"s3 source":          {"media/example-show/pilot.mp3", "static/files/pilot.mp3"},
		"page resource":      {"media/private/unreferenced.mp3", "content/en/news/index/raw.mp3"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			if name == "page resource" {
				s.page("content/en/news/index/index.md", "title: News")
			}
			s.write(tc.to, s.read(tc.from))
			s.fail("must not be in the site output", path.Base(tc.from), path.Base(tc.to))
			if exists(s.path("build/podcasts/production/public")) {
				t.Error("the leaking site was kept")
			}
		})
	}

	t.Run("missing page and occupied feed", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		public := s.build()
		if err := os.Rename(filepath.Join(public, "field-notes/episodes/dawn/index.html"), filepath.Join(public, "@example-show/feed.xml")); err != nil {
			t.Fatal(err)
		}
		err := Verify(s.options(), public)
		for _, want := range []string{`episode "dawn" of show "field-notes"`, "was not rendered", `show "example-show"`, "reserved for its feed"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("Verify = %v, want %q", err, want)
			}
		}
	})
	t.Run("replaced local asset", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		public := s.build()
		if err := os.WriteFile(filepath.Join(public, "images/example-show-cover.png"), []byte("x"), 0o644); err != nil {
			t.Fatal(err)
		}
		if err := Verify(s.options(), public); err == nil || !strings.Contains(err.Error(), `asset "show/example-show/artwork"`) {
			t.Errorf("Verify = %v, want an error about the cover", err)
		}
	})
	t.Run("internal files", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		public := s.build()
		for _, name := range []string{catalogFile, inventoryFile, manifestFile} {
			if err := os.WriteFile(filepath.Join(public, "data.json"), []byte(s.read("build/podcasts/production/"+name)), 0o644); err != nil {
				t.Fatal(err)
			}
			wantError(t, name, Verify(s.options(), public), `output file "data.json"`, "the internal "+name)
		}
	})
}

func TestPreviewIsSeparate(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.build()
	production := tree(t, s.path("build/podcasts/production"))
	// A new draft may lack a GUID; that is an error only in production.
	draft := "content/en/@example-show/episodes/unreleased.md"
	s.write(draft, regexp.MustCompile(`(?m)^  guid:.*\n(    .*\n)*`).ReplaceAllString(s.read(draft), ""))

	o := s.options()
	o.Preview = true
	public, err := Build(o)
	if err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	if !strings.Contains(s.log.String(), "warning: ") || !strings.Contains(s.log.String(), "podcast.guid") {
		t.Error("a preview should warn about a missing GUID")
	}
	var sources []string
	for _, a := range s.inventory("preview") {
		if strings.HasPrefix(a.Source, "private/") {
			sources = append(sources, a.Source)
		}
	}
	slices.Sort(sources)
	if want := []string{"private/retired.mp3", "private/scheduled.mp3", "private/unreleased.mp3"}; !slices.Equal(sources, want) {
		t.Errorf("the preview selects %q, want %q", sources, want)
	}
	if !exists(filepath.Join(public, "@example-show/episodes/unreleased/index.html")) {
		t.Error("the preview does not contain the draft")
	}
	sameTree(t, "production after a preview", production, tree(t, s.path("build/podcasts/production")))

	// A site configuration cannot smuggle drafts into production.
	s.write("hugo.toml", "buildDrafts = true\nbuildFuture = true\nbuildExpired = true\n"+s.read("hugo.toml"))
	s.build()
	sameTree(t, "production with buildDrafts", production, tree(t, s.path("build/podcasts/production")))
}

// TestPlainHugo covers sites which run Hugo themselves between prepare and verify.
func TestPlainHugo(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	hugo := func() (string, error) {
		cmd := exec.Command(hugoPath, "--noBuildLock")
		cmd.Dir = s.dir
		cmd.Env = append(os.Environ(), "HUGO_MODULE_PROXY=off")
		out, err := cmd.CombinedOutput()
		return string(out), err
	}
	if out, err := hugo(); err == nil || !strings.Contains(out, `run "podcasts prepare" before hugo`) {
		t.Errorf("hugo without prepare: %v\n%s", err, out)
	}
	if err := Prepare(s.options()); err != nil {
		t.Fatal(err)
	}
	if out, err := hugo(); err != nil {
		t.Fatalf("hugo after prepare: %v\n%s", err, out)
	}
	err := Verify(s.options(), s.path("public"))
	for _, want := range []string{`asset "show/example-show/artwork": output file "images/example-show-cover.png" is missing`, "copy-media"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Verify without the media = %v, want %q", err, want)
		}
	}
	copyMedia := func() {
		t.Helper()
		if err := CopyMedia(s.options(), s.path("public")); err != nil {
			t.Fatalf("CopyMedia = %v", err)
		}
		if err := Verify(s.options(), s.path("public")); err != nil {
			t.Errorf("Verify = %v", err)
		}
	}
	copyMedia()
	checkPublishedAssets(t, s, s.path("public"), s.inventory("production"))
	s.log.Reset()
	copyMedia() // nothing left to do
	if !strings.Contains(s.log.String(), "0 copied") {
		t.Errorf("a repeated copy: %s", &s.log)
	}

	// An outdated file is never overwritten; Hugo removes it.
	transcript := s.read("media/texts/dawn.srt")
	s.write("media/texts/dawn.srt", transcript+"more\n")
	if err := os.Rename(s.path("public/texts/dawn.srt"), s.path("dawn.kept")); err != nil {
		t.Fatal(err)
	}
	if err := CopyMedia(s.options(), s.path("public")); err == nil || !strings.Contains(err.Error(), "run prepare again") {
		t.Errorf("CopyMedia before prepare = %v", err)
	}
	if err := os.Rename(s.path("dawn.kept"), s.path("public/texts/dawn.srt")); err != nil {
		t.Fatal(err)
	}
	if err := Prepare(s.options()); err != nil {
		t.Fatal(err)
	}
	err = CopyMedia(s.options(), s.path("public"))
	for _, want := range []string{`output file "texts/dawn.srt" has different contents`, "hugo --cleanDestinationDir"} {
		if err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("CopyMedia over an old file = %v, want %q", err, want)
		}
	}
	if got := s.read("public/texts/dawn.srt"); got != transcript {
		t.Error("CopyMedia has overwritten a file")
	}
	clean := exec.Command(hugoPath, "--noBuildLock", "--cleanDestinationDir")
	clean.Dir = s.dir
	clean.Env = append(os.Environ(), "HUGO_MODULE_PROXY=off")
	if out, err := clean.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	copyMedia()

	inventoryFile := "build/podcasts/production/inventory.json"
	prepared := s.read(inventoryFile)
	s.write(inventoryFile, strings.Replace(prepared, "episode/field-notes/dusk/audio", "episode/field-notes/other/audio", 1))
	if out, err := hugo(); err == nil || !strings.Contains(out, `asset "episode/field-notes/dusk/audio" is not in the inventory`) {
		t.Errorf("hugo with an incomplete inventory: %v\n%s", err, out)
	}
	s.write(inventoryFile, prepared)

	// Everything that was resolved must still be the same.
	chapters := s.read("media/chapters/pilot.json")
	s.write("media/chapters/pilot.json", chapters+" ")
	if err := Verify(s.options(), s.path("public")); err == nil || !strings.Contains(err.Error(), "chapters/pilot.json") {
		t.Errorf("Verify with changed media = %v", err)
	}
	s.write("media/chapters/pilot.json", chapters)
	for _, change := range [][3]string{
		{"hugo.toml", `prefix = "shows/"`, `prefix = "other/"`},
		{"data/podcasts/assets.yaml", "source: images/bonus-cover.png", "source: images/ada.png"},
	} {
		s.replace(change[0], change[1], change[2])
		if out, err := hugo(); err == nil || !strings.Contains(out, "settings or data that have changed") {
			t.Errorf("hugo after a change of %s: %v\n%s", change[0], err, out)
		}
		s.replace(change[0], change[2], change[1])
	}
	s.replace(dawnFile, "id: dawn", "id: daybreak")
	if out, err := hugo(); err == nil || !strings.Contains(out, "has changed since the catalog was prepared") {
		t.Errorf("hugo with an outdated catalog: %v\n%s", err, out)
	}
}

func TestUglyURLs(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("hugo.toml", "uglyURLs = true\n"+s.read("hugo.toml"))
	public := s.build()
	if !exists(filepath.Join(public, "@example-show/episodes/pilot.html")) || !exists(filepath.Join(public, "2024/dawn.html")) {
		t.Error("the aliases were not rendered as files")
	}
	s.page("content/en/clash.md", "title: Clash\nurl: /@example-show/episodes/pilot.html")
	s.fail("/@example-show/episodes/pilot.html", "an alias of content file @example-show/episodes/getting-started.md", "clash.md")
}

// TestOrdinaryFilesDoNotConflict covers files that Hugo publishes side by side.
func TestOrdinaryFilesDoNotConflict(t *testing.T) {
	t.Parallel()
	for name, config := range map[string]string{"pretty": "", "ugly": "uglyURLs = true\n"} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.write("hugo.toml", config+s.read("hugo.toml"))
			s.page("content/en/license.md", "title: License")
			want := map[string]string{
				"static/LICENSE":                       "LICENSE",
				"content/en/pictures/home.txt":         "pictures/home.txt",
				"content/ru/pictures/ru.txt":           "ru/pictures/ru.txt",
				"content/en/posts/one/notes.txt":       "posts/one/notes.txt",
				"content/en/posts/two/notes.txt":       "posts/two/notes.txt",
				"content/en/posts/three/notes.txt":     "posts/3/notes.txt",
				"content/en/posts/renamed/a.txt":       "posts/renamed/a.txt",
				"content/en/posts/renamed/notes/b.txt": "posts/renamed/notes/b.txt",
			}
			s.page("content/en/posts/one/index.md", "title: One")
			s.page("content/en/posts/two/index.md", "title: Two")
			s.page("content/en/posts/three/index.md", "title: Three\nurl: /posts/3.html")
			s.page("content/en/posts/renamed/index.md", "title: Renamed\nresources: [{src: a.txt, name: notes}]")
			for source := range want {
				s.write(source, source)
			}
			public := tree(t, s.build())
			for source, target := range want {
				if public[target] != source {
					t.Errorf("%s was not published as %s", source, target)
				}
			}
		})
	}
}

// TestUnwrittenFilesDoNotConflict covers pages and aliases that Hugo skips.
func TestUnwrittenFilesDoNotConflict(t *testing.T) {
	t.Parallel()
	t.Run("build options", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		s.page("content/en/old.md", "title: Old\naliases: [/new/]\nbuild: {render: never}")
		s.page("content/en/new.md", "title: New")
		s.page("content/en/external.md", "title: External\nbuild: {render: link}")
		s.write("static/external/index.html", "static page")
		public := tree(t, s.build())
		if public["external/index.html"] != "static page" || !strings.Contains(public["new/index.html"], "<h1>New</h1>") {
			t.Error("the static file or the new page is not in the output")
		}
	})
	t.Run("disabled aliases", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		s.write("hugo.toml", "disableAliases = true\n"+s.read("hugo.toml"))
		s.page("content/en/old.md", "title: Old\naliases: [/new/]")
		s.page("content/en/new.md", "title: New")
		if body := tree(t, s.build())["new/index.html"]; !strings.Contains(body, "<h1>New</h1>") {
			t.Error("the new page is not in the output")
		}
	})
	t.Run("own parameters", func(t *testing.T) {
		t.Parallel()
		s := newSite(t)
		// Not what Hugo expects in these fields, but it accepts them.
		s.page("content/en/one.md", "title: One\nresources: [a, b]")
		s.page("content/en/two.md", "title: Two\nresources: text")
		s.page("content/en/three.md", "title: Three\nresources: {name: x}")
		s.build()
	})
}

// TestServeEnvironment expects the data and the server to use one configuration.
func TestServeEnvironment(t *testing.T) {
	for _, name := range []string{"HUGO_ENVIRONMENT", "HUGO_ENV"} {
		t.Setenv(name, "")
	}
	s := newSite(t)
	s.write("config/development/params.toml", "[podcasts.media.s3]\nprefix = \"dev/\"\n")
	// Stands in for Hugo, but only records how the server would be started.
	s.script("if [ \"$1\" = server ]; then echo \"$@\" > server.txt; else exec '" + hugoPath + "' \"$@\"; fi\n")
	o := s.options()
	o.Hugo = s.path("hugo.sh")
	port := testPort(t) // Serve listens itself, and 1313 may be in use
	if err := Serve(o, port); err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	if got := s.inventory(fmt.Sprintf("serve-%d", port))["episode/example-show/pilot/audio"].Destination; !strings.HasPrefix(got, "dev/") {
		t.Errorf("object key %q does not use the development settings", got)
	}
	if got := s.read("server.txt"); !strings.Contains(got, "--environment development") {
		t.Errorf("the server was started with %s", got)
	}
}

// TestMinifiedOutput makes sure that authored strings reach the catalog as they
// are even if the site minifies its HTML.
func TestMinifiedOutput(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("hugo.toml", s.read("hugo.toml")+"\n[minify]\nminifyOutput = true\n")
	const guid = "a  <b>b</b> &amp; <!-- c -->  d"
	s.replace(dawnFile, `"http://old.example.net/?p=12"`+"\n    isPermaLink: true", `"`+guid+`"`+"\n    isPermaLink: false")
	s.build()
	for _, e := range s.catalog().Shows[1].Episodes {
		if e.ID == "dawn" && e.GUID.Value != guid {
			t.Errorf("GUID = %q, want %q", e.GUID.Value, guid)
		}
	}
}

// TestSiteIsUnaffected checks that importing the module does not change how
// Hugo treats ordinary files.
func TestSiteIsUnaffected(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("assets/note.html", "<p>note</p>")
	s.replace("layouts/home.html", "{{ .Content }}", `{{ .Content }}<i>{{ (resources.Get "note.html").MediaType.Type }}</i>`)
	if body := s.read(relative(t, s.dir, filepath.Join(s.build(), "index.html"))); !strings.Contains(body, "<i>text/html</i>") {
		t.Error("an HTML resource of the site has another media type")
	}
}

func relative(t *testing.T, base, name string) string {
	t.Helper()
	rel, err := filepath.Rel(base, name)
	if err != nil {
		t.Fatal(err)
	}
	return filepath.ToSlash(rel)
}

func TestLanguageWithoutStrings(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	config := s.read("hugo.toml")
	config = strings.Replace(config, `defaultContentLanguage = "en"`, `defaultContentLanguage = "de"`, 1)
	config = strings.Replace(config, "[languages.en]", "[languages.de]", 1)
	s.write("hugo.toml", config)
	if _, err := Build(s.options()); err == nil || !strings.Contains(s.log.String(), "i18n/de.toml") {
		t.Errorf("a language without strings: %v\n%s", err, &s.log)
	}
	if exists(s.path("build/podcasts/production/inventory.json")) {
		t.Error("the inventory of a failed build was kept")
	}
	s.write("i18n/de.toml", s.read("../i18n/en.toml"))
	s.build()
}

func TestBaseURLAndLanguageRoots(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("hugo.toml", "defaultContentLanguageInSubdir = true\n"+s.read("hugo.toml"))
	o := s.options()
	o.BaseURL = "https://podcasts.example.net"
	if _, err := Build(o); err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	show := s.catalog().Shows[0]
	if got := show.Pages["en"].URL; got != "https://podcasts.example.net/en/@example-show/" {
		t.Errorf("show URL = %s", got)
	}
	if got := show.Feed.URL; got != "https://podcasts.example.net/en/@example-show/feed.xml" {
		t.Errorf("feed URL = %s", got)
	}
	if got := s.inventory("production")["episode/field-notes/dawn/audio"].PublicURL; got != "https://podcasts.example.net/field-notes/dawn.mp3" {
		t.Errorf("audio URL = %s", got)
	}
}

// TestFailureAfterSuccess checks what a failed or interrupted build leaves.
func TestFailureAfterSuccess(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	brackets := filepath.Join(filepath.Dir(s.dir), "site [1")
	if err := os.Rename(s.dir, brackets); err != nil {
		t.Fatal(err)
	}
	s.dir = brackets
	output := tree(t, s.build())
	s.write("build/podcasts/production/run-123/public/index.html", "interrupted")
	s.replace(dawnFile, "audio: field-notes/dawn.mp3", "audio: field-notes/absent.mp3")
	s.fail("field-notes/absent.mp3")
	left := tree(t, s.path("build/podcasts/production"))
	for name := range left {
		if !strings.HasPrefix(name, "public/") {
			t.Errorf("a failed build left %s behind", name)
		}
	}
	sameTree(t, "last successful site", output, tree(t, s.path("build/podcasts/production/public")))
}
