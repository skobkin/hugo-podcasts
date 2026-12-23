//go:build unix

package build

import (
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

// soon fails the test if f does not return, as when it waits for the other end
// of a named pipe.
func soon(t *testing.T, what string, f func() error) error {
	t.Helper()
	done := make(chan error, 1)
	go func() { done <- f() }()
	select {
	case err := <-done:
		return err
	case <-time.After(10 * time.Second):
		t.Fatalf("%s blocks", what)
		return nil
	}
}

// replaceByPipe puts a named pipe without a writer in place of a file.
func replaceByPipe(t *testing.T, name string) {
	t.Helper()
	if err := errors.Join(os.RemoveAll(name), syscall.Mkfifo(name, 0o644)); err != nil {
		t.Fatal(err)
	}
}

// TestNamedPipeAsSource runs every command on a site with a named pipe in place
// of a media file. Each must fail at once and release the lock of the profile.
func TestNamedPipeAsSource(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	public := s.build()
	before := tree(t, public)
	source := s.path("media/" + dawnText)
	body := s.read("media/" + dawnText)
	fails := func(what string, f func() error) {
		t.Helper()
		err := soon(t, what, f)
		for _, want := range []string{`"` + dawnText + `"`, "not a regular file"} {
			if err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%s = %v, want %q", what, err, want)
			}
		}
		if err != nil && strings.Contains(err.Error(), s.dir) {
			t.Errorf("%s: error contains an absolute path: %v", what, err)
		}
	}

	replaceByPipe(t, source)
	fails("Verify", func() error { return Verify(s.options(), public) })
	fails("CopyMedia, already there", func() error { return CopyMedia(s.options(), public) })
	empty := t.TempDir()
	fails("CopyMedia", func() error { return CopyMedia(s.options(), empty) })
	fails("Build", func() error { _, err := Build(s.options()); return err })
	fails("Prepare", func() error { return Prepare(s.options()) })
	sameTree(t, "previous site", before, tree(t, public))

	// The file is replaced while Hugo renders.
	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	s.write("media/"+dawnText, body)
	s.script("case \"$*\" in *--printPathWarnings*) rm media/texts/dawn.srt; mkfifo media/texts/dawn.srt;; esac\nexec '" + hugoPath + "' \"$@\"\n")
	o := s.options()
	o.Hugo = s.path("hugo.sh")
	fails("Build with a late pipe", func() error { _, err := Build(o); return err })
	sameTree(t, "previous site", before, tree(t, public))
	s.noRuns("production")

	if err := os.Remove(source); err != nil {
		t.Fatal(err)
	}
	s.write("media/"+dawnText, body)
	if err := soon(t, "the next build", func() error { _, err := Build(s.options()); return err }); err != nil {
		t.Error(err)
	}
}

func TestNamedPipeAsMediaRoot(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	if err := os.RemoveAll(s.path("media")); err != nil {
		t.Fatal(err)
	}
	replaceByPipe(t, s.path("media"))
	err := soon(t, "Prepare", func() error { return Prepare(s.options()) })
	if err == nil || !strings.Contains(err.Error(), `params.podcasts.media.root: directory "media" does not exist`) {
		t.Errorf("Prepare = %v", err)
	}
	o := s.options()
	o.MediaRoot = s.path("media")
	if err := soon(t, "Prepare", func() error { return Prepare(o) }); err == nil || !strings.Contains(err.Error(), "is not a directory") {
		t.Errorf("Prepare with a media root = %v", err)
	}
}

func TestServeNamedPipe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	replaceByPipe(t, filepath.Join(dir, "a.mp3"))
	var log syncBuffer
	// Without a real server, which would wait for a blocked request at the end.
	handler := fileHandler(t, dir, &log)
	response := httptest.NewRecorder()
	_ = soon(t, "the preview", func() error {
		handler.ServeHTTP(response, httptest.NewRequest(http.MethodGet, "/radio/a.mp3", nil))
		return nil
	})
	if response.Code != http.StatusNotFound {
		t.Errorf("a named pipe: %d", response.Code)
	}
	if !strings.Contains(log.String(), `"a.mp3" is not available`) {
		t.Errorf("log: %s", &log)
	}
}
