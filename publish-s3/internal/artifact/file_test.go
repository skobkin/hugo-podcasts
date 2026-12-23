package artifact

import (
	"bytes"
	"context"
	"crypto/sha256"
	"errors"
	"io"
	"math"
	"os"
	"path/filepath"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

const part = 8

// source writes a media file and returns its root, path and record.
func source(t *testing.T, data []byte) (*os.Root, string, inventory.Asset) {
	t.Helper()
	p := write(t, "a.mp3", data)
	root, err := os.OpenRoot(filepath.Dir(p))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	a := asset("a", inventory.S3, "a.mp3")
	a.Source, a.Size, a.Digest = "a.mp3", int64(len(data)), digestOf(data)
	return root, p, a
}

func pattern(n int) []byte {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte(i)
	}
	return b
}

func readAll(f *File, buf []byte) ([]byte, int, error) {
	r, err := f.Open()
	if err != nil {
		return nil, 0, err
	}
	defer r.Close()
	var all []byte
	for parts := 0; ; parts++ {
		b, sum, err := r.Next(buf)
		if err == io.EOF {
			return all, parts, nil
		}
		if err != nil {
			return all, parts, err
		}
		if sum != sha256.Sum256(b) {
			return all, parts, errors.New("Next returned the wrong digest")
		}
		all = append(all, b...)
	}
}

func TestParts(t *testing.T) {
	for _, tc := range []struct{ size, parts int }{{1, 1}, {part - 1, 1}, {part, 1}, {part + 1, 2}, {2 * part, 2}, {2*part + 1, 3}} {
		root, _, a := source(t, pattern(tc.size))
		f, err := Verify(t.Context(), root, a, part)
		if err != nil {
			t.Fatal(err)
		}
		if f.Parts() != tc.parts || f.PartSize() != part {
			t.Errorf("size %d: %d parts of %d", tc.size, f.Parts(), f.PartSize())
		}
		for _, buf := range [][]byte{nil, make([]byte, part)} {
			got, parts, err := readAll(f, buf)
			if err != nil || parts != tc.parts || !bytes.Equal(got, pattern(tc.size)) {
				t.Errorf("size %d: read %d parts, %d bytes, %v", tc.size, parts, len(got), err)
			}
		}
	}
}

// TestLarge covers files larger than the copy buffer.
func TestLarge(t *testing.T) {
	data := pattern(3<<20 + 3)
	root, _, a := source(t, data)
	f, err := Verify(t.Context(), root, a, 1<<20+1)
	if err != nil {
		t.Fatal(err)
	}
	got, parts, err := readAll(f, nil)
	if err != nil || parts != 3 || !bytes.Equal(got, data) {
		t.Errorf("read %d parts, %d bytes, %v", parts, len(got), err)
	}
}

func TestEffectivePartSize(t *testing.T) {
	const mib = 1 << 20
	for _, tc := range []struct{ part, size, want int64 }{
		{16 * mib, 1, 16 * mib},
		{8, 80000, 8},
		{5 * mib, 5 * mib * 10000, 5 * mib},
		{5 * mib, 5*mib*10000 + 1, 6 * mib},
		{5 * mib, 100000 * mib, 10 * mib},
	} {
		if got := EffectivePartSize(tc.part, tc.size); got != tc.want {
			t.Errorf("EffectivePartSize(%d, %d) = %d, want %d", tc.part, tc.size, got, tc.want)
		}
	}
	if p := EffectivePartSize(5*mib, math.MaxInt64); p%mib != 0 || (math.MaxInt64-1)/p+1 > 10000 {
		t.Errorf("EffectivePartSize for the largest size = %d", p)
	}
}

func TestVerifyErrors(t *testing.T) {
	data := pattern(3 * part)
	for name, tc := range map[string]struct {
		change  func(t *testing.T, p string, a *inventory.Asset)
		changed bool
	}{
		"same size": {func(t *testing.T, p string, a *inventory.Asset) { edit(t, p, part+1) }, true},
		"shorter":   {func(t *testing.T, p string, a *inventory.Asset) { truncate(t, p, part) }, true},
		"longer":    {func(t *testing.T, p string, a *inventory.Asset) { truncate(t, p, 4*part) }, true},
		"missing":   {func(t *testing.T, p string, a *inventory.Asset) { a.Source = "none.mp3" }, false},
		"directory": {func(t *testing.T, p string, a *inventory.Asset) { a.Source = "." }, false},
		"outside": {func(t *testing.T, p string, a *inventory.Asset) {
			outside := write(t, "b.mp3", data)
			if err := os.Symlink(outside, filepath.Join(filepath.Dir(p), "link.mp3")); err != nil {
				t.Skip(err)
			}
			a.Source = "link.mp3"
		}, false},
	} {
		t.Run(name, func(t *testing.T) {
			root, p, a := source(t, data)
			tc.change(t, p, &a)
			f, err := Verify(t.Context(), root, a, part)
			if err == nil || f != nil {
				t.Fatalf("Verify = %v, %v", f, err)
			}
			if errors.Is(err, ErrChanged) != tc.changed {
				t.Errorf("errors.Is(%v, ErrChanged) = %v", err, !tc.changed)
			}
		})
	}
	root, _, a := source(t, data)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := Verify(ctx, root, a, part); !errors.Is(err, context.Canceled) {
		t.Errorf("Verify with a cancelled context = %v", err)
	}
	if _, err := Verify(t.Context(), root, a, 0); err == nil {
		t.Error("Verify accepts part size 0")
	}
}

// edit changes one byte and keeps size and modification time.
func edit(t *testing.T, name string, at int64) {
	t.Helper()
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(name, os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte{0xff}, at)
	if err := errors.Join(err, f.Close(), os.Chtimes(name, info.ModTime(), info.ModTime())); err != nil {
		t.Fatal(err)
	}
}

func truncate(t *testing.T, name string, size int64) {
	t.Helper()
	if err := os.Truncate(name, size); err != nil {
		t.Fatal(err)
	}
}

func TestChangeAfterVerify(t *testing.T) {
	const size = 3 * part
	for name, tc := range map[string]struct {
		change func(t *testing.T, p string)
		good   int // parts returned before the error
	}{
		"first part":      {func(t *testing.T, p string) { edit(t, p, 0) }, 0},
		"later part":      {func(t *testing.T, p string) { edit(t, p, 2*part) }, 2},
		"truncated":       {func(t *testing.T, p string) { truncate(t, p, part+1) }, 1},
		"truncated early": {func(t *testing.T, p string) { truncate(t, p, part) }, 1},
		"grown":           {func(t *testing.T, p string) { truncate(t, p, size+1) }, 3},
	} {
		// The change happens either before Open or between Open and Next.
		for _, opened := range []bool{false, true} {
			t.Run(name, func(t *testing.T) {
				root, p, a := source(t, pattern(size))
				f, err := Verify(t.Context(), root, a, part)
				if err != nil {
					t.Fatal(err)
				}
				if !opened {
					tc.change(t, p)
				}
				r, err := f.Open()
				if err != nil {
					if opened || !errors.Is(err, ErrChanged) {
						t.Fatal(err)
					}
					return
				}
				defer r.Close()
				if opened {
					tc.change(t, p)
				}
				good := 0
				for ; ; good++ {
					if _, _, err = r.Next(nil); err != nil {
						break
					}
				}
				if !errors.Is(err, ErrChanged) || good != tc.good {
					t.Errorf("%d parts, then %v", good, err)
				}
				if _, _, again := r.Next(nil); !errors.Is(again, ErrChanged) {
					t.Errorf("Next after an error = %v", again)
				}
			})
		}
	}
}

func TestSmallBuffer(t *testing.T) {
	root, _, a := source(t, pattern(part+1))
	f, err := Verify(t.Context(), root, a, part)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err := readAll(f, make([]byte, 0, part-1)); err == nil || errors.Is(err, ErrChanged) {
		t.Errorf("small buffer: %v", err)
	}
}
