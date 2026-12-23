package bucket

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"time"

	v4 "github.com/aws/aws-sdk-go-v2/aws/signer/v4"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go/middleware"
)

const (
	starts = 3 // of one object, if a concurrent write gets in the way
	// Cleaning up and finding out what happened must also work after the
	// caller has cancelled.
	ownTimeout = 30 * time.Second
)

// Source gives the verified parts of a file.
type Source interface {
	Parts() int
	PartSize() int64
	Open() (PartReader, error)
}

// PartReader returns the parts one after another.
type PartReader interface {
	// Next returns the next verified part and its SHA-256. It returns io.EOF
	// after the last one, which also means that the file as a whole is
	// unchanged.
	Next(buf []byte) (data []byte, sum [32]byte, err error)
	Close() error
}

// ConflictError says that a key holds a different object.
type ConflictError struct {
	Key         string
	Differences []string
}

func (e *ConflictError) Error() string {
	return fmt.Sprintf("the bucket has a different object at %q, which is not replaced: %s", e.Key, strings.Join(e.Differences, "; "))
}

// Create writes an object that must not exist yet. present is true if a write
// failed but the store has exactly this object, because a response was lost or
// another publisher wrote the same content.
func (b *Bucket) Create(ctx context.Context, o Object, src Source) (present bool, err error) {
	for attempt := 1; ; attempt++ {
		writeErr := b.write(ctx, o, src)
		if _, ok := errors.AsType[*opError](writeErr); writeErr != nil && !ok {
			// No request has failed, but the source: it differs from the
			// inventory, whatever the bucket holds.
			return false, writeErr
		}

		own, cancel := context.WithTimeout(context.WithoutCancel(ctx), ownTimeout)
		state, diff, statErr := b.Stat(own, o)
		cancel()
		switch {
		case writeErr == nil && statErr != nil:
			return false, fmt.Errorf("%q was written but cannot be checked: %w", o.Key, statErr)
		case writeErr == nil && state == Absent:
			return false, fmt.Errorf("%q was written but the bucket does not have it; check the service", o.Key)
		case writeErr == nil && state == Different:
			return false, fmt.Errorf("the service stored %q in another way than it was sent: %s", o.Key, strings.Join(diff, "; "))
		case writeErr == nil:
			return false, nil
		case statErr != nil:
			return false, fmt.Errorf("%w; whether the object was stored is unknown: %w", writeErr, statErr)
		case state == Same:
			return true, nil
		case state == Different:
			return false, &ConflictError{Key: o.Key, Differences: diff}
		case !refused(writeErr) || attempt == starts:
			return false, writeErr
		}
		if err := pause(ctx, attempt); err != nil {
			return false, fmt.Errorf("writing %q was cancelled: %w", o.Key, err)
		}
	}
}

// refused reports whether the condition of a write did not hold, or could not be
// checked because of another write.
func refused(err error) bool { return precondition(err) || concurrent(err) }

// precondition reports whether the key was taken.
func precondition(err error) bool {
	return failedWith(err, http.StatusPreconditionFailed, "PreconditionFailed")
}

// concurrent reports whether another write got in the way.
func concurrent(err error) bool {
	return failedWith(err, http.StatusConflict, "ConditionalRequestConflict")
}

// failedWith looks at the code too, because the completion of a multipart upload
// may report an error in a response with status 200.
func failedWith(err error, status int, code string) bool {
	e, ok := errors.AsType[*opError](err)
	return ok && (e.status == status || e.code == code)
}

func pause(ctx context.Context, attempt int) error {
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-time.After(time.Duration(attempt) * restartPause):
		return nil
	}
}

// write makes one attempt. An upload of its own that it cannot complete is
// aborted. Its buffer is never used again, because after a failed request the
// transport may still read it.
func (b *Bucket) write(ctx context.Context, o Object, src Source) (err error) {
	r, err := src.Open()
	if err != nil {
		return err
	}
	defer r.Close()
	parts := src.Parts()
	buf := make([]byte, min(src.PartSize(), o.Size))
	var total int64
	next := func() ([]byte, [32]byte, error) {
		data, sum, err := r.Next(buf)
		if errors.Is(err, io.EOF) {
			err = fmt.Errorf("the source of %q ended early", o.Key)
		}
		total += int64(len(data))
		return data, sum, err
	}
	// Nothing is published before the reader has confirmed the whole file.
	end := func() error {
		switch _, _, err := r.Next(nil); {
		case err == nil || errors.Is(err, io.EOF) && total != o.Size:
			return fmt.Errorf("the source of %q has another size than expected", o.Key)
		case errors.Is(err, io.EOF):
			return nil
		default:
			return err
		}
	}

	if parts == 1 {
		data, sum, err := next()
		if err != nil {
			return err
		}
		if err := end(); err != nil {
			return err
		}
		return b.put(ctx, o, data, sum)
	}

	id, err := b.startUpload(ctx, o)
	if err != nil {
		return err
	}
	defer func() {
		if err != nil {
			b.abort(ctx, o.Key, id)
		}
	}()
	done := make([]types.CompletedPart, 0, parts)
	for number := int32(1); int(number) <= parts; number++ {
		data, sum, err := next()
		if err != nil {
			return err
		}
		part, err := b.uploadPart(ctx, o.Key, id, number, data, sum)
		if err != nil {
			return err
		}
		done = append(done, part)
	}
	if err := end(); err != nil {
		return err
	}
	return b.complete(ctx, o.Key, id, done)
}

// withPayloadHash signs the hash of the verified part. Over TLS the SDK would
// otherwise sign no payload at all.
func withPayloadHash(sum [32]byte) func(*s3.Options) {
	hash := hex.EncodeToString(sum[:])
	return func(o *s3.Options) {
		o.APIOptions = append(slices.Clip(o.APIOptions), func(stack *middleware.Stack) error {
			return stack.Finalize.Insert(middleware.FinalizeMiddlewareFunc("PodcastsPayloadHash",
				func(ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler) (middleware.FinalizeOutput, middleware.Metadata, error) {
					return next.HandleFinalize(v4.SetPayloadHash(ctx, hash), in)
				}), "ComputePayloadHash", middleware.Before)
		})
	}
}

func contentMD5(data []byte) *string {
	sum := md5.Sum(data)
	s := base64.StdEncoding.EncodeToString(sum[:])
	return &s
}

var noneMatch = "*"

func (b *Bucket) put(ctx context.Context, o Object, data []byte, sum [32]byte) error {
	_, err := b.client.PutObject(ctx, &s3.PutObjectInput{
		Bucket: &b.name, Key: &o.Key, Body: bytes.NewReader(data), ContentMD5: contentMD5(data), IfNoneMatch: &noneMatch,
		ContentType: &o.ContentType, CacheControl: &o.CacheControl, Metadata: o.metadata(),
	}, withPayloadHash(sum))
	if err != nil {
		return translate(ctx, fmt.Sprintf("writing %q", o.Key), err)
	}
	return nil
}

// startUpload creates a multipart upload. If an attempt may have created one
// whose ID never arrived, it leaves a warning.
func (b *Bucket) startUpload(ctx context.Context, o Object) (string, error) {
	lost := 0
	watch := func(opts *s3.Options) {
		opts.APIOptions = append(slices.Clip(opts.APIOptions), func(stack *middleware.Stack) error {
			// At the end of the step, so it sees every attempt.
			return stack.Finalize.Add(middleware.FinalizeMiddlewareFunc("PodcastsUnclear",
				func(ctx context.Context, in middleware.FinalizeInput, next middleware.FinalizeHandler) (middleware.FinalizeOutput, middleware.Metadata, error) {
					sent := ctx.Err() == nil
					out, meta, err := next.HandleFinalize(ctx, in)
					if err != nil && sent && unclear(err) {
						lost++
					}
					return out, meta, err
				}), middleware.After)
		})
	}
	out, err := b.client.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: &b.name, Key: &o.Key,
		ContentType: &o.ContentType, CacheControl: &o.CacheControl, Metadata: o.metadata(),
	}, watch)
	if lost > 0 {
		b.leftover(o.Key)
	}
	if err != nil {
		return "", translate(ctx, fmt.Sprintf("starting the upload of %q", o.Key), err)
	}
	if out.UploadId == nil || *out.UploadId == "" {
		b.leftover(o.Key)
		return "", fmt.Errorf("starting the upload of %q failed: the service gave no upload ID", o.Key)
	}
	return *out.UploadId, nil
}

// unclear reports whether a failed request may still have had its effect.
func unclear(err error) bool {
	switch status := httpStatus(err); {
	case status == 0:
		op, ok := errors.AsType[*net.OpError](err)
		return !ok || op.Op != "dial"
	case status < 300:
		return true
	default:
		return status >= 500 && status != http.StatusNotImplemented && status != http.StatusServiceUnavailable
	}
}

func (b *Bucket) uploadPart(ctx context.Context, key, id string, number int32, data []byte, sum [32]byte) (types.CompletedPart, error) {
	out, err := b.client.UploadPart(ctx, &s3.UploadPartInput{
		Bucket: &b.name, Key: &key, UploadId: &id, PartNumber: &number,
		Body: bytes.NewReader(data), ContentMD5: contentMD5(data),
	}, withPayloadHash(sum))
	if err != nil {
		return types.CompletedPart{}, translate(ctx, fmt.Sprintf("uploading part %d of %q", number, key), err)
	}
	return types.CompletedPart{PartNumber: &number, ETag: out.ETag}, nil
}

func (b *Bucket) complete(ctx context.Context, key, id string, parts []types.CompletedPart) error {
	_, err := b.client.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: &b.name, Key: &key, UploadId: &id, IfNoneMatch: &noneMatch,
		MultipartUpload: &types.CompletedMultipartUpload{Parts: parts},
	})
	if err != nil {
		return translate(ctx, fmt.Sprintf("completing the upload of %q", key), err)
	}
	return nil
}

// abort removes an upload that this run has created, and only such a one.
func (b *Bucket) abort(ctx context.Context, key, id string) {
	own, cancel := context.WithTimeout(context.WithoutCancel(ctx), ownTimeout)
	defer cancel()
	_, err := b.client.AbortMultipartUpload(own, &s3.AbortMultipartUploadInput{Bucket: &b.name, Key: &key, UploadId: &id})
	// 404 means that it is gone already, for example because it was completed.
	if err != nil && httpStatus(err) != http.StatusNotFound {
		b.leftover(key)
	}
}

func (b *Bucket) leftover(key string) {
	warning := fmt.Sprintf("an unfinished upload of %q may remain in the bucket; a lifecycle rule for incomplete multipart uploads removes it", key)
	if !slices.Contains(b.leftovers, warning) {
		b.leftovers = append(b.leftovers, warning)
	}
}
