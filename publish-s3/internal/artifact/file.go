package artifact

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

// ErrChanged is the error for a source that differs from the inventory.
var ErrChanged = errors.New("the file differs from the inventory")

// maxParts is the largest number of parts of a multipart upload.
const maxParts = 10000

// File is a source that matched the inventory. It remembers the digest of each
// part, so that the parts can be checked again when they are sent.
type File struct {
	root     *os.Root
	source   string
	size     int64
	partSize int64
	parts    [][sha256.Size]byte
}

// EffectivePartSize returns partSize. Only where a file of size bytes would need
// more than 10000 such parts, it returns a larger size in whole MiB.
func EffectivePartSize(partSize, size int64) int64 {
	const mib = 1 << 20
	needed := size / maxParts
	if size%maxParts > 0 {
		needed++
	}
	if needed <= partSize {
		return partSize
	}
	return (needed + mib - 1) / mib * mib
}

// Verify reads the whole source and compares its size and digest with the
// record. It uses the same memory for files of any size.
func Verify(ctx context.Context, root *os.Root, a inventory.Asset, partSize int64) (*File, error) {
	if partSize <= 0 || a.Size <= 0 {
		return nil, errors.New("part size and file size must be positive")
	}
	f := &File{root: root, source: a.Source, size: a.Size, partSize: EffectivePartSize(partSize, a.Size)}
	in, err := f.open()
	if err != nil {
		return nil, err
	}
	defer in.Close()

	whole, part := sha256.New(), sha256.New()
	buf := make([]byte, 128<<10)
	for done := int64(0); done < f.size; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		// Do not read across the end of a part.
		n := min(int64(len(buf)), f.size-done, f.partSize-done%f.partSize)
		if err := f.read(in, buf[:n]); err != nil {
			return nil, err
		}
		whole.Write(buf[:n])
		part.Write(buf[:n])
		done += n
		if done%f.partSize == 0 || done == f.size {
			f.parts = append(f.parts, [sha256.Size]byte(part.Sum(nil)))
			part.Reset()
		}
	}
	if err := f.end(in); err != nil {
		return nil, err
	}
	if hex.EncodeToString(whole.Sum(nil)) != a.Digest {
		return nil, f.changed()
	}
	return f, nil
}

// Parts returns the number of parts.
func (f *File) Parts() int { return len(f.parts) }

// PartSize returns the size of every part but the last.
func (f *File) PartSize() int64 { return f.partSize }

// open opens the source and compares its size.
func (f *File) open() (*os.File, error) {
	in, info, err := media.Open(f.root, f.source)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil, fmt.Errorf("file %q does not exist below the media root", f.source)
	case errors.Is(err, media.ErrNotRegular):
		return nil, fmt.Errorf("%q is not a regular file", f.source)
	case err != nil:
		return nil, fmt.Errorf("file %q cannot be opened below the media root: %w", f.source, media.Cause(err))
	case info.Size() != f.size:
		in.Close()
		return nil, f.changed()
	}
	return in, nil
}

// read fills b. A file that ends early has changed.
func (f *File) read(in io.Reader, b []byte) error {
	_, err := io.ReadFull(in, b)
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) {
		return f.changed()
	}
	if err != nil {
		return fmt.Errorf("file %q cannot be read: %w", f.source, media.Cause(err))
	}
	return nil
}

// end makes sure that no bytes follow.
func (f *File) end(in io.Reader) error {
	var b [1]byte
	switch _, err := io.ReadFull(in, b[:]); {
	case err == nil:
		return f.changed()
	case err != io.EOF:
		return fmt.Errorf("file %q cannot be read: %w", f.source, media.Cause(err))
	}
	return nil
}

func (f *File) changed() error {
	return fmt.Errorf("file %q: %w; build the site again", f.source, ErrChanged)
}

// Reader returns the parts of a verified file one after another.
type Reader struct {
	file *File
	in   *os.File
	next int
	err  error // the first error, which stays
}

// Open opens the source again.
func (f *File) Open() (*Reader, error) {
	in, err := f.open()
	if err != nil {
		return nil, err
	}
	return &Reader{file: f, in: in}, nil
}

// Next reads the next part into buf, which is allocated if nil, and returns it
// and its digest, but only if the digest is the one that Verify has seen. After
// the last part it returns io.EOF, or an error if the file has become longer.
func (r *Reader) Next(buf []byte) (data []byte, sum [sha256.Size]byte, err error) {
	if r.err != nil {
		return nil, sum, r.err
	}
	f := r.file
	if r.next == len(f.parts) {
		if r.err = f.end(r.in); r.err == nil {
			r.err = io.EOF
		}
		return nil, sum, r.err
	}
	n := min(f.partSize, f.size-int64(r.next)*f.partSize)
	if buf == nil {
		buf = make([]byte, n)
	}
	if int64(cap(buf)) < n {
		return nil, sum, fmt.Errorf("a buffer of %d bytes cannot hold a part of %d bytes", cap(buf), n)
	}
	buf = buf[:n]
	if r.err = f.read(r.in, buf); r.err != nil {
		return nil, sum, r.err
	}
	if sum = sha256.Sum256(buf); sum != f.parts[r.next] {
		r.err = f.changed()
		return nil, sum, r.err
	}
	r.next++
	return buf, sum, nil
}

// Close closes the source.
func (r *Reader) Close() error { return r.in.Close() }
