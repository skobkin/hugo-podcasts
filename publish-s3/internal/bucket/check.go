package bucket

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"net/http"
	"strings"

	"github.com/aws/aws-sdk-go-v2/service/s3/types"
)

// The check object. Its content never changes, so even a service that ignores
// conditions can only replace it by itself.
const markerText = "Written once by the hugo-podcasts publisher to check that the service never replaces an object.\n"

func (b *Bucket) marker() (Object, [32]byte) {
	sum := sha256.Sum256([]byte(markerText))
	return Object{Key: b.checkKey, ContentType: "text/plain", CacheControl: "no-store",
		Digest: hex.EncodeToString(sum[:]), Size: int64(len(markerText))}, sum
}

// CheckCreateOnly proves that the service refuses to replace an object. With
// multipart it proves it also for completed multipart uploads.
func (b *Bucket) CheckCreateOnly(ctx context.Context, multipart bool) error {
	o, sum := b.marker()
	state, err := b.checkMarker(ctx, o)
	if err != nil {
		return err
	}

	err = b.retryCheck(ctx, func() error { return b.put(ctx, o, []byte(markerText), sum) })
	switch {
	case err == nil:
		// It has just been created, or the service ignores the condition.
		if state, err = b.checkMarker(ctx, o); err != nil {
			return err
		}
		if state == Absent {
			return fmt.Errorf("the check object %q was written but the bucket does not have it; no media was written", o.Key)
		}
		if err := b.mustRefuse(b.put(ctx, o, []byte(markerText), sum)); err != nil {
			return err
		}
	case !precondition(err):
		return fmt.Errorf("cannot check create-only writes: %w", err)
	case state == Absent:
		// Another run has created it in between.
		if state, err = b.checkMarker(ctx, o); err != nil {
			return err
		}
		if state == Absent {
			return fmt.Errorf("the service refused to create %q, which it does not have; no media was written", o.Key)
		}
	}
	if !multipart {
		return nil
	}
	// Only the completion has the condition, so only its refusal proves
	// anything.
	var completed bool
	err = b.retryCheck(ctx, func() error {
		completed = false
		id, err := b.startUpload(ctx, o)
		if err != nil {
			return err
		}
		defer b.abort(ctx, o.Key, id)
		part, err := b.uploadPart(ctx, o.Key, id, 1, []byte(markerText), sum)
		if err != nil {
			return err
		}
		completed = true
		return b.complete(ctx, o.Key, id, []types.CompletedPart{part})
	})
	if !completed {
		return fmt.Errorf("cannot check create-only writes: %w", err)
	}
	return b.mustRefuse(err)
}

// checkMarker makes sure that the check key holds nothing but our marker.
func (b *Bucket) checkMarker(ctx context.Context, o Object) (State, error) {
	state, diff, err := b.Stat(ctx, o)
	if err != nil {
		return state, err
	}
	if state == Different {
		return state, fmt.Errorf("the object %q is not the check object of this tool (%s); choose another --check-key, or fix the service if it has just been written; no media was written",
			o.Key, strings.Join(diff, "; "))
	}
	return state, nil
}

// retryCheck repeats a write that met a concurrent one.
func (b *Bucket) retryCheck(ctx context.Context, write func() error) error {
	for attempt := 1; ; attempt++ {
		err := write()
		if httpStatus(err) != http.StatusConflict || attempt == starts {
			return err
		}
		if err := pause(ctx, attempt); err != nil {
			return fmt.Errorf("the check was cancelled: %w", err)
		}
	}
}

// mustRefuse judges a write over the existing marker.
func (b *Bucket) mustRefuse(err error) error {
	switch {
	case err == nil:
		return fmt.Errorf("the service replaced %q although the write was conditional, so it cannot protect existing objects; no media was written", b.checkKey)
	case precondition(err):
		return nil
	}
	return fmt.Errorf("cannot check create-only writes: %w", err)
}

func precondition(err error) bool {
	return httpStatus(err) == http.StatusPreconditionFailed
}
