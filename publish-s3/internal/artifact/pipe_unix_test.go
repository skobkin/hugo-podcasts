//go:build unix

package artifact

import (
	"path/filepath"
	"syscall"
	"testing"
)

// A blocking open of a named pipe would make these tests time out.
func TestNamedPipe(t *testing.T) {
	root, p, a := source(t, pattern(part))
	pipe := filepath.Join(filepath.Dir(p), "pipe")
	if err := syscall.Mkfifo(pipe, 0o644); err != nil {
		t.Skip(err)
	}
	a.Source = "pipe"
	if _, err := Verify(t.Context(), root, a, part); err == nil {
		t.Error("Verify reads a named pipe")
	}
	if _, err := Load(pipe); err == nil {
		t.Error("Load reads a named pipe")
	}
	if _, err := OpenMediaRoot(filepath.Dir(p), pipe, "inventory.json"); err == nil {
		t.Error("a named pipe is a media root")
	}
	if err := syscall.Mkfifo(filepath.Join(filepath.Dir(p), "catalog.json"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := OpenMediaRoot(filepath.Dir(p), "", filepath.Join(filepath.Dir(p), "inventory.json")); err == nil {
		t.Error("OpenMediaRoot reads a named pipe")
	}
}
