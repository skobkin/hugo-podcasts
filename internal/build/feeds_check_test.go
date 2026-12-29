package build

import (
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// These tests show that what a published feed says is checked against the catalog
// and the inventory, so that a mistake of the writer does not pass because the
// published file, the prepared one and the manifest agree.

// once replaces the only occurrence of a text in a feed.
func once(old, new string) func(*testing.T, string) string {
	return func(t *testing.T, body string) string {
		t.Helper()
		if n := strings.Count(body, old); n != 1 {
			t.Fatalf("the feed contains %q %d times, want once", old, n)
		}
		return strings.Replace(body, old, new, 1)
	}
}

// swapItems exchanges the first two items of a feed.
func swapItems(t *testing.T, body string) string {
	t.Helper()
	const end = "</item>\n"
	parts := strings.SplitAfter(body, end)
	start := strings.Index(parts[0], "    <item>")
	if len(parts) < 3 || start < 0 {
		t.Fatal("the feed has fewer than two items")
	}
	head, first := parts[0][:start], parts[0][start:]
	return head + parts[1] + first + strings.Join(parts[2:], "")
}

type feedDefect struct {
	name, show, path string // path of the feed in the output
	change           func(*testing.T, string) string
	want             []string // every line of the report
}

// forge writes the same bytes as the published and as the prepared feed of a
// show and records their digest, as if the writer had made them.
func (s *site) forge(public, profile string, d feedDefect, body string) {
	s.t.Helper()
	dir := s.path("build/podcasts/" + profile)
	var m manifest
	if err := json.Unmarshal([]byte(s.read("build/podcasts/"+profile+"/"+manifestFile)), &m); err != nil {
		s.t.Fatal(err)
	}
	m.Feeds[d.show] = digestOf([]byte(body))
	_, err := writeJSON(filepath.Join(dir, manifestFile), m)
	for _, name := range []string{feedFile(dir, d.show), filepath.Join(public, filepath.FromSlash(d.path))} {
		if err == nil {
			err = os.WriteFile(name, []byte(body), 0o644)
		}
	}
	if err != nil {
		s.t.Fatal(err)
	}
}

// checkDefects forges one defect at a time and expects Verify to report exactly
// that, without changing any file. It restores the feed afterwards.
func (s *site) checkDefects(o *Options, public string, defects []feedDefect) {
	t := s.t
	t.Helper()
	profile := s.path("build/podcasts/" + o.Profile())
	sources := func() []string {
		return []string{s.read("build/podcasts/" + o.Profile() + "/" + catalogFile), s.read("build/podcasts/" + o.Profile() + "/" + inventoryFile)}
	}
	unchanged := sources()
	for _, d := range defects {
		original := readFile(t, filepath.Join(public, filepath.FromSlash(d.path)))
		s.forge(public, o.Profile(), d, d.change(t, original))
		output, prepared := tree(t, public), tree(t, profile)
		want := strings.Join(slices.Sorted(slices.Values(d.want)), "\n")
		if err := Verify(o, public); err == nil || err.Error() != want {
			t.Errorf("%s:\ngot  %v\nwant %s", d.name, err, want)
		}
		sameTree(t, d.name+": output", output, tree(t, public))
		sameTree(t, d.name+": profile", prepared, tree(t, profile))
		s.forge(public, o.Profile(), d, original)
		if err := Verify(o, public); err != nil {
			t.Fatalf("%s: after the repair: %v", d.name, err)
		}
	}
	equal(t, "catalog and inventory", sources(), unchanged)
}

func exampleDefects() []feedDefect {
	const example, field = "example-show", "field-notes"
	at := func(episode, show, rest string) []string {
		return []string{`episode "` + episode + `" of show "` + show + `": ` + rest}
	}
	malformed := func(show, line string) []string {
		return []string{`show "` + show + `": its feed is not well-formed XML, at line ` + line}
	}
	return []feedDefect{
		{"enclosure length", example, exampleFeed, once(`length="20110"`, `length="20111"`),
			at("mixing", example, "item[1].enclosure.length: differs from the inventory")},
		{"GUID", field, fieldFeed, once(">http://old.example.net/?p=12<", ">http://old.example.net/?p=13<"),
			at("dawn", field, "item[2].guid: differs from the catalog")},
		{"isPermaLink", field, fieldFeed, once(`isPermaLink="true">https:`, `isPermaLink="false">https:`),
			at("dusk", field, "item[1].guid.isPermaLink: differs from the catalog")},
		// The same instant.
		{"date offset", example, exampleFeed, once("Fri, 15 Mar 2024 08:00:00 +0000", "Fri, 15 Mar 2024 09:00:00 +0100"),
			at("outtakes", example, "item[2].pubDate: differs from the catalog")},
		{"self link", field, fieldFeed, once(`href="`+feedBase+fieldFeed+`"`, `href="`+feedBase+`other.xml"`),
			[]string{`show "field-notes": channel.atom:link[1].href: differs from the catalog`}},
		{"swapped tied items", example, exampleFeed, swapItems,
			at("mixing", example, "item[2]: is out of order")},
		{"itunes:block", field, fieldFeed, once("<itunes:type>", "<itunes:block>Yes</itunes:block>\n    <itunes:type>"),
			[]string{`show "field-notes": channel.itunes:block: is not expected`}},
		// Go's own decoder accepts these.
		{"attributes without a space", example, exampleFeed, once(`" length="20110"`, `"length="20110"`),
			malformed(example, "64")},
		{"space reference after the root", field, fieldFeed, once("</rss>", "</rss>&#32;"), malformed(field, "42")},
		{"blank CDATA after the root", field, fieldFeed, once("</rss>", "</rss><![CDATA[ ]]>"), malformed(field, "41")},
	}
}

func TestVerifyFindsSemanticDefects(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	const field = `show "field-notes": `
	unknown := func(owner, path, line string) string {
		return owner + ": " + path + ": has an element that a feed of this module cannot have here, at line " + line
	}
	const dawn = `episode "dawn" of show "field-notes"`
	s.checkDefects(s.options(), public, append(exampleDefects(),
		feedDefect{"namespace of the podcast prefix", "field-notes", fieldFeed,
			once(`xmlns:podcast="https://podcastindex.org/namespace/1.0"`, `xmlns:podcast="https://podcastindex.org/namespace/1"`),
			[]string{
				unknown(`show "field-notes"`, "channel", "16"),
				unknown(dawn, "item[2]", "36"),
				unknown(dawn, "item[2]", "37"),
				unknown(dawn, "item[2]", "38"),
				dawn + ": item[2].podcast:transcript[1]: is missing",
			}},
		feedDefect{"feed of the other show", "field-notes", fieldFeed,
			func(t *testing.T, _ string) string { return readFile(t, filepath.Join(public, exampleFeed)) },
			[]string{
				field + "channel.atom:link[1].href: differs from the catalog",
				field + "channel.atom:link[2]: is not expected",
				field + "channel.itunes:author: is not expected",
				field + "channel.itunes:explicit: is not expected",
				field + "channel.itunes:owner: is not expected",
				field + "channel.itunes:type: differs from the catalog",
				field + "channel.link: differs from the catalog",
				field + "channel.podcast:guid: is not expected",
				field + "channel.podcast:medium: is not expected",
				field + "channel.title: differs from the catalog",
				field + "its feed has 16 more problems that are not listed",
			}},
	))
}

// TestVerifySplitWorkflowDefects runs prepare, Hugo and copy-media with an output
// directory of its own, in both profiles.
func TestVerifySplitWorkflowDefects(t *testing.T) {
	t.Parallel()
	const local = `show "local-show": `
	localDefects := []feedDefect{
		{"enclosure length", "local-show", "show/feed.xml", once(`length="4117"`, `length="4118"`),
			[]string{`episode "pilot" of show "local-show": item[2].enclosure.length: differs from the inventory`}},
		{"self link", "local-show", "show/feed.xml", once(`href="https://podcast.example.org/show/show/feed.xml"`, `href="https://podcast.example.org/show/feed.xml"`),
			[]string{local + "channel.atom:link[1].href: differs from the catalog"}},
	}
	preview := []feedDefect{
		{"no itunes:block", "field-notes", fieldFeed, once("<itunes:block>Yes</itunes:block>", ""),
			[]string{`show "field-notes": channel.itunes:block: is missing`}},
		{"enclosure type", "field-notes", fieldFeed, once(`/dusk.mp3" length="4116" type="audio/mpeg"`, `/dusk.mp3" length="4116" type="audio/mp4"`),
			[]string{`episode "dusk" of show "field-notes": item[1].enclosure.type: differs from the inventory`}},
	}
	for name, tc := range map[string]struct {
		example string
		preview bool
		defects []feedDefect
	}{
		"production": {"exampleSite", false, exampleDefects()},
		"local site": {"exampleLocalSite", false, localDefects},
		"preview":    {"exampleSite", true, preview},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := copySite(t, tc.example)
			o := s.options()
			o.Preview = tc.preview
			public := s.path("dist")
			err := Prepare(o)
			if err != nil {
				t.Fatal(err)
			}
			var env, args []string
			if tc.preview {
				env = []string{"HUGO_PARAMS_PODCASTS_PROFILE=preview"}
				args = []string{"--buildDrafts", "--buildFuture", "--buildExpired"}
			}
			if out, err := s.hugoInto("dist", env, args...); err != nil {
				t.Fatalf("hugo: %v\n%s", err, out)
			}
			if err := CopyMedia(o, public); err != nil {
				t.Fatal(err)
			}
			if err := Verify(o, public); err != nil {
				t.Fatal(err)
			}
			s.checkDefects(o, public, tc.defects)
		})
	}
}

// hugoInto renders into a directory of the site, as a job of its own does.
func (s *site) hugoInto(destination string, env []string, args ...string) (string, error) {
	cmd := exec.Command(hugoPath, append([]string{"--noBuildLock", "--cleanDestinationDir", "--destination", destination}, args...)...)
	cmd.Dir = s.dir
	cmd.Env = append(append(os.Environ(), "HUGO_MODULE_PROXY=off"), env...)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

// helper runs the command of the copy of the module as other sites do, so that it
// is compiled from the sources there.
func (s *site) helper(args ...string) (string, error) {
	cmd := exec.Command("go", append([]string{"run", "git.skobk.in/skobkin/hugo-podcasts/cmd/podcasts"}, args...)...)
	cmd.Dir = s.dir
	cmd.Env = append(os.Environ(), "GOPROXY=off", "GOFLAGS=-mod=readonly")
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (s *site) succeed(args ...string) {
	s.t.Helper()
	if out, err := s.helper(args...); err != nil {
		s.t.Fatalf("%q: %v\n%s", args, err, out)
	}
}

// reject expects the command to fail with a report that names every text.
func (s *site) reject(want []string, args ...string) {
	s.t.Helper()
	out, err := s.helper(args...)
	if err == nil {
		s.t.Fatalf("%q succeeded:\n%s", args, out)
	}
	s.t.Logf("%q: %v\n%s", args, err, out)
	for _, text := range want {
		if !strings.Contains(out, text) {
			s.t.Errorf("%q does not report %q:\n%s", args, text, out)
		}
	}
}

const writerSource = "../internal/feed/feed.go"

// TestBrokenWriterLength breaks the writer itself. Every step that compares files
// agrees with it, so only the check of the contents can notice.
func TestBrokenWriterLength(t *testing.T) {
	t.Parallel()
	const public = "build/podcasts/production/public"
	s := newSite(t)
	build := []string{"build", "--hugo", hugoPath}
	s.succeed(build...)
	before := tree(t, s.path(public))

	const right, wrong = "Length: audio.Size, Type: audio.MIMEType},", "Length: audio.Size + 1, Type: audio.MIMEType},"
	s.replace(writerSource, right, wrong)
	want := []string{`episode "mixing" of show "example-show": item[1].enclosure.length: differs from the inventory`}
	s.reject(want, build...)
	sameTree(t, "previous site", before, tree(t, s.path(public)))

	s.succeed("prepare", "--hugo", hugoPath)
	if out, err := s.hugoInto("dist", nil); err != nil {
		t.Fatalf("hugo: %v\n%s", err, out)
	}
	s.succeed("copy-media", "--output", "dist")
	var m manifest
	if err := json.Unmarshal([]byte(s.read("build/podcasts/production/"+manifestFile)), &m); err != nil {
		t.Fatal(err)
	}
	for show, path := range map[string]string{"example-show": exampleFeed, "field-notes": fieldFeed} {
		prepared, published := s.read("build/podcasts/production/feeds/"+show+".xml"), s.read("dist/"+path)
		if prepared != published || m.Feeds[show] != sum(published) {
			t.Fatalf("%s: the prepared feed, the published one and the manifest do not agree", show)
		}
	}
	if !strings.Contains(s.read("dist/"+exampleFeed), `length="20111"`) {
		t.Fatal("the writer is not broken")
	}
	s.reject(want, "verify", "--output", "dist")

	s.replace(writerSource, wrong, right)
	s.succeed(build...)
	sameTree(t, "recovered site", before, tree(t, s.path(public)))
}

func TestBrokenWriterOrder(t *testing.T) {
	t.Parallel()
	const public = "build/podcasts/production/public"
	s := newSite(t)
	build := []string{"build", "--hugo", hugoPath}
	s.succeed(build...)
	before := tree(t, s.path(public))

	s.replace(writerSource, "c.Items = append(c.Items, out)", "c.Items = append([]item{out}, c.Items...)")
	s.reject([]string{`of show "example-show": item[`, `]: is out of order`}, build...)
	sameTree(t, "previous site", before, tree(t, s.path(public)))
}

// TestReportsKeepPrivateValues puts a defect into each field whose value must not
// appear in a report.
func TestReportsKeepPrivateValues(t *testing.T) {
	t.Parallel()
	const example, show = "example-show", `show "example-show"`
	s := newSite(t)
	s.replace(pilotFile, "audio/old-name.mp3", "audio/old-name.mp3?token=SECRET-QUERY")
	s.replace("content/en/@example-show/_index.md", "email: studio@example.org", "email: SECRET-OWNER@example.org")
	s.replace(mixingFile, "value: example-show-0002", "value: SECRET-GUID")
	public := s.build()
	for _, d := range []feedDefect{
		{"legacy URL", example, exampleFeed, once("token=SECRET-QUERY", "token=SECRET-OTHER"),
			[]string{`episode "pilot" of ` + show + ": item[3].enclosure.url: differs from the inventory"}},
		{"owner", example, exampleFeed, once("SECRET-OWNER@", "SECRET-OTHER@"),
			[]string{show + ": channel.itunes:owner.itunes:email: differs from the catalog"}},
		{"GUID", example, exampleFeed, once(">SECRET-GUID<", ">SECRET-OTHER<"),
			[]string{`episode "mixing" of ` + show + ": item[1].guid: differs from the catalog"}},
	} {
		original := s.read("build/podcasts/production/public/" + d.path)
		s.forge(public, "production", d, d.change(t, original))
		err := Verify(s.options(), public)
		if err == nil || err.Error() != d.want[0] {
			t.Errorf("%s: %v, want %s", d.name, err, d.want[0])
		} else if report := err.Error(); strings.Contains(report, "SECRET") || strings.Contains(report, s.dir) {
			t.Errorf("%s: the report has a private value or path:\n%s", d.name, report)
		} else {
			t.Log(report)
		}
		s.forge(public, "production", d, original)
	}
}
