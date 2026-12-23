package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
	"git.skobk.in/skobkin/hugo-podcasts/publish-s3/internal/fakes3"
)

const (
	testBucket = "podcasts"
	checkKey   = ".hugo-podcasts/write-check"
)

// secrets must never be printed.
var secrets = []string{"AKIDSYNTHETIC", "synthetic-secret", "synthetic-session-token", "private-query", "server-private-message", "REMOTEMARKER"}

// fixture is a built site and a fake service.
type fixture struct {
	t      *testing.T
	site   string
	server *fakes3.Server
	inv    inventory.Inventory
}

// newFixture has no AWS configuration other than synthetic credentials.
func newFixture(t *testing.T) *fixture {
	t.Helper()
	for _, v := range os.Environ() {
		if name, _, _ := strings.Cut(v, "="); strings.HasPrefix(name, "AWS_") {
			t.Setenv(name, "")
			os.Unsetenv(name)
		}
	}
	empty := filepath.Join(t.TempDir(), "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("AWS_CONFIG_FILE", empty)
	t.Setenv("AWS_SHARED_CREDENTIALS_FILE", empty)
	t.Setenv("AWS_EC2_METADATA_DISABLED", "true")
	t.Setenv("AWS_ACCESS_KEY_ID", secrets[0])
	t.Setenv("AWS_SECRET_ACCESS_KEY", secrets[1])
	t.Setenv("AWS_SESSION_TOKEN", secrets[2])

	f := &fixture{t: t, site: t.TempDir(), server: fakes3.New(t, testBucket), inv: inventory.Inventory{
		Schema: inventory.Schema, Version: inventory.Version, Profile: "production",
		DigestAlgorithm: "sha256", Assets: []inventory.Asset{},
	}}
	f.write("build/podcasts/production/catalog.json",
		[]byte(`{"schema":"hugo-podcasts/catalog","version":1,"profile":"production","mediaRoot":"media","shows":[]}`))
	return f
}

func (f *fixture) write(name string, data []byte) {
	f.t.Helper()
	name = filepath.Join(f.site, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		f.t.Fatal(err)
	}
	if err := os.WriteFile(name, data, 0o644); err != nil {
		f.t.Fatal(err)
	}
}

func (f *fixture) save() {
	f.t.Helper()
	b, err := json.Marshal(f.inv)
	if err != nil {
		f.t.Fatal(err)
	}
	f.write("build/podcasts/production/inventory.json", b)
}

// add writes a media file named like its key and lists it in the inventory.
func (f *fixture) add(key, mode string, data []byte) {
	f.t.Helper()
	sum := sha256.Sum256(data)
	a := inventory.Asset{
		Ref: "shared/" + key, Kind: media.Audio, Mode: mode, Source: key, Destination: key,
		PublicURL: media.PublicURL("https://media.example.org", key), LegacyURL: "https://old.example.org/a?token=private-query",
		MIMEType: "audio/mpeg", Size: int64(len(data)), Digest: hex.EncodeToString(sum[:]), UsedBy: []string{"sample/one"},
	}
	a.EffectiveURL = a.LegacyURL
	f.inv.Assets = append(f.inv.Assets, a)
	f.write("media/"+key, data)
	f.save()
}

type result struct {
	code           int
	stdout, stderr string
}

func (f *fixture) runContext(ctx context.Context, command string, extra ...string) result {
	f.t.Helper()
	args := append([]string{command, "--site", f.site, "--bucket", testBucket, "--region", "us-east-1",
		"--endpoint", f.server.URL(), "--path-style", "--part-size", "5"}, extra...)
	return f.invoke(ctx, args...)
}

func (f *fixture) run(command string, extra ...string) result {
	f.t.Helper()
	return f.runContext(f.t.Context(), command, extra...)
}

func (f *fixture) invoke(ctx context.Context, args ...string) result {
	f.t.Helper()
	var stdout, stderr bytes.Buffer
	r := result{code: run(ctx, args, &stdout, &stderr)}
	r.stdout, r.stderr = stdout.String(), stderr.String()
	for _, secret := range append(slices.Clone(secrets), f.server.URL()) {
		if strings.Contains(strings.ToLower(r.stdout+r.stderr), strings.ToLower(secret)) {
			f.t.Errorf("the output contains %q:\n%s%s", secret, r.stdout, r.stderr)
		}
	}
	return r
}

// expect checks the exit status and that every text is in the output.
func (f *fixture) expect(r result, code int, texts ...string) {
	f.t.Helper()
	if r.code != code {
		f.t.Fatalf("exit %d, want %d\nstdout:\n%sstderr:\n%s", r.code, code, r.stdout, r.stderr)
	}
	for _, text := range texts {
		if !strings.Contains(r.stdout+r.stderr, text) {
			f.t.Errorf("the output lacks %q\nstdout:\n%sstderr:\n%s", text, r.stdout, r.stderr)
		}
	}
	if ready := strings.Contains(r.stdout, "Ready:"); ready != (code == 0) {
		f.t.Errorf("exit %d with this report:\n%s", code, r.stdout)
	}
}

func (f *fixture) noRequests() {
	f.t.Helper()
	if r := f.server.Requests(); len(r) != 0 {
		f.t.Errorf("%d requests were made, the first is %s %q", len(r), r[0].Op, r[0].Key)
	}
}

// stored counts the successful writes of media objects.
func (f *fixture) stored() []string {
	var keys []string
	for _, r := range f.server.Requests() {
		if (r.Op == "PutObject" || r.Op == "CompleteMultipartUpload") && r.Status == http.StatusOK && r.Key != checkKey {
			keys = append(keys, r.Key)
		}
	}
	return keys
}

func (f *fixture) absent(keys ...string) {
	f.t.Helper()
	for _, key := range keys {
		if _, ok := f.server.Object(key); ok {
			f.t.Errorf("object %q exists", key)
		}
	}
	if u := f.server.OpenUploads(); len(u) != 0 {
		f.t.Errorf("unfinished uploads: %q", u)
	}
}

// large needs a multipart upload with parts of 5 MiB.
func large() []byte { return bytes.Repeat([]byte("synthetic"), 600_000) }

func TestEmptySelection(t *testing.T) {
	f := newFixture(t)
	f.add("local.mp3", inventory.Local, []byte("local"))
	if err := os.RemoveAll(filepath.Join(f.site, "media")); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"AWS_ACCESS_KEY_ID", "AWS_SECRET_ACCESS_KEY", "AWS_SESSION_TOKEN"} {
		os.Unsetenv(name) // restored by newFixture's Setenv
	}
	for _, command := range []string{"compare", "upload"} {
		f.expect(f.invoke(t.Context(), command, "--site", f.site), 0, "no S3 files")
	}
	f.noRequests()
}

func TestCompareAndUpload(t *testing.T) {
	f := newFixture(t)
	f.add("shows/Part 1+2.mp3", inventory.S3, []byte("first"))
	f.add("shows/big.mp3", inventory.S3, large())
	f.add("local.mp3", inventory.Local, []byte("local"))

	f.expect(f.run("compare"), 3, `upload "shows/Part 1+2.mp3" (5 bytes)`, `upload "shows/big.mp3" (5400000 bytes)`, "Not ready")
	if n := f.server.Writes(); n != 0 {
		t.Errorf("compare made %d writes", n)
	}
	f.expect(f.run("upload"), 0, `uploaded "shows/Part 1+2.mp3" (5 bytes)`, `uploaded "shows/big.mp3" (5400000 bytes)`, "Ready:")
	for _, a := range f.inv.Assets[:2] {
		o, ok := f.server.Object(a.Destination)
		sum := sha256.Sum256(o.Body)
		if !ok || hex.EncodeToString(sum[:]) != a.Digest || o.Header.Get("Content-Type") != "audio/mpeg" ||
			o.Header.Get("X-Amz-Meta-Podcasts-Sha256") != a.Digest || o.Header.Get("Cache-Control") != "public, max-age=86400" {
			t.Errorf("object %q: found %v, header %v", a.Destination, ok, o.Header)
		}
	}
	f.absent("local.mp3")

	f.server.ResetRequests()
	f.expect(f.run("compare"), 0, `unchanged "shows/big.mp3"`, "Ready:")
	f.expect(f.run("upload"), 0, "Unchanged: 2.")
	if n := f.server.Writes(); n != 0 {
		t.Errorf("a run with nothing to do made %d writes", n)
	}
}

func TestConflicts(t *testing.T) {
	f := newFixture(t)
	for _, key := range []string{"a.mp3", "b.mp3", "c.mp3"} {
		f.add(key, inventory.S3, []byte(key))
	}
	f.server.Put("a.mp3", fakes3.Object{Body: []byte("other"), Header: http.Header{}})
	f.server.Put("c.mp3", fakes3.Object{Body: []byte("other"), Header: http.Header{}})
	for _, command := range []string{"compare", "upload"} {
		f.expect(f.run(command), 1, `conflict "a.mp3":`, `upload "b.mp3"`, `conflict "c.mp3":`, "Not ready")
	}
	if n := f.server.Writes(); n != 0 {
		t.Errorf("%d writes despite conflicts", n)
	}
}

func TestChangedSources(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	f.add("b.mp3", inventory.S3, []byte("second"))
	f.add("c.mp3", inventory.S3, []byte("third"))
	f.write("media/a.mp3", []byte("FIRST"))
	if err := os.Remove(filepath.Join(f.site, "media", "c.mp3")); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"compare", "upload"} {
		f.expect(f.run(command), 1, `asset "shared/a.mp3"`, "differs from the inventory", `asset "shared/c.mp3"`, "does not exist")
	}
	f.noRequests()
}

func TestSameSizeEditAfterUpload(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	f.expect(f.run("upload"), 0)

	name := filepath.Join(f.site, "media", "a.mp3")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	f.write("media/a.mp3", []byte("FIRST"))
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	f.server.ResetRequests()
	for _, command := range []string{"compare", "upload"} {
		r := f.run(command)
		f.expect(r, 1, "differs from the inventory")
		if strings.Contains(r.stdout, "unchanged") {
			t.Errorf("a changed file was reported as unchanged:\n%s", r.stdout)
		}
	}
	f.noRequests()
}

func TestSourceEditedDuringTransfer(t *testing.T) {
	for name, tc := range map[string]struct {
		data []byte
		op   string // the file changes during the first request of this kind
	}{
		"single":    {[]byte("first"), "HeadObject"},
		"multipart": {large(), "UploadPart"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.add("a.mp3", inventory.S3, tc.data)
			changed := slices.Clone(tc.data)
			changed[len(changed)-1]++
			f.server.Hook = func(r *fakes3.Request, n int) fakes3.Fault {
				if r.Op != tc.op || r.Key != "a.mp3" || n != 0 {
					return fakes3.Fault{}
				}
				return fakes3.Fault{Before: func() { f.write("media/a.mp3", changed) }}
			}
			f.expect(f.run("upload"), 1, "differs from the inventory", `failed "a.mp3"`, "safe to run upload again")
			f.absent("a.mp3")
		})
	}
}

func TestPartialFailureAndRerun(t *testing.T) {
	f := newFixture(t)
	for _, key := range []string{"a.mp3", "b.mp3", "c.mp3"} {
		f.add(key, inventory.S3, []byte(key))
	}
	f.server.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
		if r.Op == "PutObject" && r.Key == "b.mp3" {
			return fakes3.Fault{Status: 403, Code: "AccessDenied", Message: "server-private-message"}
		}
		return fakes3.Fault{}
	}
	f.expect(f.run("upload"), 1, `uploaded "a.mp3"`, `failed "b.mp3"`, `not uploaded "c.mp3"`,
		"uploaded: 1,", "failed: 1, not uploaded: 1.", "safe to run upload again", `asset "shared/b.mp3"`)
	f.absent("b.mp3", "c.mp3")

	f.server.Hook = nil
	f.server.ResetRequests()
	f.expect(f.run("upload"), 0, `unchanged "a.mp3"`, `uploaded "b.mp3"`, `uploaded "c.mp3"`)
	if got := f.stored(); !slices.Equal(got, []string{"b.mp3", "c.mp3"}) {
		t.Errorf("the rerun stored %q", got)
	}
}

func TestLostRace(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	f.server.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
		if r.Op != "PutObject" || r.Key != "a.mp3" {
			return fakes3.Fault{}
		}
		return fakes3.Fault{Before: func() {
			f.server.Put("a.mp3", fakes3.Object{Body: []byte("other"), Header: http.Header{}})
		}}
	}
	f.expect(f.run("upload"), 1, `conflict "a.mp3":`, "failed: 1, not uploaded: 0.")
	if o, _ := f.server.Object("a.mp3"); string(o.Body) != "other" {
		t.Errorf("the other publisher's object now holds %q", o.Body)
	}
}

func TestPreviewInventory(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	f.inv.Profile = "preview"
	f.save()
	f.expect(f.run("upload"), 1, "preview")
	f.noRequests()
}

func TestCancellation(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, large())
	f.add("b.mp3", inventory.S3, []byte("second"))
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	f.server.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
		switch {
		case r.Op == "UploadPart" && r.Key == "a.mp3":
			cancel()
			return fakes3.Fault{Hang: true}
		case r.Op == "AbortMultipartUpload" && r.Key == "a.mp3":
			return fakes3.Fault{Status: 403, Code: "AccessDenied", Message: "server-private-message"}
		}
		return fakes3.Fault{}
	}
	r := f.runContext(ctx, "upload")
	f.expect(r, 1, `failed "a.mp3"`, `not uploaded "b.mp3"`, "safe to run upload again")
	if !strings.Contains(r.stderr, "warning: ") {
		t.Errorf("no warning about the unfinished upload:\n%s", r.stderr)
	}
	if _, ok := f.server.Object("a.mp3"); ok {
		t.Error("the cancelled object exists")
	}
}

func TestServiceIgnoringConditions(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	f.server.IgnoreConditions = true
	f.expect(f.run("upload"), 1, `not uploaded "a.mp3"`)
	f.absent("a.mp3")
}

func TestCheckKeyClash(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	for _, command := range []string{"compare", "upload"} {
		f.expect(f.run(command, "--check-key", "a.mp3"), 1, "--check-key", `asset "shared/a.mp3"`)
	}
	f.noRequests()
}

func TestServerErrorBeforeComparison(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	f.server.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
		if r.Op == "HeadObject" {
			return fakes3.Fault{Status: 403, Code: "AccessDenied", Message: "server-private-message"}
		}
		return fakes3.Fault{}
	}
	f.expect(f.run("upload"), 1, "Not ready", "s3:ListBucket")
	if n := f.server.Writes(); n != 0 {
		t.Errorf("%d writes", n)
	}
}

func TestUsage(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	for _, tc := range []struct {
		args []string
		text string
	}{
		{nil, "Usage:"},
		{[]string{"publish"}, "unknown command"},
		{[]string{"upload", "--secret-key", "x"}, "Usage:"},
		{[]string{"upload", "extra"}, "unexpected argument"},
		{[]string{"upload", "--part-size", "4"}, "--part-size"},
		{[]string{"compare", "--part-size", "513"}, "--part-size"},
		{[]string{"upload", "--check-key", "/a"}, "--check-key"},
		{[]string{"upload", "--site", f.site}, "--bucket"},
		{[]string{"compare", "--site", f.site}, "--bucket"},
	} {
		f.expect(f.invoke(t.Context(), tc.args...), 2, tc.text)
	}
	f.expect(f.invoke(t.Context(), "compare", "--part-size", "512", "--site", f.site+"/none", "--bucket", testBucket), 1, "build the site first")
	f.noRequests()
	if r := f.invoke(t.Context(), "help"); r.code != 0 || !strings.Contains(r.stderr, "Usage:") {
		t.Errorf("help: exit %d\n%s", r.code, r.stderr)
	}
}

func TestLostResponse(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	f.server.Hook = func(r *fakes3.Request, n int) fakes3.Fault {
		return fakes3.Fault{DropAfter: r.Op == "PutObject" && r.Key == "a.mp3" && n == 0}
	}
	f.expect(f.run("upload"), 0, `present "a.mp3"`, "already present: 1.")
}

// Such a service protects small files only, so nothing may be written.
func TestServiceIgnoringConditionsOfMultipartUploads(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("small"))
	f.add("b.mp3", inventory.S3, large())
	f.server.Hook = func(r *fakes3.Request, _ int) fakes3.Fault {
		if r.Op == "CompleteMultipartUpload" {
			return fakes3.Fault{Before: func() { f.server.IgnoreConditions = true }}
		}
		return fakes3.Fault{}
	}
	f.expect(f.run("upload"), 1, "cannot protect existing objects", `not uploaded "a.mp3"`, `not uploaded "b.mp3"`)
	f.absent("a.mp3", "b.mp3")
}

// foreign is an object whose every header and metadata value is private.
func foreign() fakes3.Object {
	header := http.Header{}
	for _, name := range []string{"Content-Type", "Cache-Control", "Content-Encoding", "Content-Disposition",
		"X-Amz-Meta-Podcasts-Sha256", "X-Amz-Meta-Remotemarker", "X-Other"} {
		header.Set(name, "REMOTEMARKER/"+name)
	}
	return fakes3.Object{Body: []byte("REMOTEMARKER"), Header: header}
}

// Every report of a difference must name the fields and hide the remote values,
// which invoke checks.
func TestRemoteValuesStayPrivate(t *testing.T) {
	fields := []string{"its size is not", "its podcasts-sha256 is not", "its Content-Type is not", "its Cache-Control is not",
		"it has a Content-Encoding", "it has a Content-Disposition"}
	replace := func(f *fixture, op, key string, after bool) {
		f.server.Hook = func(r *fakes3.Request, n int) fakes3.Fault {
			// after: when the written object is looked at.
			if r.Op != op || r.Key != key || after && len(f.stored()) == 0 {
				return fakes3.Fault{}
			}
			return fakes3.Fault{Before: func() { f.server.Put(key, foreign()) }}
		}
	}
	for name, tc := range map[string]struct {
		data  []byte
		setup func(*fixture)
		text  string
	}{
		"comparison":         {[]byte("first"), func(f *fixture) { f.server.Put("a.mp3", foreign()) }, `conflict "a.mp3"`},
		"lost race":          {[]byte("first"), func(f *fixture) { replace(f, "PutObject", "a.mp3", false) }, `conflict "a.mp3"`},
		"lost race, large":   {large(), func(f *fixture) { replace(f, "CompleteMultipartUpload", "a.mp3", false) }, `conflict "a.mp3"`},
		"after the upload":   {[]byte("first"), func(f *fixture) { replace(f, "HeadObject", "a.mp3", true) }, "in another way than it was sent"},
		"check object":       {[]byte("first"), func(f *fixture) { f.server.Put(checkKey, foreign()) }, "is not the check object"},
		"check object, race": {[]byte("first"), func(f *fixture) { replace(f, "PutObject", checkKey, false) }, "is not the check object"},
	} {
		t.Run(name, func(t *testing.T) {
			f := newFixture(t)
			f.add("a.mp3", inventory.S3, tc.data)
			tc.setup(f)
			if name == "comparison" {
				f.expect(f.run("compare"), 1, append(fields, tc.text)...)
			}
			f.expect(f.run("upload"), 1, append(fields, tc.text)...)
		})
	}
}

// Without a lookup of the bucket, every object of a missing one looks absent.
func TestMissingBucket(t *testing.T) {
	f := newFixture(t)
	f.add("a.mp3", inventory.S3, []byte("first"))
	for _, command := range []string{"compare", "upload"} {
		f.expect(f.run(command, "--bucket", "absent"), 1, "NoSuchBucket", "does not create buckets", "Not ready")
	}
	if n := f.server.Writes(); n != 0 {
		t.Errorf("%d writes", n)
	}
}

// TestMain can also be the program itself, with the real standard streams.
func TestMain(m *testing.M) {
	if os.Getenv("PUBLISH_S3_MAIN") == "1" {
		main()
	}
	os.Exit(m.Run())
}

// A broken service sends more bytes than the answer has. Go's HTTP client logs
// them to the standard error.
func TestStrayBytesStayPrivate(t *testing.T) {
	f := newFixture(t)
	for i := range 20 { // it depends on timing
		f.add(fmt.Sprintf("%d.mp3", i), inventory.S3, []byte("first"))
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				if _, err := http.ReadRequest(bufio.NewReader(c)); err != nil {
					return
				}
				io.WriteString(c, "HTTP/1.1 200 OK\r\nContent-Length: 5\r\n\r\nREMOTEMARKER")
			}()
		}
	}()
	cmd := exec.Command(os.Args[0], "compare", "--site", f.site, "--bucket", testBucket, "--region", "us-east-1",
		"--endpoint", "http://"+l.Addr().String())
	cmd.Env = append(os.Environ(), "PUBLISH_S3_MAIN=1")
	out, err := cmd.CombinedOutput()
	if err == nil || !strings.Contains(string(out), "conflict") || strings.Contains(string(out), "REMOTEMARKER") {
		t.Errorf("%v\n%s", err, out)
	}
}
