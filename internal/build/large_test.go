package build

import (
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// largeSite is the example site with a large file as the audio of one episode.
// The caller writes it.
func largeSite(t *testing.T, fill func(*os.File) error) *site {
	t.Helper()
	s := newSite(t)
	s.replace(dawnFile, "audio: field-notes/dawn.mp3", "audio: field-notes/large.mp3")
	f, err := os.Create(s.path("media/field-notes/large.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	if err := fill(f); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	return s
}

// buildStreamed builds and expects that the helper itself has allocated at most
// limit bytes, so it cannot have held a large file in memory. The caller must
// not run in parallel with other tests.
func buildStreamed(t *testing.T, s *site, limit uint64) string {
	t.Helper()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	public := s.build()
	runtime.ReadMemStats(&after)
	if got := after.TotalAlloc - before.TotalAlloc; got > limit {
		t.Errorf("the build allocated %d bytes, want at most %d", got, limit)
	} else {
		t.Logf("the build allocated %d bytes", got)
	}
	return public
}

// wantRange expects exactly one part of a file.
func wantRange(t *testing.T, h *static, address, header string, size, from int64, want string) {
	t.Helper()
	response, body := h.get(address, "Range", header)
	contentRange := fmt.Sprintf("bytes %d-%d/%d", from, from+int64(len(want))-1, size)
	if response.StatusCode != http.StatusPartialContent || body != want || response.Header.Get("Content-Range") != contentRange {
		t.Errorf("%s: %s, %d bytes, Content-Range %q, want %q", header, response.Status, len(body), response.Header.Get("Content-Range"), contentRange)
	}
}

// TestLargeAsset is not parallel, so that it can measure allocations.
func TestLargeAsset(t *testing.T) {
	const size = 32 << 20
	s := largeSite(t, func(f *os.File) error {
		_, err := io.CopyN(f, &pattern{}, size)
		return err
	})
	public := buildStreamed(t, s, size/4)
	s.log.Reset()
	buildStreamed(t, s, size/4)
	if !strings.Contains(s.log.String(), ", 0 copied, ") {
		t.Errorf("the file was copied again:\n%s", &s.log)
	}

	// The pattern counts from one, modulo 256.
	want := make([]byte, 1000)
	const from = size - 1500
	for i := range want {
		want[i] = byte(from + i + 1)
	}
	h := serveStatic(t, public, radio)
	address := h.at("field-notes/large.mp3")
	wantRange(t, h, address, fmt.Sprintf("bytes=%d-%d", from, from+len(want)-1), size, from, string(want))
}

// TestHugeAsset publishes a file beyond the 32-bit sizes. The source is sparse,
// but the published copy takes its full size on disk.
func TestHugeAsset(t *testing.T) {
	if os.Getenv("PODCASTS_LARGE_TEST") != "1" {
		t.Skip("set PODCASTS_LARGE_TEST=1 or run \"make test-large\"; it needs about 10 GB below TMPDIR")
	}
	const (
		size     = 5 << 30
		boundary = 4 << 30
		start    = "START-MARKER"
		above    = "ABOVE-4GIB-MARKER"
		end      = "END-MARKER"
		limit    = 64 << 20
	)
	s := largeSite(t, func(f *os.File) error {
		if err := f.Truncate(size); err != nil {
			return err
		}
		for offset, marker := range map[int64]string{0: start, boundary + 1: above, size - int64(len(end)): end} {
			if _, err := f.WriteAt([]byte(marker), offset); err != nil {
				return err
			}
		}
		return nil
	})

	public := buildStreamed(t, s, limit)
	name := filepath.Join(public, "field-notes", "large.mp3")
	first := stat(t, name)

	s.log.Reset()
	buildStreamed(t, s, limit)
	second := stat(t, name)
	// The same file, although the previous site existed while this was built.
	if !os.SameFile(first, second) || !strings.Contains(s.log.String(), " 0 copied, ") {
		t.Errorf("the file was copied again:\n%s", &s.log)
	}
	if second.Size() != size {
		t.Errorf("published %d bytes, want %d", second.Size(), int64(size))
	}

	h := serveStatic(t, public, radio)
	address := h.at("field-notes/large.mp3")
	head, _ := h.request(http.MethodHead, address)
	if head.ContentLength != size {
		t.Errorf("Content-Length %d", head.ContentLength)
	}
	across := strings.Repeat("\x00", 17) + above // from 16 bytes below 4 GiB
	wantRange(t, h, address, fmt.Sprintf("bytes=%d-%d", int64(boundary-16), int64(boundary+len(above))), size, boundary-16, across)
	wantRange(t, h, address, fmt.Sprintf("bytes=-%d", len(end)), size, size-int64(len(end)), end)
	wantRange(t, h, address, fmt.Sprintf("bytes=0-%d", len(start)-1), size, 0, start)
}
