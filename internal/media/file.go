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

// Inspect streams a regular file below root and returns its size and digest.
// os.Root refuses paths and symbolic links which lead outside root. Errors name
// only the relative path.
func Inspect(root *os.Root, source, wantType string) (Info, error) {
	f, err := root.Open(filepath.FromSlash(source))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return Info{}, fmt.Errorf("file %q does not exist below the media root", source)
		}
		return Info{}, fmt.Errorf("file %q cannot be opened below the media root: %w", source, Cause(err))
	}
	defer f.Close()

	st, err := f.Stat()
	switch {
	case err != nil:
		return Info{}, fmt.Errorf("file %q cannot be inspected: %w", source, Cause(err))
	case !st.Mode().IsRegular():
		return Info{}, fmt.Errorf("%q is not a regular file", source)
	case st.Size() == 0:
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

// DigestFile streams the file at name and returns its size and digest.
func DigestFile(name string) (Info, error) {
	f, err := os.Open(name)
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
