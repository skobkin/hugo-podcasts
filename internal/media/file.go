package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path"
	"path/filepath"
	"slices"
	"strings"
)

// Kind says what an asset is used for. It comes from the field that refers to
// the asset and never from the file name alone.
type Kind string

// The supported asset kinds.
const (
	Audio      Kind = "audio"
	Transcript Kind = "transcript"
	Chapters   Kind = "chapters"
	Image      Kind = "image"
)

var mediaTypes = map[Kind]map[string]string{
	Audio: {
		"mp3": "audio/mpeg",
		"m4a": "audio/mp4",
	},
	Transcript: {
		"srt":  "application/x-subrip",
		"vtt":  "text/vtt",
		"json": "application/json",
		"html": "text/html",
	},
	Chapters: {
		"json": "application/json+chapters",
	},
	Image: {
		"jpg":  "image/jpeg",
		"jpeg": "image/jpeg",
		"png":  "image/png",
		"webp": "image/webp",
	},
}

// Extension returns the lower-case file extension of p without the dot.
func Extension(p string) string {
	return strings.ToLower(strings.TrimPrefix(path.Ext(p), "."))
}

// Type returns the media type for an asset kind and a format, which is usually
// the file extension.
func Type(kind Kind, format string) (string, error) {
	if t, ok := mediaTypes[kind][format]; ok {
		return t, nil
	}
	formats := make([]string, 0, len(mediaTypes[kind]))
	for f := range mediaTypes[kind] {
		formats = append(formats, f)
	}
	slices.Sort(formats)
	return "", fmt.Errorf("format %q is not supported for %s; use one of: %s", format, kind, strings.Join(formats, ", "))
}

// Info describes the bytes of a file.
type Info struct {
	Size   int64
	Digest string // lower-case hexadecimal SHA-256
}

// ErrNotRegular is the error for a directory, named pipe, device or socket.
var ErrNotRegular = errors.New("not a regular file")

// Open opens a regular file below root for reading. It never waits for the
// other end of a named pipe. os.Root refuses paths and symbolic links which lead
// outside root.
func Open(root *os.Root, source string) (*os.File, fs.FileInfo, error) {
	return openRegular(root.Stat, root.OpenFile, filepath.FromSlash(source))
}

// openRegular looks before it opens, because opening a device can have effects,
// and again afterwards, because the file may have been replaced in between.
func openRegular(stat func(string) (fs.FileInfo, error), open func(string, int, fs.FileMode) (*os.File, error), name string) (*os.File, fs.FileInfo, error) {
	info, err := stat(name)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() {
		return nil, nil, ErrNotRegular
	}
	f, err := open(name, os.O_RDONLY|nonblock, 0)
	if err != nil {
		return nil, nil, err
	}
	info, err = f.Stat()
	if err == nil && !info.Mode().IsRegular() {
		err = ErrNotRegular
	}
	if err != nil {
		f.Close()
		return nil, nil, err
	}
	return f, info, nil
}

// Inspect streams a regular file below root and returns its size and digest.
// Errors name only the relative path.
func Inspect(root *os.Root, source, wantType string) (Info, error) {
	f, st, err := Open(root, source)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return Info{}, fmt.Errorf("file %q does not exist below the media root", source)
	case errors.Is(err, ErrNotRegular):
		return Info{}, fmt.Errorf("%q is not a regular file", source)
	case err != nil:
		return Info{}, fmt.Errorf("file %q cannot be opened below the media root: %w", source, Cause(err))
	}
	defer f.Close()
	if st.Size() == 0 {
		return Info{}, fmt.Errorf("file %q is empty", source)
	}

	head := make([]byte, 512)
	n, err := io.ReadFull(f, head)
	if err != nil && !errors.Is(err, io.ErrUnexpectedEOF) {
		return Info{}, fmt.Errorf("file %q cannot be read: %w", source, Cause(err))
	}
	head = head[:n]
	if strings.HasPrefix(wantType, "image/") {
		if got := http.DetectContentType(head); got != wantType {
			return Info{}, fmt.Errorf("file %q does not contain %s data (detected %s)", source, wantType, got)
		}
	}
	info, err := digest(io.MultiReader(bytes.NewReader(head), f))
	if err != nil {
		return Info{}, fmt.Errorf("file %q cannot be read: %w", source, Cause(err))
	}
	return info, nil
}

// CopyAtMost streams at most limit bytes and returns the size and digest of what
// it has written. A limit above the expected size shows that a file has grown.
func CopyAtMost(w io.Writer, r io.Reader, limit int64) (Info, error) {
	h := sha256.New()
	size, err := io.Copy(io.MultiWriter(h, w), io.LimitReader(r, limit))
	if err != nil {
		return Info{}, err
	}
	return Info{Size: size, Digest: hex.EncodeToString(h.Sum(nil))}, nil
}

// DigestFile streams the regular file at name and returns its size and digest.
func DigestFile(name string) (Info, error) {
	f, _, err := openRegular(os.Stat, os.OpenFile, name)
	if err != nil {
		return Info{}, err
	}
	defer f.Close()
	return digest(f)
}

func digest(r io.Reader) (Info, error) {
	h := sha256.New()
	size, err := io.Copy(h, r)
	if err != nil {
		return Info{}, err
	}
	return Info{Size: size, Digest: hex.EncodeToString(h.Sum(nil))}, nil
}

// Cause drops the path from a file system error, because it may be absolute.
func Cause(err error) error {
	if pe, ok := errors.AsType[*fs.PathError](err); ok {
		return pe.Err
	}
	return err
}
