package build

import (
	"encoding/json"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/content"
)

// profileFiles lists what is directly in the directory of a profile.
func (s *site) profileFiles(profile string) []string {
	s.t.Helper()
	entries, err := os.ReadDir(s.path("build/podcasts/" + profile))
	if err != nil {
		s.t.Fatal(err)
	}
	var names []string
	for _, e := range entries {
		names = append(names, e.Name())
	}
	return names
}

var complete = []string{catalogFile, feedsDir, manifestFile, inventoryFile, publicDir}

// TestConcurrentBuilds runs builds that differ in every result. Whichever is the
// last one, all files must come from it. The second round starts while builds of
// the first one are still at work.
func TestConcurrentBuilds(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	var wg sync.WaitGroup
	for i := range 4 {
		wg.Go(func() {
			for range 2 {
				buildAndVerify(t, s, i)
			}
		})
	}
	wg.Wait()
	for _, profile := range []string{"production", "preview"} {
		if got := s.profileFiles(profile); !slices.Equal(got, complete) {
			t.Errorf("%s contains %q", profile, got)
		}
		var catalog content.Catalog
		if err := json.Unmarshal([]byte(s.read("build/podcasts/"+profile+"/catalog.json")), &catalog); err != nil {
			t.Fatal(err)
		}
		base := catalog.BaseURL
		if got := s.inventory(profile)["show/example-show/artwork"].PublicURL; !strings.HasPrefix(got, base) {
			t.Errorf("%s: the catalog is for %s, but the inventory has %s", profile, base, got)
		}
		if body := s.read("build/podcasts/" + profile + "/public/@example-show/index.html"); !strings.Contains(body, base+"images/") {
			t.Errorf("%s: the page was not built for %s", profile, base)
		}
	}
}

func buildAndVerify(t *testing.T, s *site, i int) {
	o := &Options{Site: s.dir, Hugo: hugoPath, Log: &strings.Builder{}, Preview: i == 0, BaseURL: fmt.Sprintf("https://site%d.example.org/", i)}
	public, err := Build(o)
	if err != nil {
		t.Errorf("build %d: %v\n%s", i, err, o.Log)
		return
	}
	// Another build may have replaced the output, but only as a whole.
	if err := Verify(o, public); err != nil {
		t.Errorf("verify %d: %v", i, err)
	}
}

// TestKilledBuild kills the helper while Hugo renders. The previous site must
// stay, without data that would present it as the result of a complete run.
func TestKilledBuild(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	before := tree(t, s.build())

	helper := filepath.Join(t.TempDir(), "podcasts")
	if out, err := exec.Command("go", "build", "-o", helper, "../../cmd/podcasts").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	s.script("case \"$*\" in *--printPathWarnings*) kill -9 $PPID; exit 1;; esac\nexec '" + hugoPath + "' \"$@\"\n")
	s.write("content/en/new.md", "---\ntitle: New\n---\n")
	if out, err := exec.Command(helper, "build", "--site", s.dir, "--hugo", s.path("hugo.sh")).CombinedOutput(); err == nil || !strings.Contains(err.Error(), "killed") {
		t.Fatalf("the helper was not killed: %v\n%s", err, out)
	}
	left := s.profileFiles("production")
	if len(left) != 2 || left[0] != publicDir || !strings.HasPrefix(left[1], "run-") {
		t.Errorf("the killed build left %q", left)
	}
	sameTree(t, "site after a killed build", before, tree(t, s.path("build/podcasts/production/public")))
	if err := Verify(s.options(), s.path("build/podcasts/production/public")); err == nil {
		t.Error("the site passes as the result of a complete build")
	}

	// The lock died with the process.
	if body := tree(t, s.build())["new/index.html"]; !strings.Contains(body, "New") {
		t.Error("the next build does not contain the new page")
	}
	if got := s.profileFiles("production"); !slices.Equal(got, complete) {
		t.Errorf("after the next build: %q", got)
	}
}

// results creates a profile with an old site and a run with new results.
func results(t *testing.T) (run, profile string) {
	t.Helper()
	profile = t.TempDir()
	run = filepath.Join(profile, "run-1")
	for name, body := range map[string]string{
		"public/index.html": "old", "run-1/public/index.html": "new", "run-1/catalog.json": "new", "run-1/inventory.json": "new", "run-1/feeds.json": "new", "run-1/feeds/a.xml": "new",
	} {
		name = filepath.Join(profile, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return run, profile
}

func TestInstall(t *testing.T) {
	t.Parallel()
	old := map[string]string{"public/index.html": "old"}
	expect := func(t *testing.T, profile string, want map[string]string) {
		t.Helper()
		if err := cleanUpRuns(profile); err != nil {
			t.Fatal(err)
		}
		if got := tree(t, profile); !maps.Equal(got, want) {
			t.Errorf("the profile contains %q, want %q", got, want)
		}
	}
	t.Run("success", func(t *testing.T) {
		run, profile := results(t)
		if err := install(run, profile); err != nil {
			t.Fatal(err)
		}
		expect(t, profile, map[string]string{"public/index.html": "new", "catalog.json": "new", "inventory.json": "new", "feeds.json": "new", "feeds/a.xml": "new"})
	})
	t.Run("the site cannot be moved", func(t *testing.T) {
		if os.Geteuid() == 0 {
			t.Skip("root ignores permissions")
		}
		run, profile := results(t)
		if err := os.Chmod(run, 0o555); err != nil {
			t.Fatal(err)
		}
		err := install(run, profile)
		if err := os.Chmod(run, 0o755); err != nil {
			t.Fatal(err)
		}
		if err == nil {
			t.Fatal("install succeeded")
		}
		expect(t, profile, old)
	})
	t.Run("the inventory cannot be moved", func(t *testing.T) {
		run, profile := results(t)
		if err := os.Remove(filepath.Join(run, inventoryFile)); err != nil {
			t.Fatal(err)
		}
		if err := install(run, profile); err == nil {
			t.Fatal("install succeeded")
		}
		expect(t, profile, old)
	})
	t.Run("first site", func(t *testing.T) {
		run, profile := results(t)
		if err := os.RemoveAll(filepath.Join(profile, publicDir)); err != nil {
			t.Fatal(err)
		}
		if err := os.Remove(filepath.Join(run, catalogFile)); err != nil {
			t.Fatal(err)
		}
		if err := install(run, profile); err == nil {
			t.Fatal("install succeeded")
		}
		expect(t, profile, map[string]string{})
	})
}

// TestCleanUpAfterInterruptedInstall starts from the states in which a process
// can die while it replaces the site.
func TestCleanUpAfterInterruptedInstall(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		moves [][2]string
		want  string
	}{
		"old site moved away": {[][2]string{{"public", "public.previous"}}, "old"},
		"new site in place":   {[][2]string{{"public", "public.previous"}, {"run-1/public", "public"}, {"run-1/feeds", "feeds"}, {"run-1/feeds.json", "feeds.json"}, {"run-1/catalog.json", "catalog.json"}}, "new"},
	} {
		t.Run(name, func(t *testing.T) {
			_, profile := results(t)
			for _, m := range tc.moves {
				if err := os.Rename(filepath.Join(profile, m[0]), filepath.Join(profile, m[1])); err != nil {
					t.Fatal(err)
				}
			}
			if err := cleanUp(profile); err != nil {
				t.Fatal(err)
			}
			if got, want := tree(t, profile), map[string]string{"public/index.html": tc.want}; !maps.Equal(got, want) {
				t.Errorf("the profile contains %q, want %q", got, want)
			}
		})
	}
}

// TestServeHasItsOwnData builds a preview while a server is running.
func TestServeHasItsOwnData(t *testing.T) {
	s := newSite(t)
	// Runs until the test stops it, or for half a minute if the test has died.
	s.script("if [ \"$1\" = server ]; then echo \"$HUGO_PARAMS_PODCASTS_DATADIR\" > started.txt; mv started.txt started; i=0; while [ ! -e stop ] && [ $i -lt 600 ]; do sleep 0.05; i=$((i+1)); done; else exec '" + hugoPath + "' \"$@\"; fi\n")
	port := testPort(t) // Serve listens itself, and a fixed port may be in use
	serve := func() error {
		return Serve(&Options{Site: s.dir, Hugo: s.path("hugo.sh"), Log: &strings.Builder{}}, port)
	}
	done := make(chan error, 1)
	go func() { done <- serve() }()
	for !exists(s.path("started")) {
		select {
		case err := <-done:
			t.Fatalf("the server stopped: %v", err)
		case <-time.After(10 * time.Millisecond):
		}
	}
	data := strings.TrimSpace(s.read("started"))
	before := tree(t, s.path(data))
	if len(before) != 5 {
		t.Errorf("the server has %d files in %s, want the catalog, the inventory, the manifest and two feeds", len(before), data)
	}
	if err := serve(); err == nil || !strings.Contains(err.Error(), fmt.Sprintf("port %d", port)) {
		t.Errorf("a second server on the port: %v", err)
	}
	o := s.options()
	o.Preview = true
	if _, err := Build(o); err != nil {
		t.Errorf("a preview next to a server: %v", err)
	}
	sameTree(t, "data of the server", before, tree(t, s.path(data)))
	s.write("stop", "")
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// TestBundledFilesAndPodcastPaths covers bundled files that take the place of
// podcast files, which only the rendered site shows.
func TestBundledFilesAndPodcastPaths(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		file string
		want []string
	}{
		"feed":             {"feed.xml", []string{"@example-show/feed.xml", "reserved for its feed"}},
		"feed by case":     {"Feed.xml", []string{"/@example-show/Feed.xml", "letter case", `the feed of show "example-show"`}},
		"feed in a folder": {"feed.xml/notes.txt", []string{"/@example-show/feed.xml", "needs a directory"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := newSite(t)
			s.write("content/en/@example-show/"+tc.file, "x")
			s.fail(tc.want...)
		})
	}
}

// TestIdenticalStaticAndBundledFile is harmless: both writers agree.
func TestIdenticalStaticAndBundledFile(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.write("hugo.toml", "noTimes = true\n"+s.read("hugo.toml"))
	s.page("content/en/posts/one/index.md", "title: One")
	s.write("content/en/posts/one/notes.txt", "same")
	s.write("static/posts/one/notes.txt", "same")
	s.build()
	s.write("static/posts/one/notes.txt", "diff")
	s.fail("/posts/one/notes.txt", "static file")
}

// TestStaticFilesComeFirst checks the order that checkStatic depends on. There
// are enough static files for Hugo to render first if it did both at once.
func TestStaticFilesComeFirst(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	for i := range 3000 {
		s.write(fmt.Sprintf("static/many/%04d.txt", i), "x")
	}
	s.replace("layouts/home.html", "{{ .Content }}", `{{ .Content }}<i>{{ os.FileExists (printf "%s/public/many/2999.txt" site.Params.podcasts.dataDir) }}</i>`)
	if body := tree(t, s.build())["index.html"]; !strings.Contains(body, "<i>true</i>") {
		t.Error("Hugo rendered the home page before it had copied all static files")
	}
}

// TestVerifyWaits starts while another command is replacing the results.
func TestVerifyWaits(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	unlock, err := s.options().lockProfile()
	if err != nil {
		t.Fatal(err)
	}
	name := s.path("build/podcasts/production/" + inventoryFile)
	if err := os.Rename(name, name+".moved"); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- Verify(&Options{Site: s.dir, Hugo: hugoPath, Log: &strings.Builder{}}, public) }()
	select {
	case err := <-done:
		t.Fatalf("Verify did not wait: %v", err)
	case <-time.After(4 * lockPoll):
	}
	if err := os.Rename(name+".moved", name); err != nil {
		t.Fatal(err)
	}
	unlock()
	if err := <-done; err != nil {
		t.Error(err)
	}
}
