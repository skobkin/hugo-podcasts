package bucket

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/aws/retry"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"git.skobk.in/skobkin/hugo-podcasts/publish-s3/internal/fakes3"
)

const (
	mib      = 1 << 20
	partSize = 5 * mib
	key      = "shows/sample/Part 1+2 ü.mp3"
)

var ctx = context.Background()

func TestMain(m *testing.M) {
	retryBackoff = retry.BackoffDelayerFunc(func(int, error) (time.Duration, error) { return 0, nil })
	restartPause = time.Millisecond
	os.Exit(m.Run())
}

// environment isolates the test from the AWS settings of the machine.
func environment(t *testing.T) {
	t.Helper()
	for _, entry := range os.Environ() {
		if name, _, _ := strings.Cut(entry, "="); strings.HasPrefix(name, "AWS_") {
			t.Setenv(name, "") // restores it later
			os.Unsetenv(name)
		}
	}
	dir := t.TempDir()
	for name, value := range map[string]string{
		"AWS_ACCESS_KEY_ID":           "test-id",
		"AWS_SECRET_ACCESS_KEY":       "test-secret",
		"AWS_SESSION_TOKEN":           "test-token",
		"AWS_CONFIG_FILE":             filepath.Join(dir, "config"),
		"AWS_SHARED_CREDENTIALS_FILE": filepath.Join(dir, "credentials"),
		"AWS_EC2_METADATA_DISABLED":   "true",
		// Must have no effect.
		"AWS_REQUEST_CHECKSUM_CALCULATION": "when_supported",
		"AWS_MAX_ATTEMPTS":                 "9",
	} {
		t.Setenv(name, value)
	}
}

func settings(s *fakes3.Server) Settings {
	return Settings{Bucket: "media", Region: "test", Endpoint: s.URL(), PathStyle: true}
}

func open(t *testing.T, s *fakes3.Server) *Bucket {
	t.Helper()
	b, err := Open(ctx, settings(s))
	if err != nil {
		t.Fatal(err)
	}
	s.ResetRequests()
	return b
}

// reach opens the bucket and makes the first request to it.
func reach(st Settings) error {
	b, err := Open(ctx, st)
	if err != nil {
		return err
	}
	o, _ := single()
	_, _, err = b.Stat(ctx, o)
	return err
}

func start(t *testing.T) (*fakes3.Server, *Bucket) {
	t.Helper()
	environment(t)
	s := fakes3.New(t, "media")
	return s, open(t, s)
}

// memory is a Source of bytes in memory.
type memory struct {
	data   []byte
	part   int64
	before func(part int) error // may fail a part
	end    error                // instead of io.EOF
}

func (m *memory) Parts() int      { return int((int64(len(m.data)) + m.part - 1) / m.part) }
func (m *memory) PartSize() int64 { return m.part }
func (m *memory) Open() (PartReader, error) {
	return &memoryReader{source: m}, nil
}

type memoryReader struct {
	source *memory
	next   int
}

func (r *memoryReader) Next(buf []byte) ([]byte, [32]byte, error) {
	m := r.source
	if r.next == m.Parts() {
		if m.end != nil {
			return nil, [32]byte{}, m.end
		}
		return nil, [32]byte{}, io.EOF
	}
	if m.before != nil {
		if err := m.before(r.next); err != nil {
			return nil, [32]byte{}, err
		}
	}
	rest := m.data[int64(r.next)*m.part:]
	data := buf[:min(int64(len(rest)), m.part)]
	copy(data, rest)
	r.next++
	return data, sha256.Sum256(data), nil
}

func (r *memoryReader) Close() error { return nil }

func content(size int) []byte {
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i % 251)
	}
	return b
}

func object(data []byte) (Object, *memory) {
	sum := sha256.Sum256(data)
	return Object{Key: key, ContentType: "audio/mpeg", CacheControl: "public, max-age=86400",
		Digest: hex.EncodeToString(sum[:]), Size: int64(len(data))}, &memory{data: data, part: partSize}
}

func single() (Object, *memory)    { return object([]byte("a small episode")) }
func multipart() (Object, *memory) { return object(content(2*partSize + 17)) }

var shapes = []struct {
	name  string
	make  func() (Object, *memory)
	write string // the request that publishes
}{
	{"single", single, "PutObject"},
	{"multipart", multipart, "CompleteMultipartUpload"},
}

func stored(o Object, data []byte) fakes3.Object {
	return fakes3.Object{Body: data, Header: http.Header{
		"Content-Type":               {o.ContentType},
		"Cache-Control":              {o.CacheControl},
		"X-Amz-Meta-Podcasts-Sha256": {o.Digest},
	}}
}

func count(s *fakes3.Server, op string) int {
	n := 0
	for _, r := range s.Requests() {
		if r.Op == op {
			n++
		}
	}
	return n
}

// fail injects the fault into every request of one operation.
func fail(op string, f fakes3.Fault) func(*fakes3.Request, int) fakes3.Fault {
	return func(r *fakes3.Request, _ int) fakes3.Fault {
		if r.Op == op {
			return f
		}
		return fakes3.Fault{}
	}
}

// first injects the fault into the first request of one operation.
func first(op string, f fakes3.Fault) func(*fakes3.Request, int) fakes3.Fault {
	return func(r *fakes3.Request, n int) fakes3.Fault {
		if r.Op == op && n == 0 {
			return f
		}
		return fakes3.Fault{}
	}
}

func clean(t *testing.T, s *fakes3.Server, b *Bucket) {
	t.Helper()
	if u := s.OpenUploads(); len(u) != 0 {
		t.Errorf("open uploads: %v", u)
	}
	if w := b.Leftovers(); len(w) != 0 {
		t.Errorf("warnings: %v", w)
	}
}

func nothingStored(t *testing.T, s *fakes3.Server) {
	t.Helper()
	if k := s.Keys(); len(k) != 0 {
		t.Errorf("stored: %v", k)
	}
}

func TestCreate(t *testing.T) {
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			s, b := start(t)
			o, src := shape.make()
			if state, _, err := b.Stat(ctx, o); state != Absent || err != nil {
				t.Fatal(state, err)
			}
			present, err := b.Create(ctx, o, src)
			if present || err != nil {
				t.Fatal(present, err)
			}
			got, ok := s.Object(key)
			want := stored(o, src.data)
			if !ok || !bytes.Equal(got.Body, want.Body) || fmt.Sprint(got.Header) != fmt.Sprint(want.Header) {
				t.Errorf("stored header %v", got.Header)
			}
			if state, diff, err := b.Stat(ctx, o); state != Same || diff != nil || err != nil {
				t.Error(state, diff, err)
			}
			for _, r := range s.Requests() {
				if (r.Op == shape.write) != (r.Header.Get("If-None-Match") == "*") {
					t.Errorf("%s: If-None-Match %q", r.Op, r.Header.Get("If-None-Match"))
				}
				if r.Header.Get("X-Amz-Trailer") != "" || r.Header.Get("X-Amz-Sdk-Checksum-Algorithm") != "" {
					t.Errorf("%s: checksum of the SDK: %v", r.Op, r.Header)
				}
			}
			clean(t, s, b)
		})
	}
}

func TestTLS(t *testing.T) {
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			environment(t)
			s := fakes3.NewTLS(t, "media")
			ca := filepath.Join(t.TempDir(), "ca.pem")
			if err := os.WriteFile(ca, s.CertPEM(), 0o600); err != nil {
				t.Fatal(err)
			}
			t.Setenv("AWS_CA_BUNDLE", ca)
			b := open(t, s)
			o, src := shape.make()
			if _, err := b.Create(ctx, o, src); err != nil {
				t.Fatal(err)
			}
			var hashes []string
			for part := range slices.Chunk(src.data, partSize) {
				sum := sha256.Sum256(part)
				hashes = append(hashes, hex.EncodeToString(sum[:]))
			}
			var sent []string
			for _, r := range s.Requests() {
				if r.Header.Get("X-Amz-Security-Token") != "test-token" {
					t.Errorf("%s: no session token", r.Op)
				}
				if r.Header.Get("X-Amz-Acl") != "" {
					t.Errorf("%s: ACL header", r.Op)
				}
				if r.Op == "PutObject" || r.Op == "UploadPart" {
					sent = append(sent, r.Header.Get("X-Amz-Content-Sha256"))
					if r.Header.Get("Content-Md5") == "" {
						t.Errorf("%s: no Content-MD5", r.Op)
					}
				}
			}
			if !slices.Equal(sent, hashes) {
				t.Errorf("payload hashes %v, want %v", sent, hashes)
			}
		})
	}
}

func TestStatDifferences(t *testing.T) {
	environment(t)
	s := fakes3.New(t, "media")
	var forbidden atomic.Bool
	s.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
		if r.Op == "HeadObject" && forbidden.Load() {
			return fakes3.Fault{Status: 403}
		}
		return fakes3.Fault{}
	}
	b := open(t, s)
	o, src := single()
	const remote = "REMOTEMARKER"
	for _, c := range []struct {
		change func(*fakes3.Object)
		want   string
	}{
		{func(f *fakes3.Object) { f.Body = append(f.Body, '!') }, "its size is not 15 bytes"},
		{func(f *fakes3.Object) {
			f.Body = []byte("another episode")
			f.Header.Set("X-Amz-Meta-Podcasts-Sha256", strings.Repeat("0", 64))
		}, `its podcasts-sha256 is not "` + o.Digest},
		{func(f *fakes3.Object) { f.Header.Del("X-Amz-Meta-Podcasts-Sha256") }, "it has no podcasts-sha256 metadata, so its contents cannot be verified"},
		{func(f *fakes3.Object) { f.Header.Set("Content-Type", remote) }, `its Content-Type is not "audio/mpeg"`},
		{func(f *fakes3.Object) { f.Header.Set("Cache-Control", remote) }, `its Cache-Control is not "public, max-age=86400"`},
		{func(f *fakes3.Object) { f.Header.Del("Cache-Control") }, `it has no Cache-Control, expected "public, max-age=86400"`},
		{func(f *fakes3.Object) { f.Header.Set("X-Amz-Meta-Podcasts-Sha256", remote) }, `its podcasts-sha256 is not "`},
		{func(f *fakes3.Object) { f.Header.Set("Content-Encoding", remote) }, "it has a Content-Encoding, but none is expected"},
		{func(f *fakes3.Object) { f.Header.Set("Content-Disposition", remote) }, "it has a Content-Disposition, but none is expected"},
	} {
		f := stored(o, bytes.Clone(src.data))
		f.Header.Set("X-Amz-Meta-"+remote, remote) // no difference
		c.change(&f)
		s.Put(key, f)
		state, diff, err := b.Stat(ctx, o)
		if err != nil || state != Different || len(diff) != 1 || !strings.HasPrefix(diff[0], c.want) ||
			strings.Contains(strings.ToUpper(diff[0]), remote) {
			t.Errorf("%q: %v %q %v", c.want, state, diff, err)
		}
	}
	forbidden.Store(true)
	if state, _, err := b.Stat(ctx, o); err == nil || !strings.Contains(err.Error(), "s3:ListBucket") {
		t.Error(state, err)
	}
}

func TestLostResponse(t *testing.T) {
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			s, b := start(t)
			o, src := shape.make()
			s.Hook = first(shape.write, fakes3.Fault{DropAfter: true})
			present, err := b.Create(ctx, o, src)
			if !present || err != nil {
				t.Fatal(present, err)
			}
			clean(t, s, b)
		})
	}
}

func TestOtherPublisherWins(t *testing.T) {
	for _, shape := range shapes {
		for _, same := range []bool{false, true} {
			t.Run(fmt.Sprintf("%s same=%v", shape.name, same), func(t *testing.T) {
				s, b := start(t)
				o, src := shape.make()
				winner := stored(o, src.data)
				if !same {
					other := bytes.Clone(src.data)
					other[0]++
					wo, _ := object(other)
					winner = stored(wo, other)
				}
				s.Hook = first(shape.write, fakes3.Fault{Before: func() { s.Put(key, winner) }})
				present, err := b.Create(ctx, o, src)
				if same && (!present || err != nil) {
					t.Fatal(present, err)
				}
				if conflict, ok := errors.AsType[*ConflictError](err); !same && (!ok || conflict.Key != key || len(conflict.Differences) != 1) {
					t.Fatal(err)
				}
				if got, _ := s.Object(key); !bytes.Equal(got.Body, winner.Body) {
					t.Error("the winner's bytes were replaced")
				}
				clean(t, s, b)
			})
		}
	}
}

func TestConcurrentWrite(t *testing.T) {
	conflict := fakes3.Fault{Status: 409, Code: "ConditionalRequestConflict"}
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			s, b := start(t)
			o, src := shape.make()
			s.Hook = first(shape.write, conflict)
			if _, err := b.Create(ctx, o, src); err != nil || count(s, shape.write) != 2 {
				t.Fatal(err, count(s, shape.write))
			}
			clean(t, s, b)

			s, b = start(t)
			s.Hook = fail(shape.write, conflict)
			_, err := b.Create(ctx, o, src)
			if err == nil || count(s, shape.write) != starts || !strings.Contains(err.Error(), "ConditionalRequestConflict") {
				t.Fatal(err, count(s, shape.write))
			}
			nothingStored(t, s)
			clean(t, s, b)
		})
	}
}

func TestBoundedRetries(t *testing.T) {
	for _, c := range []struct {
		name, op string
		fault    fakes3.Fault
		shape    int
	}{
		{"error in 200", "CompleteMultipartUpload", fakes3.Fault{ErrorIn200: true}, 1},
		{"500 on put", "PutObject", fakes3.Fault{Status: 500, Code: "InternalError"}, 0},
		{"429 on part", "UploadPart", fakes3.Fault{Status: 429, Code: "TooMany"}, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, b := start(t)
			o, src := shapes[c.shape].make()
			s.Hook = fail(c.op, c.fault)
			if _, err := b.Create(ctx, o, src); err == nil {
				t.Fatal("no error")
			}
			if n := count(s, c.op); n != maxAttempts {
				t.Errorf("%d requests", n)
			}
			nothingStored(t, s)
			clean(t, s, b)
		})
	}
}

// The pauses must outlast a short network failure.
func TestRetryDelay(t *testing.T) {
	old := retryBackoff
	retryBackoff = nil
	t.Cleanup(func() { retryBackoff = old })
	_, b := start(t)
	var longest time.Duration
	for range 100 { // the pauses are random
		d, err := b.client.Options().Retryer.RetryDelay(maxAttempts-1, io.ErrUnexpectedEOF)
		if err != nil {
			t.Fatal(err)
		}
		longest = max(longest, d)
	}
	if longest < 2*time.Second || longest > ownTimeout/2 {
		t.Errorf("the longest last pause is %v", longest)
	}
}

func TestSourceFails(t *testing.T) {
	changed := errors.New("the file changed")
	t.Run("second part", func(t *testing.T) {
		s, b := start(t)
		o, src := multipart()
		src.before = func(part int) error {
			if part == 1 {
				return changed
			}
			return nil
		}
		if _, err := b.Create(ctx, o, src); !errors.Is(err, changed) {
			t.Fatal(err)
		}
		nothingStored(t, s)
		clean(t, s, b)
	})
	for _, shape := range shapes {
		t.Run("at the end, "+shape.name, func(t *testing.T) {
			s, b := start(t)
			o, src := shape.make()
			src.end = changed
			if _, err := b.Create(ctx, o, src); !errors.Is(err, changed) {
				t.Fatal(err)
			}
			if n := count(s, shape.write); n != 0 {
				t.Errorf("%d publishing requests", n)
			}
			nothingStored(t, s)
			clean(t, s, b)
		})
	}
}

func TestCancel(t *testing.T) {
	s, b := start(t)
	o, src := multipart()
	cancelling, cancel := context.WithCancel(ctx)
	defer cancel()
	s.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
		if r.Op != "UploadPart" {
			return fakes3.Fault{}
		}
		cancel()
		return fakes3.Fault{Hang: true}
	}
	began := time.Now()
	_, err := b.Create(cancelling, o, src)
	if !errors.Is(err, context.Canceled) || time.Since(began) > 10*time.Second {
		t.Fatal(err, time.Since(began))
	}
	if count(s, "AbortMultipartUpload") != 1 {
		t.Error("not aborted")
	}
	nothingStored(t, s)
	clean(t, s, b)
}

func TestAbort(t *testing.T) {
	for _, c := range []struct {
		name     string
		abort    fakes3.Fault
		warnings int
	}{
		{"fails", fakes3.Fault{Status: 403, Code: "AccessDenied"}, 1},
		{"already gone", fakes3.Fault{Status: 404, Code: "NoSuchUpload"}, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, b := start(t)
			o, src := multipart()
			s.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
				switch r.Op {
				case "UploadPart":
					return fakes3.Fault{Status: 403, Code: "AccessDenied"}
				case "AbortMultipartUpload":
					return c.abort
				}
				return fakes3.Fault{}
			}
			if _, err := b.Create(ctx, o, src); err == nil {
				t.Fatal("no error")
			}
			if w := b.Leftovers(); len(w) != c.warnings {
				t.Error(w)
			}
		})
	}
}

func TestLostUploadID(t *testing.T) {
	s, b := start(t)
	o, src := multipart()
	s.Hook = first("CreateMultipartUpload", fakes3.Fault{DropAfter: true})
	if _, err := b.Create(ctx, o, src); err != nil {
		t.Fatal(err)
	}
	if w := b.Leftovers(); len(w) != 1 || !strings.Contains(w[0], "lifecycle") {
		t.Error(w)
	}
	// The upload whose ID never arrived is left alone.
	if u := s.OpenUploads(); len(u) != 1 {
		t.Error(u)
	}

	// A clear refusal leaves nothing behind.
	s, b = start(t)
	s.Hook = fail("CreateMultipartUpload", fakes3.Fault{Status: 403, Code: "AccessDenied"})
	if _, err := b.Create(ctx, o, src); err == nil {
		t.Fatal("no error")
	}
	clean(t, s, b)
}

func TestOtherUploadUntouched(t *testing.T) {
	s, b := start(t)
	o, src := multipart()
	other := open(t, s)
	if _, err := other.startUpload(ctx, o); err != nil {
		t.Fatal(err)
	}
	s.Hook = first("UploadPart", fakes3.Fault{Status: 403, Code: "AccessDenied"})
	if _, err := b.Create(ctx, o, src); err == nil {
		t.Fatal("no error")
	}
	if _, err := b.Create(ctx, o, src); err != nil {
		t.Fatal(err)
	}
	if u := s.OpenUploads(); len(u) != 1 {
		t.Error(u)
	}
}

func TestCheckCreateOnly(t *testing.T) {
	for _, multi := range []bool{false, true} {
		t.Run(fmt.Sprintf("multipart=%v", multi), func(t *testing.T) {
			s, b := start(t)
			if err := b.CheckCreateOnly(ctx, multi); err != nil {
				t.Fatal(err)
			}
			marker, ok := s.Object(defaultCheckKey)
			if !ok || string(marker.Body) != markerText || marker.Header.Get("Content-Type") != "text/plain" {
				t.Fatal(marker.Header)
			}
			clean(t, s, b)

			s.ResetRequests()
			if err := b.CheckCreateOnly(ctx, multi); err != nil {
				t.Fatal(err)
			}
			if again, _ := s.Object(defaultCheckKey); fmt.Sprint(again) != fmt.Sprint(marker) {
				t.Error("the check object changed")
			}
			if count(s, "PutObject") != 1 {
				t.Error(count(s, "PutObject"))
			}
			clean(t, s, b)
		})
	}
}

// Another publisher may check the same key at the same moment.
func TestCheckCreateOnlyConcurrent(t *testing.T) {
	for n, name := range []string{"first write", "second write"} {
		t.Run(name, func(t *testing.T) {
			s, b := start(t)
			s.Hook = func(r *fakes3.Request, earlier int) fakes3.Fault {
				if r.Op == "PutObject" && earlier == n {
					return fakes3.Fault{Status: 409, Code: "ConditionalRequestConflict"}
				}
				return fakes3.Fault{}
			}
			if err := b.CheckCreateOnly(ctx, false); err != nil {
				t.Fatal(err)
			}
			clean(t, s, b)
		})
	}
}

// The completion of a multipart upload may report an error with status 200.
func TestCheckCreateOnlyErrorIn200(t *testing.T) {
	for code, attempts := range map[string]int{
		"PreconditionFailed":         maxAttempts,     // a refusal, as wanted
		"ConditionalRequestConflict": maxAttempts + 1, // then a new upload is refused with 412
	} {
		t.Run(code, func(t *testing.T) {
			s, b := start(t)
			s.Hook = func(r *fakes3.Request, n int) fakes3.Fault {
				if r.Op == "CompleteMultipartUpload" && n < maxAttempts {
					return fakes3.Fault{Status: 200, Code: code}
				}
				return fakes3.Fault{}
			}
			if err := b.CheckCreateOnly(ctx, true); err != nil {
				t.Fatal(err)
			}
			if n := count(s, "CompleteMultipartUpload"); n != attempts {
				t.Errorf("%d completions, want %d", n, attempts)
			}
			clean(t, s, b)
		})
	}
}

func TestCheckCreateOnlyFails(t *testing.T) {
	for _, c := range []struct {
		name  string
		setup func(*fakes3.Server)
		want  string
	}{
		{"conditions ignored", func(s *fakes3.Server) { s.IgnoreConditions = true }, "cannot protect"},
		{"ignored for completion", func(s *fakes3.Server) {
			s.Hook = fail("CompleteMultipartUpload", fakes3.Fault{Before: func() { s.IgnoreConditions = true }})
		}, "cannot protect"},
		{"metadata dropped", func(s *fakes3.Server) { s.DropMetadata = true }, "cannot be verified"},
		{"412 before completion", func(s *fakes3.Server) {
			s.Hook = fail("UploadPart", fakes3.Fault{Status: 412, Code: "PreconditionFailed"})
		}, "cannot check"},
		{"put refused", func(s *fakes3.Server) {
			s.Hook = fail("PutObject", fakes3.Fault{Status: 501, Code: "NotImplemented"})
		}, "NotImplemented"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, b := start(t)
			c.setup(s)
			err := b.CheckCreateOnly(ctx, true)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatal(err)
			}
			clean(t, s, b)
		})
	}

	t.Run("ignored on a later run", func(t *testing.T) {
		s, b := start(t)
		if err := b.CheckCreateOnly(ctx, false); err != nil {
			t.Fatal(err)
		}
		s.IgnoreConditions = true
		if err := b.CheckCreateOnly(ctx, false); err == nil || !strings.Contains(err.Error(), "cannot protect") {
			t.Fatal(err)
		}
	})

	t.Run("foreign object", func(t *testing.T) {
		s, b := start(t)
		foreign := fakes3.Object{Body: []byte("mine"), Header: http.Header{"Content-Type": {"text/plain"}}}
		s.Put(defaultCheckKey, foreign)
		err := b.CheckCreateOnly(ctx, true)
		if err == nil || !strings.Contains(err.Error(), "--check-key") || s.Writes() != 0 {
			t.Fatal(err, s.Writes())
		}
		if got, _ := s.Object(defaultCheckKey); string(got.Body) != "mine" {
			t.Error("replaced")
		}
	})
}

func TestEndpoint(t *testing.T) {
	for _, good := range []string{"https://s3.example.com", "https://s3.example.com/", "http://localhost:9000",
		"http://127.1.2.3", "http://[::1]:9000"} {
		if err := checkEndpoint(good); err != nil {
			t.Error(good, err)
		}
	}
	bad := []string{"http://s3.example.com", "http://10.0.0.1", "http://localhost.example.com", "s3.example.com",
		"ftp://localhost", "https://user:secret@s3.example.com", "https://s3.example.com?x=1",
		"https://s3.example.com/#a", "https://s3.example.com/path", "https://"}
	environment(t)
	for _, endpoint := range bad {
		_, err := Open(ctx, Settings{Bucket: "media", Region: "test", Endpoint: endpoint})
		if err == nil || !strings.Contains(err.Error(), "endpoint") || strings.Contains(err.Error(), "secret@") {
			t.Error("settings", endpoint, err)
		}
		t.Setenv("AWS_ENDPOINT_URL_S3", endpoint)
		_, err = Open(ctx, Settings{Bucket: "media", Region: "test"})
		if err == nil || !strings.Contains(err.Error(), "endpoint") || strings.Contains(err.Error(), "secret@") {
			t.Error("environment", endpoint, err)
		}
		os.Unsetenv("AWS_ENDPOINT_URL_S3")
	}
}

// A redirect could lead credentials to any address, also to plain http.
func TestRedirectNotFollowed(t *testing.T) {
	environment(t)
	var followed atomic.Int32
	target := httptest.NewServer(http.HandlerFunc(func(http.ResponseWriter, *http.Request) { followed.Add(1) }))
	defer target.Close()
	for _, status := range []int{http.StatusMovedPermanently, http.StatusTemporaryRedirect, http.StatusPermanentRedirect} {
		service := httptest.NewServer(http.RedirectHandler(target.URL, status))
		err := reach(Settings{Bucket: "media", Region: "test", Endpoint: service.URL, PathStyle: true})
		service.Close()
		if err == nil || !strings.Contains(err.Error(), fmt.Sprint(status)) {
			t.Errorf("status %d: %v", status, err)
		}
	}
	if n := followed.Load(); n != 0 {
		t.Errorf("%d redirects were followed", n)
	}
}

func TestOpenFromEnvironment(t *testing.T) {
	environment(t)
	s := fakes3.New(t, "media")
	t.Setenv("AWS_ENDPOINT_URL_S3", s.URL())
	t.Setenv("AWS_REGION", "test")
	if err := reach(Settings{Bucket: "media", PathStyle: true}); err != nil {
		t.Fatal(err)
	}
}

// With the bucket in the host name, requests could leave this machine in plain
// text, through a proxy or a DNS server that knows no subdomains of localhost.
func TestLocalhostPathStyle(t *testing.T) {
	environment(t)
	s := fakes3.New(t, "media")
	endpoint := strings.Replace(s.URL(), "127.0.0.1", "localhost", 1)
	if err := reach(Settings{Bucket: "media", Region: "test", Endpoint: endpoint}); err != nil {
		t.Error("settings", err)
	}
	t.Setenv("AWS_ENDPOINT_URL_S3", endpoint)
	if err := reach(Settings{Bucket: "media", Region: "test"}); err != nil {
		t.Error("environment", err)
	}
}

// Without any credentials, the SDK asks the metadata service of a cloud machine,
// which does not answer elsewhere. That must not look like slow credentials.
func TestNoMetadataService(t *testing.T) {
	environment(t)
	for _, name := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN", "AWS_EC2_METADATA_DISABLED"} {
		os.Unsetenv(name)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close() // the connections stay in the backlog
	t.Setenv("AWS_EC2_METADATA_SERVICE_ENDPOINT", "http://"+l.Addr().String())
	_, err = Open(ctx, Settings{Bucket: "media", Region: "test", Endpoint: "http://127.0.0.1:1"})
	if err == nil || !strings.Contains(err.Error(), "no usable AWS credentials") {
		t.Error(err)
	}
}

func TestOpenFails(t *testing.T) {
	const marker = "SECRETMARKER"
	environment(t)
	s := fakes3.New(t, "media")
	var status atomic.Int32 // of every request, if not 0
	s.Hook = func(*fakes3.Request, int) fakes3.Fault { return fakes3.Fault{Status: int(status.Load())} }
	check := func(t *testing.T, st Settings, want string) {
		t.Helper()
		err := reach(st)
		if err == nil || !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), marker) {
			t.Errorf("want %q: %v", want, err)
		}
	}
	other := settings(s)
	other.Bucket = "absent"
	check(t, other, "NoSuchBucket")
	check(t, other, "does not create buckets")
	status.Store(404) // like any web server
	check(t, settings(s), "does not say whether the bucket exists")
	status.Store(403)
	check(t, settings(s), "s3:ListBucket")
	check(t, settings(s), "check --bucket")
	status.Store(301)
	check(t, settings(s), "wrong region or endpoint")
	status.Store(0)

	noRegion := settings(s)
	noRegion.Region = ""
	check(t, noRegion, "no region")

	closed := settings(s)
	closed.Endpoint = "http://127.0.0.1:1"
	check(t, closed, "refused")

	t.Run("no credentials", func(t *testing.T) {
		os.Unsetenv("AWS_ACCESS_KEY_ID")
		os.Unsetenv("AWS_SECRET_ACCESS_KEY")
		check(t, settings(s), "no usable AWS credentials")
		t.Setenv("AWS_PROFILE", marker)
		check(t, settings(s), "profile does not exist")
	})
	t.Run("broken files", func(t *testing.T) {
		os.Unsetenv("AWS_ACCESS_KEY_ID")
		os.Unsetenv("AWS_SECRET_ACCESS_KEY")
		file := filepath.Join(t.TempDir(), "credentials")
		t.Setenv("AWS_SHARED_CREDENTIALS_FILE", file)
		for _, text := range []string{
			"[default\naws_secret_access_key " + marker,
			"[default]\ncredential_process = false " + marker + "\n",
			"[default]\naws_access_key_id = " + marker + "\n",
		} {
			if err := os.WriteFile(file, []byte(text), 0o600); err != nil {
				t.Fatal(err)
			}
			check(t, settings(s), "AWS")
		}
	})
}

func TestNoSecretsInErrors(t *testing.T) {
	const marker = "SECRETMARKER"
	environment(t)
	t.Setenv("AWS_ACCESS_KEY_ID", marker+"ID")
	t.Setenv("AWS_SECRET_ACCESS_KEY", marker+"KEY")
	t.Setenv("AWS_SESSION_TOKEN", marker+"TOKEN")
	s := fakes3.New(t, "media")
	b := open(t, s)
	o, src := multipart()
	var texts []string
	// The fields of the server must not change after the first request.
	var fault atomic.Pointer[fakes3.Fault]
	var headWorks atomic.Bool
	s.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
		if f := fault.Load(); f != nil && !(r.Op == "HeadObject" && headWorks.Load()) {
			return *f
		}
		return fakes3.Fault{}
	}
	for _, f := range []fakes3.Fault{
		{Status: 403, Code: "AccessDenied", Message: marker},
		{Status: 400, Code: marker, Message: marker},
		{DropBefore: true},
	} {
		fault.Store(&f)
		headWorks.Store(false)
		_, _, statErr := b.Stat(ctx, o)
		so, ssrc := single()
		_, singleErr := b.Create(ctx, so, ssrc)
		checkErr := b.CheckCreateOnly(ctx, true)
		// So that the errors of the writes themselves are reached too.
		headWorks.Store(true)
		_, createErr := b.Create(ctx, o, src)
		for _, err := range []error{statErr, singleErr, checkErr, createErr} {
			if err == nil {
				t.Fatal("no error")
			}
			texts = append(texts, err.Error())
		}
	}
	texts = append(texts, b.Leftovers()...)
	for _, text := range texts {
		if strings.Contains(text, marker) || strings.Contains(text, "127.0.0.1") {
			t.Error(text)
		}
	}
}

// The peer accepts the connection and then neither reads nor answers.
func TestStalledConnection(t *testing.T) {
	setStallTimeout(t, 50*time.Millisecond)
	_, b := start(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close() // the connections stay in the backlog
	b.client = s3.New(b.client.Options(), func(o *s3.Options) { o.BaseEndpoint = aws.String("http://" + l.Addr().String()) })
	data := content(32 * mib) // more than the buffers of the socket
	o, _ := object(data)
	begin := time.Now()
	_, err = b.Create(ctx, o, &memory{data: data, part: 64 * mib})
	if err == nil || !strings.Contains(err.Error(), "timed out") {
		t.Errorf("error %v, want a timeout", err)
	}
	if d := time.Since(begin); d > 20*time.Second {
		t.Errorf("gave up after %v", d)
	}
}

// A slow peer that makes progress is not cut off.
func TestSlowConnection(t *testing.T) {
	setStallTimeout(t, time.Second)
	environment(t)
	const size = 32 * mib
	var requests atomic.Int32
	server := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPut {
			return
		}
		requests.Add(1)
		for {
			if _, err := io.CopyN(io.Discard, r.Body, mib); err != nil {
				return
			}
			time.Sleep(50 * time.Millisecond)
		}
	}))
	defer server.Close()
	b, err := Open(ctx, Settings{Bucket: "media", Region: "test", Endpoint: server.URL, PathStyle: true})
	if err != nil {
		t.Fatal(err)
	}
	o, _ := object(content(size))
	begin := time.Now()
	if err := b.put(ctx, o, content(size), sha256.Sum256(content(size))); err != nil {
		t.Error(err)
	}
	if d := time.Since(begin); d < stallTimeout || requests.Load() != 1 {
		t.Errorf("%d requests in %v, want one that takes longer than the limit", requests.Load(), d)
	}
}

func setStallTimeout(t *testing.T, d time.Duration) {
	old := stallTimeout
	stallTimeout = d
	t.Cleanup(func() { stallTimeout = old })
}

// The source changes while another publisher stores the right file.
func TestChangedSourceIsNeverPresent(t *testing.T) {
	s, b := start(t)
	o, src := multipart()
	changed := errors.New("the source has changed")
	src.before = func(part int) error {
		if part == 0 {
			return nil
		}
		s.Put(o.Key, stored(o, src.data))
		return changed
	}
	if present, err := b.Create(ctx, o, src); present || !errors.Is(err, changed) {
		t.Errorf("present %v, error %v; want the error of the source", present, err)
	}
	clean(t, s, b)
}

// A service may say yes and store nothing, or something else.
func TestSuccessIsChecked(t *testing.T) {
	for name, tc := range map[string]struct {
		change func(*fakes3.Server, Object, []byte) fakes3.Fault
		want   string
	}{
		"nothing stored": {func(*fakes3.Server, Object, []byte) fakes3.Fault { return fakes3.Fault{Status: 404} }, "does not have it"},
		"other metadata": {func(s *fakes3.Server, o Object, data []byte) fakes3.Fault {
			return fakes3.Fault{Before: func() { s.Put(o.Key, fakes3.Object{Body: data, Header: http.Header{}}) }}
		}, "in another way"},
		"unknown": {func(*fakes3.Server, Object, []byte) fakes3.Fault {
			return fakes3.Fault{Status: 403, Code: "AccessDenied"}
		}, "cannot be checked"},
	} {
		for shape, make := range map[string]func() (Object, *memory){"single": single, "multipart": multipart} {
			t.Run(name+"/"+shape, func(t *testing.T) {
				s, b := start(t)
				o, src := make()
				s.Hook = func(r *fakes3.Request, n int) fakes3.Fault {
					if r.Op == "HeadObject" && n >= 2 { // after the first lookup, which sends two
						return tc.change(s, o, src.data)
					}
					return fakes3.Fault{}
				}
				if state, _, err := b.Stat(ctx, o); state != Absent || err != nil {
					t.Fatal(state, err)
				}
				present, err := b.Create(ctx, o, src)
				if present || err == nil || !strings.Contains(err.Error(), tc.want) {
					t.Errorf("present %v, error %v; want %q", present, err, tc.want)
				}
			})
		}
	}
}

// After a cancellation the tool still finds out whether the last write worked.
func TestCancelledWriteIsResolved(t *testing.T) {
	for op, make := range map[string]func() (Object, *memory){"PutObject": single, "CompleteMultipartUpload": multipart} {
		t.Run(op, func(t *testing.T) {
			s, b := start(t)
			o, src := make()
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			stored := func() {
				for range 1000 {
					if _, ok := s.Object(o.Key); ok {
						return
					}
					time.Sleep(5 * time.Millisecond)
				}
			}
			s.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
				switch r.Op {
				case op:
					return fakes3.Fault{Before: cancel, DropAfter: true}
				case "AbortMultipartUpload", "HeadObject":
					return fakes3.Fault{Before: stored} // the server is faster
				}
				return fakes3.Fault{}
			}
			if present, err := b.Create(ctx, o, src); !present || err != nil {
				t.Errorf("present %v, error %v; the object was stored", present, err)
			}
			clean(t, s, b)
		})
	}
}

// Credentials for the objects of one bucket may not look up the bucket itself.
func TestObjectPermissionsOnly(t *testing.T) {
	for _, shape := range shapes {
		t.Run(shape.name, func(t *testing.T) {
			s, b := start(t)
			s.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
				if r.Key == "" {
					return fakes3.Fault{Status: 403, Code: "AccessDenied"}
				}
				return fakes3.Fault{}
			}
			o, src := shape.make()
			for range 2 {
				if state, _, err := b.Stat(ctx, o); state != Absent || err != nil {
					t.Fatal(state, err)
				}
			}
			if n := count(s, "GetObject"); n != 1 {
				t.Errorf("%d GET requests, want one for the whole run", n)
			}
			if s.Writes() != 0 {
				t.Error("a lookup wrote something")
			}
			if err := b.CheckCreateOnly(ctx, src.Parts() > 1); err != nil {
				t.Fatal(err)
			}
			if present, err := b.Create(ctx, o, src); present || err != nil {
				t.Fatal(present, err)
			}
			if n := count(s, "HeadBucket"); n != 0 {
				t.Errorf("%d requests for the bucket itself", n)
			}
			clean(t, s, b)
		})
	}
}

// Only an explicit answer proves that an object is absent.
func TestUnclearAbsence(t *testing.T) {
	for _, c := range []struct {
		name      string
		head, get fakes3.Fault
		want      string
	}{
		{"forbidden HEAD", fakes3.Fault{Status: 403}, fakes3.Fault{}, "s3:ListBucket"},
		{"forbidden GET", fakes3.Fault{}, fakes3.Fault{Status: 403, Code: "AccessDenied"}, "s3:ListBucket"},
		{"unauthorized", fakes3.Fault{Status: 401}, fakes3.Fault{}, "check the credentials"},
		{"missing bucket", fakes3.Fault{Status: 404}, fakes3.Fault{Status: 404, Code: "NoSuchBucket"}, "does not create buckets"},
		{"unknown code", fakes3.Fault{Status: 404}, fakes3.Fault{Status: 404, Code: "REMOTEMARKER", Message: "REMOTEMARKER"}, "does not say"},
		{"server error", fakes3.Fault{}, fakes3.Fault{Status: 500, Code: "InternalError"}, "InternalError"},
		{"lost connection", fakes3.Fault{}, fakes3.Fault{DropBefore: true}, "the connection failed"},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, b := start(t)
			s.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
				switch r.Op {
				case "HeadObject":
					return c.head
				case "GetObject":
					return c.get
				}
				return fakes3.Fault{}
			}
			o, _ := single()
			_, _, err := b.Stat(ctx, o)
			if err == nil || !strings.Contains(err.Error(), c.want) || strings.Contains(err.Error(), "REMOTEMARKER") {
				t.Error(err)
			}
			if err := b.CheckCreateOnly(ctx, true); err == nil || s.Writes() != 0 {
				t.Errorf("%d writes, %v", s.Writes(), err)
			}
		})
	}
}

// Such a server may answer any GET with a page.
func TestContradictingAnswers(t *testing.T) {
	environment(t)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusNotFound)
		}
	}))
	defer server.Close()
	if err := reach(Settings{Bucket: "media", Region: "test", Endpoint: server.URL}); err == nil || !strings.Contains(err.Error(), "--endpoint") {
		t.Error(err)
	}
}

// Another publisher writes the object between the two requests of a lookup.
func TestAppearsDuringLookup(t *testing.T) {
	s, b := start(t)
	o, src := single()
	s.Hook = first("GetObject", fakes3.Fault{Before: func() { s.Put(key, stored(o, src.data)) }})
	if state, diff, err := b.Stat(ctx, o); state != Same || err != nil {
		t.Error(state, diff, err)
	}
}
