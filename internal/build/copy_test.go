package build

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"io/fs"
	"maps"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

const dawnText = "texts/dawn.srt" // the destination of a transcript of dawnFile

// The fingerprinted styles and script of the module and of the example site,
// which Hugo publishes beside the pages.
var pageAsset = regexp.MustCompile(`^(site\.[0-9a-f]{64}\.css|podcasts/(podcasts|player|position)\.[0-9a-f]{64}\.(css|js))$`)

// checkPublishedAssets expects every local asset byte for byte at its
// destination and no other media. Apart from the files of pageAsset, the
// example site renders only HTML and XML.
func checkPublishedAssets(t *testing.T, s *site, public string, assets map[string]inventory.Asset) {
	t.Helper()
	want := map[string]string{}
	for _, a := range assets {
		if a.Mode == inventory.Local {
			want[a.Destination] = s.read("media/" + a.Source)
		}
	}
	got := tree(t, public)
	maps.DeleteFunc(got, func(name, _ string) bool {
		return path.Ext(name) == ".html" || path.Ext(name) == ".xml" || pageAsset.MatchString(name)
	})
	sameTree(t, "published media", want, got)
}

func isLocalDestination(assets map[string]inventory.Asset, name, digest string) bool {
	for _, a := range assets {
		if a.Mode == inventory.Local && a.Destination == name && a.Digest == digest {
			return true
		}
	}
	return false
}

// noRuns expects that nothing is left of a failed or finished run.
func (s *site) noRuns(profile string) {
	s.t.Helper()
	for _, name := range s.profileFiles(profile) {
		if strings.HasPrefix(name, "run-") {
			s.t.Errorf("%s was left behind", name)
		}
	}
}

func stat(t *testing.T, name string) os.FileInfo {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	return info
}

// keep links a file elsewhere, so that it can be read after the site it belongs
// to has been replaced.
func keep(t *testing.T, name string) string {
	t.Helper()
	kept := filepath.Join(t.TempDir(), "kept")
	if err := os.Link(name, kept); err != nil {
		t.Fatal(err)
	}
	return kept
}

func readFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile(name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func TestPublishedDestinations(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	const odd = "deep/er/Part 1+2 100% #3 é ы.srt"
	s.replace(dawnFile, "source: texts/dawn.srt", `source: texts/dawn.srt
      destination: "`+odd+`"`)
	// The source name is decomposed, the destination is composed.
	s.write("media/texts/cafe\u0301.srt", "1\n00:00:00,000 --> 00:00:01,000\nSynthetic coffee.\n")
	s.page("content/en/field-notes/episodes/extra.md", `
title: Extra
date: 2024-06-01T00:00:00Z
type: podcast-episode
podcast:
  id: extra
  guid: extra
  audio: field-notes/dawn.mp3
  transcripts: [{source: "texts/cafe`+"\u0301"+`.srt", language: en}]`)
	// The same file is one asset with one destination.
	s.replace("content/en/field-notes/episodes/extra.md", "audio: field-notes/dawn.mp3", "audio: {source: field-notes/dawn.mp3, destination: extra.mp3}")
	public := s.build()
	assets := s.inventory("production")
	checkPublishedAssets(t, s, public, assets)
	out := tree(t, public)
	for _, name := range []string{odd, "texts/caf\u00e9.srt", "extra.mp3", "images/bonus-cover.png"} {
		if _, ok := out[name]; !ok {
			t.Errorf("%q is not in the output", name)
		}
	}
	if err := Verify(s.options(), public); err != nil {
		t.Error(err)
	}

	// The site is complete without the media and contains no links to it.
	if err := os.Rename(s.path("media"), s.path("media.gone")); err != nil {
		t.Fatal(err)
	}
	sameTree(t, "site without the media root", out, tree(t, public))
	err := filepath.WalkDir(public, func(name string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && !d.Type().IsRegular() {
			t.Errorf("%s is not a regular file", name)
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

func TestRebuildReusesMedia(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	name := filepath.Join(public, filepath.FromSlash(dawnText))
	first, before := stat(t, name), tree(t, public)

	s.log.Reset()
	s.build()
	sameTree(t, "unchanged build", before, tree(t, public))
	if !os.SameFile(first, stat(t, name)) {
		t.Error("an unchanged file was written again")
	}
	if !strings.Contains(s.log.String(), ", 0 copied, ") {
		t.Errorf("log: %s", &s.log)
	}
	s.noRuns("production")

	// A changed file gets a new one; the published one is never written.
	old := s.read("media/" + dawnText)
	kept := keep(t, name)
	changed := strings.ToUpper(old)
	s.write("media/"+dawnText, changed)
	s.build()
	if got := s.read("build/podcasts/production/public/" + dawnText); got != changed {
		t.Errorf("published %q", got)
	}
	if readFile(t, kept) != old {
		t.Error("the previously published file was modified")
	}

	// Equal size proves nothing about a file of the previous site.
	tampered := strings.Repeat("x", len(changed))
	if err := os.WriteFile(name, []byte(tampered), 0o644); err != nil {
		t.Fatal(err)
	}
	kept = keep(t, name)
	s.build()
	if got := readFile(t, name); got != changed {
		t.Errorf("published %q", got)
	}
	if os.SameFile(stat(t, name), stat(t, kept)) || readFile(t, kept) != tampered {
		t.Error("the tampered file was reused or written")
	}
}

// A link shares its permissions with the previous file, which may come from a
// build with another umask.
func TestReuseKeepsNoOldPermissions(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	name := filepath.Join(public, filepath.FromSlash(dawnText))
	fresh := stat(t, name).Mode()
	if err := os.Chmod(name, 0o600); err != nil {
		t.Fatal(err)
	}
	kept := keep(t, name)
	s.build()
	if got := stat(t, name).Mode(); got != fresh {
		t.Errorf("mode = %v, want %v as for a new file", got, fresh)
	}
	if got := stat(t, kept).Mode().Perm(); got != 0o600 {
		t.Errorf("the previous file now has mode %v", got)
	}
}

func TestFormatSize(t *testing.T) {
	t.Parallel()
	for n, want := range map[int64]string{999: "999 B", 1000: "1.0 kB", 999_949: "999.9 kB", 999_950: "1.0 MB", 5 << 30: "5.4 GB"} {
		if got := formatSize(n); got != want {
			t.Errorf("formatSize(%d) = %q, want %q", n, got, want)
		}
	}
}

func TestNoStaleMedia(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	s.replace(dawnFile, "source: texts/dawn.srt", "source: texts/dawn.srt\n      destination: moved/dawn.srt")
	s.replace(dawnFile, "audio: field-notes/dawn.mp3", "audio: {source: field-notes/dawn.mp3, mode: s3}")
	s.build()
	checkPublishedAssets(t, s, public, s.inventory("production"))
	for _, gone := range []string{dawnText, "field-notes/dawn.mp3"} {
		if exists(filepath.Join(public, filepath.FromSlash(gone))) {
			t.Errorf("%s is left from the previous build", gone)
		}
	}
}

// TestMediaChangedDuringBuild changes a source while Hugo renders, which is
// after the inventory was prepared.
func TestMediaChangedDuringBuild(t *testing.T) {
	t.Parallel()
	// Neither the size nor the modification time tells the files apart.
	const disguised = "tr a-z A-Z < media/texts/dawn.srt > tmp && touch -r media/texts/dawn.srt tmp && "
	for name, tc := range map[string]struct {
		change   string // shell command
		previous bool   // whether the previous site has the prepared bytes
		want     string
	}{
		"same size":                           {"tr a-z A-Z < media/texts/dawn.srt > tmp && cat tmp > media/texts/dawn.srt", false, "has changed since"},
		"rewritten, same time":                {disguised + "cat tmp > media/texts/dawn.srt && touch -r tmp media/texts/dawn.srt", false, "has changed since"},
		"rewritten, same time, already there": {disguised + "cat tmp > media/texts/dawn.srt && touch -r tmp media/texts/dawn.srt", true, "has changed since"},
		"replaced, same time, already there":  {disguised + "mv tmp media/texts/dawn.srt", true, "has changed since"},
		"grown":                               {"echo more >> media/texts/dawn.srt", false, "has changed since"},
		"grown, already there":                {"echo more >> media/texts/dawn.srt", true, "has changed since"},
		"removed":                             {"rm media/texts/dawn.srt", false, "has disappeared since"},
		"removed, already there":              {"rm media/texts/dawn.srt", true, "has disappeared since"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			public := s.build()
			if !tc.previous {
				// The previous site has other bytes, so they cannot be reused.
				s.write("media/"+dawnText, "1"+s.read("media/"+dawnText)) // as the number of the first cue
			}
			before := tree(t, public)
			s.script("case \"$*\" in *--printPathWarnings*) " + tc.change + ";; esac\nexec '" + hugoPath + "' \"$@\"\n")
			o := s.options()
			o.Hugo = s.path("hugo.sh")
			_, err := Build(o)
			for _, want := range []string{tc.want, `"texts/dawn.srt"`, "run the command again"} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("Build = %v, want %q", err, want)
				}
			}
			if err != nil && strings.Contains(err.Error(), s.dir) {
				t.Errorf("error contains an absolute path: %v", err)
			}
			sameTree(t, "previous site", before, tree(t, public))
			s.noRuns("production")
		})
	}
}

// disguise replaces a file by one with other bytes, the same size and the same
// modification time, and returns the new contents.
func disguise(t *testing.T, name string) string {
	t.Helper()
	before, old := stat(t, name), readFile(t, name)
	changed := strings.Repeat("x", len(old))
	if err := errors.Join(os.WriteFile(name, []byte(changed), 0o644), os.Chtimes(name, before.ModTime(), before.ModTime())); err != nil {
		t.Fatal(err)
	}
	if after := stat(t, name); old == changed || after.Size() != before.Size() || !after.ModTime().Equal(before.ModTime()) {
		t.Fatal("the files can be told apart")
	}
	return changed
}

// TestSourceOfExistingOutput changes a source whose destination already has the
// bytes in the inventory, as after a static mount or an earlier copy-media.
func TestSourceOfExistingOutput(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(t *testing.T, source string)
		want   string
	}{
		"same size and time": {func(t *testing.T, source string) { disguise(t, source) }, "has changed since"},
		"truncated": {func(t *testing.T, source string) {
			if err := os.Truncate(source, 3); err != nil {
				t.Fatal(err)
			}
		}, "has changed since"},
		"removed": {func(t *testing.T, source string) {
			if err := os.Remove(source); err != nil {
				t.Fatal(err)
			}
		}, "has disappeared since"},
		"directory": {func(t *testing.T, source string) {
			if err := errors.Join(os.Remove(source), os.Mkdir(source, 0o755)); err != nil {
				t.Fatal(err)
			}
		}, "not a regular file"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			if err := Prepare(s.options()); err != nil {
				t.Fatal(err)
			}
			public := t.TempDir()
			if err := CopyMedia(s.options(), public); err != nil {
				t.Fatal(err)
			}
			before := tree(t, public)
			tc.change(t, s.path("media/"+dawnText))
			err := CopyMedia(s.options(), public)
			for _, want := range []string{tc.want, `"` + dawnText + `"`} {
				if err == nil || !strings.Contains(err.Error(), want) {
					t.Errorf("CopyMedia = %v, want %q", err, want)
				}
			}
			if err != nil && strings.Contains(err.Error(), s.dir) {
				t.Errorf("error contains an absolute path: %v", err)
			}
			sameTree(t, "output", before, tree(t, public))
		})
	}
}

func TestPreviewMedia(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.replace("content/en/@example-show/episodes/unreleased.md", "mode: s3", "mode: local")
	public := s.build()
	production := tree(t, s.path("build/podcasts/production"))
	o := s.options()
	o.Preview = true
	preview, err := Build(o)
	if err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	checkPublishedAssets(t, s, preview, s.inventory("preview"))
	const draft = "private/unreleased.mp3"
	if !exists(filepath.Join(preview, draft)) || exists(filepath.Join(public, draft)) {
		t.Error("draft media belongs to the preview only")
	}
	sameTree(t, "production after a preview", production, tree(t, s.path("build/podcasts/production")))
}

// TestFilesAtAssetDestinations covers files that are in the output before the
// assets are published, such as files bundled with pages or mounted as static.
func TestFilesAtAssetDestinations(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		same, static bool
	}{
		"bundled, identical": {same: true},
		"bundled, different": {},
		"mounted, identical": {same: true, static: true},
		"mounted, different": {static: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			body := s.read("media/" + dawnText)
			if !tc.same {
				body = "something else"
			}
			target := "posts/local/dawn.srt"
			if tc.static {
				// Declaring a mount for static replaces Hugo's default one.
				target = dawnText
				s.write("hugo.toml", s.read("hugo.toml")+`
[[module.mounts]]
source = "static"
target = "static"

[[module.mounts]]
source = "elsewhere/dawn.srt"
target = "static/texts/dawn.srt"
`)
				s.write("elsewhere/dawn.srt", body)
			} else {
				s.replace(dawnFile, "source: texts/dawn.srt", "source: texts/dawn.srt\n      destination: "+target)
				s.page("content/en/posts/local/index.md", "title: Local")
				s.write("content/en/"+target, body)
			}
			if !tc.same {
				s.fail(target)
				return
			}
			checkPublishedAssets(t, s, s.build(), s.inventory("production"))
		})
	}
}

// TestBundledNamesAndAssetDestinations expects name conflicts by name, not as
// errors of the file system.
func TestBundledNamesAndAssetDestinations(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct{ file, want string }{
		"letter case": {"Dawn.srt", "letter case"},
		"directory":   {"dawn.srt/notes.txt", "needs a directory"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.replace(dawnFile, "source: texts/dawn.srt", "source: texts/dawn.srt\n      destination: posts/local/dawn.srt")
			s.page("content/en/posts/local/index.md", "title: Local")
			s.write("content/en/posts/local/"+tc.file, "x")
			s.fail(tc.want, "posts/local/dawn.srt", "episode/field-notes/dawn/transcript/en.srt")
		})
	}
}

// TestCopyMediaStaysInside follows the output directory that somebody else has
// prepared with symbolic links.
func TestCopyMediaStaysInside(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if err := Prepare(s.options()); err != nil {
		t.Fatal(err)
	}
	public, outside := t.TempDir(), t.TempDir()
	if err := os.Symlink(outside, filepath.Join(public, "texts")); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(outside, "dawn.mp3"), filepath.Join(public, "dawn-link")); err != nil {
		t.Fatal(err)
	}
	err := CopyMedia(s.options(), public)
	if _, ok := errors.AsType[content.Problems](err); !ok || !strings.Contains(err.Error(), dawnText) {
		t.Errorf("CopyMedia = %v", err)
	} else if strings.Contains(err.Error(), public) || strings.Contains(err.Error(), outside) {
		t.Errorf("error contains an absolute path: %v", err)
	}
	if left := tree(t, outside); len(left) != 0 {
		t.Errorf("written outside the output directory: %q", slices.Collect(maps.Keys(left)))
	}
}

func TestVerifyPublishedMedia(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	name := filepath.Join(public, filepath.FromSlash(dawnText))
	body := readFile(t, name)
	restore := func() {
		t.Helper()
		if err := errors.Join(os.RemoveAll(name), os.WriteFile(name, []byte(body), 0o644)); err != nil {
			t.Fatal(err)
		}
	}
	for what, tc := range map[string]struct {
		change func() error
		want   string
	}{
		"missing":   {func() error { return os.Remove(name) }, `output file "texts/dawn.srt" is missing`},
		"corrupted": {func() error { return os.WriteFile(name, []byte(strings.ToUpper(body)), 0o644) }, "has different contents"},
		"truncated": {func() error { return os.Truncate(name, 3) }, "has different contents"},
		"replaced by a link": {func() error {
			return errors.Join(os.Remove(name), os.Symlink(s.path("media/"+dawnText), name))
		}, `output file "texts/dawn.srt" is a symbolic link`},
		"other link": {func() error { return os.Symlink("index.html", filepath.Join(public, "home.html")) }, `output file "home.html" is a symbolic link`},
	} {
		if err := tc.change(); err != nil {
			t.Fatal(err)
		}
		if err := Verify(s.options(), public); err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: Verify = %v, want %q", what, err, tc.want)
		}
		if err := os.RemoveAll(filepath.Join(public, "home.html")); err != nil {
			t.Fatal(err)
		}
		restore()
	}
	// The output directory itself may be a link.
	link := filepath.Join(t.TempDir(), "public")
	if err := os.Symlink(public, link); err != nil {
		t.Fatal(err)
	}
	if err := Verify(s.options(), link); err != nil {
		t.Errorf("Verify through a link = %v", err)
	}
}

// publicationOf makes a media root and an output directory with one asset.
func publicationOf(t *testing.T, size int64) (*publication, inventory.Asset) {
	t.Helper()
	media, output := t.TempDir(), t.TempDir()
	f, err := os.Create(filepath.Join(media, "a.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	h := sha256.New()
	if _, err := io.CopyN(io.MultiWriter(f, h), &pattern{}, size); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	p := &publication{digests: map[string]string{}}
	for dir, root := range map[string]**os.Root{media: &p.source, output: &p.output} {
		if *root, err = os.OpenRoot(dir); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { (*root).Close() })
	}
	return p, inventory.Asset{Ref: "shared/a", Mode: inventory.Local, Source: "a.mp3", Destination: "deep/a.mp3", Size: size, Digest: hex.EncodeToString(h.Sum(nil))}
}

// pattern is an endless source of bytes that are not all the same.
type pattern struct{ n byte }

func (p *pattern) Read(b []byte) (int, error) {
	for i := range b {
		p.n++
		b[i] = p.n
	}
	return len(b), nil
}

// TestCopyIsStreamed is not parallel, so that other tests do not allocate
// while it measures.
func TestCopyIsStreamed(t *testing.T) {
	const size = 64 << 20
	p, a := publicationOf(t, size)
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	err := p.publish(a)
	runtime.ReadMemStats(&after)
	if err != nil || p.problems != nil || p.copied != 1 || p.digests[a.Destination] != a.Digest {
		t.Fatalf("publish = %v, %v", err, p.problems)
	}
	if got := after.TotalAlloc - before.TotalAlloc; got > size/16 {
		t.Errorf("copying %d bytes allocated %d", size, got)
	}
}

func TestLinkFailureFallsBackToCopy(t *testing.T) {
	t.Parallel()
	p, a := publicationOf(t, 4096)
	// A previous site that has the file, on a file system without hard links.
	p.previous = p.source
	info, err := p.source.Stat(a.Source)
	if err != nil {
		t.Fatal(err)
	}
	p.perm = info.Mode().Perm()
	a.Destination = a.Source
	linked := false
	p.link = func(string) error {
		linked = true
		return errors.New("operation not supported")
	}
	if err := p.publish(a); err != nil || p.problems != nil || p.copied != 1 || !linked {
		t.Fatalf("publish = %v, %v, linked %v, copied %d", err, p.problems, linked, p.copied)
	}
	if info, err := p.output.Stat(a.Destination); err != nil || info.Size() != a.Size {
		t.Errorf("the copy: %v", err)
	}
}
