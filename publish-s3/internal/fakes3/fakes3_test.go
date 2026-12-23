package fakes3

import (
	"bytes"
	"context"
	"crypto/md5"
	"encoding/base64"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"
	"github.com/aws/aws-sdk-go-v2/service/s3/types"
	"github.com/aws/smithy-go"
)

var ctx = context.Background()

func client(s *Server) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: aws.String(s.URL()),
		Region:       "test",
		UsePathStyle: true,
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: "test-id", SecretAccessKey: "test-secret"}, nil
		}),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
		RetryMaxAttempts:           2,
	})
}

func put(c *s3.Client, key, body string) error {
	sum := md5.Sum([]byte(body))
	_, err := c.PutObject(ctx, &s3.PutObjectInput{
		Bucket: aws.String("media"), Key: &key, Body: strings.NewReader(body),
		IfNoneMatch: aws.String("*"), ContentType: aws.String("audio/mpeg"),
		ContentMD5: aws.String(base64.StdEncoding.EncodeToString(sum[:])),
		Metadata:   map[string]string{"podcasts-sha256": "abc"},
	})
	return err
}

// multipart uploads the parts under key with a conditional completion.
func multipart(t *testing.T, c *s3.Client, key string, parts ...[]byte) error {
	t.Helper()
	bucket := aws.String("media")
	up, err := c.CreateMultipartUpload(ctx, &s3.CreateMultipartUploadInput{
		Bucket: bucket, Key: &key, CacheControl: aws.String("max-age=1"),
	})
	if err != nil {
		t.Fatal(err)
	}
	var done []types.CompletedPart
	for i, part := range parts {
		number := aws.Int32(int32(i + 1))
		res, err := c.UploadPart(ctx, &s3.UploadPartInput{
			Bucket: bucket, Key: &key, UploadId: up.UploadId, PartNumber: number, Body: bytes.NewReader(part),
		})
		if err != nil {
			t.Fatal(err)
		}
		done = append(done, types.CompletedPart{PartNumber: number, ETag: res.ETag})
	}
	_, err = c.CompleteMultipartUpload(ctx, &s3.CompleteMultipartUploadInput{
		Bucket: bucket, Key: &key, UploadId: up.UploadId, IfNoneMatch: aws.String("*"),
		MultipartUpload: &types.CompletedMultipartUpload{Parts: done},
	})
	return err
}

func wantCode(t *testing.T, err error, code string) {
	t.Helper()
	var api smithy.APIError
	if !errors.As(err, &api) || api.ErrorCode() != code {
		t.Fatalf("error = %v, want %s", err, code)
	}
}

func TestObjects(t *testing.T) {
	s := New(t, "media")
	c := client(s)
	keys := []string{"Part 1+2.mp3", "a b", "a%20b", "dir/ü?#.mp3"}
	for _, key := range keys {
		if err := put(c, key, "text"); err != nil {
			t.Fatal(err)
		}
	}
	if got := s.Keys(); !slices.Equal(got, keys) {
		t.Fatalf("keys = %q", got)
	}
	head, err := c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("media"), Key: aws.String("a%20b")})
	if err != nil {
		t.Fatal(err)
	}
	if *head.ContentLength != 4 || *head.ContentType != "audio/mpeg" || head.Metadata["podcasts-sha256"] != "abc" {
		t.Fatalf("head = %+v", head)
	}
	wantCode(t, put(c, "a b", "other"), "PreconditionFailed")

	part := make([]byte, minPartSize)
	if err := multipart(t, c, "big", part, []byte("end")); err != nil {
		t.Fatal(err)
	}
	o, _ := s.Object("big")
	if len(o.Body) != minPartSize+3 || o.Header.Get("Cache-Control") != "max-age=1" {
		t.Fatalf("object of %d bytes with %v", len(o.Body), o.Header)
	}
	wantCode(t, multipart(t, c, "big", part), "PreconditionFailed")
	wantCode(t, multipart(t, c, "small", []byte("a"), []byte("b")), "EntityTooSmall")
	wantCode(t, multipart(t, c, "uneven", part, append(part, 0), part), "InvalidPart")
	if got := s.OpenUploads(); !slices.Equal(got, []string{"big", "small", "uneven"}) {
		t.Fatalf("open uploads = %q", got)
	}

	_, err = c.HeadObject(ctx, &s3.HeadObjectInput{Bucket: aws.String("media"), Key: aws.String("missing")})
	wantCode(t, err, "NotFound")
	if _, err = c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String("media")}); err != nil {
		t.Fatal(err)
	}
	if _, err = c.HeadBucket(ctx, &s3.HeadBucketInput{Bucket: aws.String("other")}); err == nil {
		t.Fatal("unknown bucket accepted")
	}

	s.IgnoreConditions, s.DropMetadata = true, true
	if err := put(c, "a b", "other"); err != nil {
		t.Fatal(err)
	}
	if o, _ := s.Object("a b"); string(o.Body) != "other" || o.Header.Get("X-Amz-Meta-Podcasts-Sha256") != "" {
		t.Fatalf("object = %q %v", o.Body, o.Header)
	}
}

func TestFaults(t *testing.T) {
	s := New(t, "media")
	c := client(s)
	// Handlers may still run when the client has given up, hence the atomic.
	var fault atomic.Pointer[Fault]
	s.Hook = func(r *Request, n int) Fault {
		if r.Key == "lost" {
			return Fault{DropAfter: n == 0}
		}
		return *fault.Load()
	}

	for _, status := range []int{409, 412, 429, 500} {
		s.ResetRequests()
		fault.Store(&Fault{Status: status, Code: "Injected"})
		wantCode(t, put(c, "k", "text"), "Injected")
		t.Logf("status %d: %d attempts", status, s.Writes())
	}

	// The retry of a lost response finds the object of the first attempt.
	s.ResetRequests()
	wantCode(t, put(c, "lost", "text"), "PreconditionFailed")
	if _, ok := s.Object("lost"); !ok {
		t.Fatal("object not stored")
	}

	fault.Store(&Fault{DropBefore: true})
	if err := put(c, "dropped", "text"); err == nil {
		t.Fatal("no error")
	}
	fault.Store(&Fault{ErrorIn200: true})
	wantCode(t, multipart(t, c, "in200", []byte("a")), "InternalError")

	fault.Store(&Fault{Before: func() { s.Put("won", Object{Body: []byte("theirs")}) }})
	wantCode(t, put(c, "won", "ours"), "PreconditionFailed")

	fault.Store(&Fault{Hang: true})
	short, cancel := context.WithTimeout(ctx, 100*time.Millisecond)
	defer cancel()
	_, err := c.HeadBucket(short, &s3.HeadBucketInput{Bucket: aws.String("media")})
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("error = %v", err)
	}
	if got := s.Keys(); !slices.Equal(got, []string{"lost", "won"}) {
		t.Fatalf("keys = %q", got)
	}
}

func TestRace(t *testing.T) {
	s := New(t, "media")
	c := client(s)
	var wg sync.WaitGroup
	errs := make([]error, 10)
	for i := range errs {
		wg.Go(func() { errs[i] = put(c, "k", fmt.Sprint(i)) })
	}
	wg.Wait()
	winners := 0
	for _, err := range errs {
		if err == nil {
			winners++
		} else {
			wantCode(t, err, "PreconditionFailed")
		}
	}
	if winners != 1 {
		t.Fatalf("%d winners", winners)
	}
}

type recorder struct {
	testing.TB
	errors int
}

func (r *recorder) Errorf(string, ...any) { r.errors++ }

func TestRejected(t *testing.T) {
	r := &recorder{TB: t}
	s := New(r, "media")
	c := client(s)
	bucket, key := aws.String("media"), aws.String("k")
	c.DeleteObject(ctx, &s3.DeleteObjectInput{Bucket: bucket, Key: key})
	c.ListObjectsV2(ctx, &s3.ListObjectsV2Input{Bucket: bucket})
	c.PutObject(ctx, &s3.PutObjectInput{Bucket: bucket, Key: key, ACL: types.ObjectCannedACLPublicRead})
	if r.errors != 3 || len(s.Keys()) != 0 {
		t.Fatalf("%d errors, keys %q", r.errors, s.Keys())
	}

	for name, want := range map[string]int{"": 403, "UNSIGNED-PAYLOAD": 501, strings.Repeat("0", 64): 400} {
		req, _ := http.NewRequest(http.MethodPut, s.URL()+"/media/k", strings.NewReader("text"))
		req.Header.Set("Expect", "100-continue")
		if name != "" {
			req.Header.Set("Authorization", "AWS4-HMAC-SHA256 test")
			req.Header.Set("X-Amz-Content-Sha256", name)
		}
		res, err := http.DefaultClient.Do(req)
		if err != nil {
			t.Fatal(err)
		}
		io.Copy(io.Discard, res.Body)
		res.Body.Close()
		if res.StatusCode != want {
			t.Errorf("hash %q: status %d, want %d", name, res.StatusCode, want)
		}
	}
}
