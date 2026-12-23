// Package publish compares the S3 files of a build with a bucket and uploads
// those that are missing. It writes a report for people.
package publish

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/publish-s3/internal/artifact"
	"git.skobk.in/skobkin/hugo-podcasts/publish-s3/internal/bucket"
)

// Options describes one run.
type Options struct {
	Site      string // site directory
	Inventory string // inventory file
	MediaRoot string // empty: taken from the catalog next to the inventory
	PartSize  int64  // bytes
	Bucket    bucket.Settings
	Out       io.Writer // report
	Log       io.Writer // warnings
}

var (
	// ErrUploadsNeeded is returned by Compare if nothing conflicts, but not
	// every file is in the bucket. The report has said so.
	ErrUploadsNeeded = errors.New("uploads are needed")
	// ErrNoBucket means that there are files to publish and no bucket is named.
	ErrNoBucket = errors.New("name the bucket with --bucket")
)

// Compare reports what Upload would do. It writes nothing to the bucket.
func Compare(ctx context.Context, o Options) error { return run(ctx, o, false) }

// Upload stores the files that are not in the bucket yet.
func Upload(ctx context.Context, o Options) error { return run(ctx, o, true) }

// item is one file to publish.
type item struct {
	ref    string
	object bucket.Object
	source source
	state  bucket.State
}

// source hands a verified file to the bucket package.
type source struct{ *artifact.File }

func (s source) Open() (bucket.PartReader, error) {
	r, err := s.File.Open()
	if err != nil {
		return nil, err
	}
	return r, nil
}

func run(ctx context.Context, o Options, upload bool) error {
	inv, err := artifact.Load(o.Inventory)
	if err != nil {
		return err
	}
	selected := artifact.Selected(inv)
	if len(selected) == 0 {
		fmt.Fprintln(o.Out, "Ready: this build has no S3 files, so there is nothing to publish.")
		return nil
	}
	if o.Bucket.Bucket == "" {
		return ErrNoBucket
	}
	for _, a := range selected {
		if a.Destination == o.Bucket.CheckKey {
			return fmt.Errorf("%s: its destination %q is the key of the write check; pass another --check-key", inventory.Owner(a.Ref), a.Destination)
		}
	}

	// Every file is read before the first request.
	root, err := artifact.OpenMediaRoot(o.Site, o.MediaRoot, o.Inventory)
	if err != nil {
		return err
	}
	defer root.Close()
	items, err := verify(ctx, root, selected, o.PartSize)
	if err != nil {
		return err
	}

	b, err := bucket.Open(ctx, o.Bucket)
	if err != nil {
		return err
	}
	defer func() {
		for _, warning := range b.Leftovers() {
			fmt.Fprintf(o.Log, "warning: %s\n", warning)
		}
	}()
	return publish(ctx, o.Out, b, items, upload)
}

// verify compares all files with the inventory and reports every problem.
func verify(ctx context.Context, root *os.Root, selected []inventory.Asset, partSize int64) ([]*item, error) {
	var items []*item
	var problems []error
	for _, a := range selected {
		f, err := artifact.Verify(ctx, root, a, partSize)
		if ctx.Err() != nil {
			return nil, errors.New("cancelled while reading the media files; nothing was sent")
		}
		if err != nil {
			problems = append(problems, fmt.Errorf("%s: %w", inventory.Owner(a.Ref), err))
			continue
		}
		items = append(items, &item{
			ref:    a.Ref,
			source: source{f},
			object: bucket.Object{
				Key: a.Destination, ContentType: a.MIMEType, Digest: a.Digest, Size: a.Size,
				CacheControl: CacheControl(a.Destination, a.Digest),
			},
		})
	}
	return items, errors.Join(problems...)
}

// publish compares the files with the bucket and, if asked to, uploads those
// that are missing.
func publish(ctx context.Context, out io.Writer, b *bucket.Bucket, items []*item, upload bool) error {
	var absent []*item
	unchanged, conflicts := 0, 0
	for _, i := range items {
		state, differences, err := b.Stat(ctx, i.object)
		if err != nil {
			fmt.Fprintln(out, "Not ready: the bucket could not be compared with this build. Nothing was uploaded.")
			return err
		}
		switch i.state = state; state {
		case bucket.Same:
			unchanged++
			fmt.Fprintf(out, "unchanged %q\n", i.object.Key)
		case bucket.Absent:
			absent = append(absent, i)
			fmt.Fprintf(out, "upload %q (%d bytes)\n", i.object.Key, i.object.Size)
		default:
			conflicts++
			reportConflict(out, i.object.Key, differences)
		}
	}

	counts := fmt.Sprintf("S3 files: %d. Unchanged: %d", len(items), unchanged)
	switch {
	case conflicts > 0:
		fmt.Fprintf(out, "%s, to upload: %d, conflicts: %d. Not ready: nothing was uploaded.\n", counts, len(absent), conflicts)
		return errors.New("the bucket holds other objects at these keys, and they are never overwritten; publish the files under new destinations, or remove the objects yourself if they are wrong")
	case len(absent) == 0:
		fmt.Fprintf(out, "%s. Ready: every S3 file of this build is in the bucket.\n", counts)
		return nil
	case !upload:
		fmt.Fprintf(out, "%s, to upload: %d. Not ready: run upload before you deploy the site.\n", counts, len(absent))
		return ErrUploadsNeeded
	}

	multipart := false
	for _, i := range absent {
		multipart = multipart || i.source.Parts() > 1
	}
	uploaded, present, failed := 0, 0, 0
	// stopped ends the report after a failure. rest was not attempted.
	stopped := func(rest []*item, err error) error {
		for _, i := range rest {
			fmt.Fprintf(out, "not uploaded %q\n", i.object.Key)
		}
		fmt.Fprintf(out, "%s, uploaded: %d, already present: %d, failed: %d, not uploaded: %d. Not ready: it is safe to run upload again.\n",
			counts, uploaded, present, failed, len(rest))
		return err
	}
	if err := b.CheckCreateOnly(ctx, multipart); err != nil {
		return stopped(absent, err)
	}
	for n, i := range absent {
		found, err := b.Create(ctx, i.object, i.source)
		if err != nil {
			if conflict, ok := errors.AsType[*bucket.ConflictError](err); ok {
				reportConflict(out, conflict.Key, conflict.Differences)
			} else {
				// The error says whether the object may be there.
				fmt.Fprintf(out, "failed %q\n", i.object.Key)
			}
			failed++
			return stopped(absent[n+1:], fmt.Errorf("%s: %w", inventory.Owner(i.ref), err))
		}
		if found {
			present++
			fmt.Fprintf(out, "present %q: the bucket already has this content\n", i.object.Key)
		} else {
			uploaded++
			fmt.Fprintf(out, "uploaded %q (%d bytes)\n", i.object.Key, i.object.Size)
		}
	}
	fmt.Fprintf(out, "%s, uploaded: %d, already present: %d. Ready: every S3 file of this build is in the bucket.\n",
		counts, uploaded, present)
	return nil
}

func reportConflict(out io.Writer, key string, differences []string) {
	fmt.Fprintf(out, "conflict %q: %s\n", key, strings.Join(differences, "; "))
}
