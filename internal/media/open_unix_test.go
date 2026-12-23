//go:build unix

package media

import (
	"errors"
	"io/fs"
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

func TestNamedPipe(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	pipe, regular := filepath.Join(dir, "pipe.mp3"), filepath.Join(dir, "regular.mp3")
	if err := errors.Join(syscall.Mkfifo(pipe, 0o644), os.WriteFile(regular, []byte("x"), 0o644), os.Symlink("pipe.mp3", filepath.Join(dir, "link.mp3"))); err != nil {
		t.Fatal(err)
	}
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()
	for _, name := range []string{"pipe.mp3", "link.mp3"} {
		err := soon(t, "Inspect", func() error { _, err := Inspect(root, name, "audio/mpeg"); return err })
		if err == nil || !strings.Contains(err.Error(), `"`+name+`" is not a regular file`) {
			t.Errorf("Inspect(%s) = %v", name, err)
		}
	}
	if err := soon(t, "DigestFile", func() error { _, err := DigestFile(pipe); return err }); !errors.Is(err, ErrNotRegular) {
		t.Errorf("DigestFile = %v", err)
	}

	// The file is replaced by a pipe right after the first look.
	stat := func(string) (fs.FileInfo, error) { return os.Stat(regular) }
	err = soon(t, "opening a replaced file", func() error {
		_, _, err := openRegular(stat, root.OpenFile, "pipe.mp3")
		return err
	})
	if !errors.Is(err, ErrNotRegular) {
		t.Errorf("a replaced file: %v", err)
	}
}
