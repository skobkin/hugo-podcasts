//go:build unix

package main

// Harness of the tests against a real S3 server in a local container. The
// scenarios are in integration_scenarios_test.go.

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	mathrand "math/rand/v2"
	"net"
	"net/http"
	"net/http/httptest"
	"net/http/httputil"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aws/aws-sdk-go-v2/aws"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
	"git.skobk.in/skobkin/hugo-podcasts/internal/media"
)

const (
	serverImage   = "versity/versitygw:v1.12.0@sha256:6c597c8e9f7aa4ea25ebc1c414349949d1b385a08eac84705e1ec2a876bb8158"
	secretMarker  = "S3TESTMARKER"
	accessKey     = "AK" + secretMarker + "0001"
	secretKey     = "sk-" + secretMarker + "-secret-0001"
	sessionToken  = "token-" + secretMarker + "-0001"
	privateText   = "SYNTHETIC-PRIVATE-MARKER"
	writeCheckKey = ".hugo-podcasts/write-check"
	stableCache   = "public, max-age=86400"
	foreverCache  = "public, max-age=31536000, immutable"
	digestName    = "podcasts-sha256"
)

// s3env is what all scenarios share: one server and the two programs.
type s3env struct {
	endpoint  string // of the server itself
	publisher string
	helper    string
	container string
	client    *s3.Client // of the root user
}

func newS3Env(t *testing.T) *s3env {
	t.Helper()
	bin := t.TempDir()
	e := &s3env{publisher: filepath.Join(bin, "publish-s3"), helper: filepath.Join(bin, "podcasts")}
	goBuild(t, ".", e.publisher, ".")
	goBuild(t, "..", e.helper, "./cmd/podcasts")

	suffix := make([]byte, 6)
	rand.Read(suffix)
	name := "publish-s3-test-" + hex.EncodeToString(suffix)
	e.container = name
	// Registered first, so that the container is removed even if "docker run"
	// fails half way. The name is random, so nothing else can be hit.
	t.Cleanup(func() {
		out, err := exec.Command("docker", "rm", "-f", name).CombinedOutput()
		if err != nil && !bytes.Contains(out, []byte("No such container")) && !bytes.Contains(out, []byte("already in progress")) {
			t.Errorf("cannot remove the container %s: %v\n%s", name, err, out)
		}
	})
	if out, err := exec.Command("docker", "run", "-d", "--rm", "--name", name, "--tmpfs", "/data", "--tmpfs", "/iam",
		"-e", "ROOT_ACCESS_KEY="+accessKey, "-e", "ROOT_SECRET_KEY="+secretKey,
		"-p", "127.0.0.1::7070", serverImage, "--iam-dir", "/iam", "posix", "/data").CombinedOutput(); err != nil {
		t.Fatalf("these tests need Docker: %v\n%s", err, out)
	}
	out, err := exec.Command("docker", "port", name, "7070/tcp").Output()
	if err != nil {
		t.Fatalf("docker port: %v", err)
	}
	address, _, _ := strings.Cut(strings.TrimSpace(string(out)), "\n")
	e.endpoint = "http://" + address
	for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(100 * time.Millisecond) {
		response, err := http.Get(e.endpoint)
		if err == nil {
			response.Body.Close()
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the S3 server does not answer: %v", err)
		}
	}
	e.client = e.newClient(accessKey, secretKey)
	return e
}

func (e *s3env) newClient(access, secret string) *s3.Client {
	return s3.New(s3.Options{
		BaseEndpoint: &e.endpoint, UsePathStyle: true, Region: "us-east-1",
		Credentials: aws.CredentialsProviderFunc(func(context.Context) (aws.Credentials, error) {
			return aws.Credentials{AccessKeyID: access, SecretAccessKey: secret}, nil
		}),
		RequestChecksumCalculation: aws.RequestChecksumCalculationWhenRequired,
		ResponseChecksumValidation: aws.ResponseChecksumValidationWhenRequired,
	})
}

// user is an account of the server without any permission of its own.
type user struct {
	access, secret string
}

func (u user) environment() []string {
	return []string{"AWS_ACCESS_KEY_ID=" + u.access, "AWS_SECRET_ACCESS_KEY=" + u.secret}
}

// newUser creates a user with the admin tool inside the container. The keys
// carry the secret marker, so they must not be printed either.
func (e *s3env) newUser(t *testing.T, number string) user {
	t.Helper()
	u := user{"AK" + secretMarker + number, "sk-" + secretMarker + "-secret-" + number}
	out, err := exec.Command("docker", "exec", e.container, "versitygw", "admin",
		"--access", accessKey, "--secret", secretKey, "--endpoint-url", "http://127.0.0.1:7070",
		"create-user", "--access", u.access, "--secret", u.secret, "--role", "user").CombinedOutput()
	if err != nil {
		t.Fatalf("create-user: %v\n%s", err, out)
	}
	return u
}

func goBuild(t *testing.T, dir, output, pkg string) {
	t.Helper()
	cmd := exec.Command("go", "build", "-o", output, pkg)
	cmd.Dir = dir
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("go build %s: %v\n%s", pkg, err, out)
	}
}

// Buckets.

type bucket struct {
	t    *testing.T
	e    *s3env
	name string
}

func (e *s3env) newBucket(t *testing.T) *bucket {
	t.Helper()
	suffix := make([]byte, 6)
	rand.Read(suffix)
	b := &bucket{t, e, "test-" + hex.EncodeToString(suffix)}
	if _, err := e.client.CreateBucket(context.Background(), &s3.CreateBucketInput{Bucket: &b.name}); err != nil {
		t.Fatalf("CreateBucket: %v", err)
	}
	return b
}

type object struct {
	body                               []byte
	contentType, cacheControl          string
	encoding, disposition, etag, stamp string
	metadata                           map[string]string
}

func (b *bucket) keys() []string {
	b.t.Helper()
	var keys []string
	pages := s3.NewListObjectsV2Paginator(b.e.client, &s3.ListObjectsV2Input{Bucket: &b.name})
	for pages.HasMorePages() {
		page, err := pages.NextPage(context.Background())
		if err != nil {
			b.t.Fatalf("ListObjectsV2: %v", err)
		}
		for _, o := range page.Contents {
			keys = append(keys, *o.Key)
		}
	}
	slices.Sort(keys)
	return keys
}

func (b *bucket) get(key string) object {
	b.t.Helper()
	out, err := b.e.client.GetObject(context.Background(), &s3.GetObjectInput{Bucket: &b.name, Key: &key})
	if err != nil {
		b.t.Fatalf("GetObject %q: %v", key, err)
	}
	defer out.Body.Close()
	body, err := io.ReadAll(out.Body)
	if err != nil {
		b.t.Fatal(err)
	}
	return object{
		body: body, contentType: aws.ToString(out.ContentType), cacheControl: aws.ToString(out.CacheControl),
		encoding: aws.ToString(out.ContentEncoding), disposition: aws.ToString(out.ContentDisposition),
		etag: aws.ToString(out.ETag), stamp: aws.ToTime(out.LastModified).String(), metadata: out.Metadata,
	}
}

func (b *bucket) put(key string, body []byte, contentType, cacheControl string, metadata map[string]string) {
	b.t.Helper()
	in := &s3.PutObjectInput{Bucket: &b.name, Key: &key, Body: bytes.NewReader(body), Metadata: metadata}
	if contentType != "" {
		in.ContentType = &contentType
	}
	if cacheControl != "" {
		in.CacheControl = &cacheControl
	}
	if _, err := b.e.client.PutObject(context.Background(), in); err != nil {
		b.t.Fatalf("PutObject %q: %v", key, err)
	}
}

// objects returns everything in the bucket, by key.
func (b *bucket) objects() map[string]object {
	b.t.Helper()
	objects := map[string]object{}
	for _, key := range b.keys() {
		objects[key] = b.get(key)
	}
	return objects
}

// expectKept requires that none of the objects was written again or changed.
func (b *bucket) expectKept(before map[string]object) {
	b.t.Helper()
	for key, o := range before {
		now := b.get(key)
		if now.stamp != o.stamp || now.etag != o.etag || !bytes.Equal(now.body, o.body) ||
			now.cacheControl != o.cacheControl || now.contentType != o.contentType || !maps.Equal(now.metadata, o.metadata) ||
			now.encoding != o.encoding || now.disposition != o.disposition {
			b.t.Errorf("%q was changed", key)
		}
	}
}

func (b *bucket) remove(keys ...string) {
	for _, key := range keys {
		b.e.client.DeleteObject(context.Background(), &s3.DeleteObjectInput{Bucket: &b.name, Key: &key})
	}
}

// uploads returns the unfinished multipart uploads as "key id".
func (b *bucket) uploads() []string {
	b.t.Helper()
	out, err := b.e.client.ListMultipartUploads(context.Background(), &s3.ListMultipartUploadsInput{Bucket: &b.name})
	if err != nil {
		b.t.Fatalf("ListMultipartUploads: %v", err)
	}
	var uploads []string
	for _, u := range out.Uploads {
		uploads = append(uploads, *u.Key+" "+*u.UploadId)
	}
	return uploads
}

// Proxy between the publisher and the server.

// proxy records the requests of the publisher and can disturb them. It keeps the
// Host header, which is part of the signature.
type proxy struct {
	url     string
	forward *httputil.ReverseProxy

	mu       sync.Mutex
	requests []string
	// hook, if set, runs before a request is forwarded. It returns true if it
	// has dealt with the request itself.
	hook func(http.ResponseWriter, *http.Request) bool
}

func (e *s3env) newProxy(t *testing.T) *proxy {
	t.Helper()
	target, err := url.Parse(e.endpoint)
	if err != nil {
		t.Fatal(err)
	}
	p := &proxy{forward: &httputil.ReverseProxy{
		Rewrite: func(r *httputil.ProxyRequest) {
			r.SetURL(target)
			r.Out.Host = r.In.Host
		},
		Transport: &http.Transport{DisableCompression: true, ExpectContinueTimeout: time.Second},
		// Cancelled requests are part of some scenarios.
		ErrorHandler: func(w http.ResponseWriter, _ *http.Request, _ error) { w.WriteHeader(http.StatusBadGateway) },
	}}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		p.mu.Lock()
		p.requests = append(p.requests, r.Method+" "+r.URL.Path+"?"+r.URL.RawQuery)
		hook := p.hook
		p.mu.Unlock()
		if hook == nil || !hook(w, r) {
			p.forward.ServeHTTP(w, r)
		}
	}))
	t.Cleanup(server.Close)
	p.url = server.URL
	return p
}

func (p *proxy) setHook(hook func(http.ResponseWriter, *http.Request) bool) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.hook = hook
}

// take returns the requests since the last call.
func (p *proxy) take() []string {
	p.mu.Lock()
	defer p.mu.Unlock()
	requests := p.requests
	p.requests = nil
	return requests
}

func writes(requests []string) []string {
	return slices.DeleteFunc(slices.Clone(requests), func(r string) bool {
		return strings.HasPrefix(r, "GET ") || strings.HasPrefix(r, "HEAD ")
	})
}

// Running the publisher.

type outcome struct {
	code   int
	stdout string
	stderr string
}

func (r outcome) all() string { return r.stdout + r.stderr }

func (r outcome) String() string {
	return fmt.Sprintf("exit %d\nstdout:\n%s\nstderr:\n%s", r.code, r.stdout, r.stderr)
}

type process struct {
	t              *testing.T
	cmd            *exec.Cmd
	stdout, stderr bytes.Buffer
	done           chan error
}

// keys is the environment of static credentials with the given secret.
func keys(secret string) []string {
	return []string{"AWS_ACCESS_KEY_ID=" + accessKey, "AWS_SECRET_ACCESS_KEY=" + secret}
}

// start runs the publisher with nothing of the caller's environment, so that no
// real credentials, profile or endpoint can be used.
func (e *s3env) start(t *testing.T, credentials []string, args ...string) *process {
	t.Helper()
	home := t.TempDir()
	empty := filepath.Join(home, "empty")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	env := []string{
		"HOME=" + home, "AWS_CONFIG_FILE=" + empty, "AWS_SHARED_CREDENTIALS_FILE=" + empty,
		"AWS_EC2_METADATA_DISABLED=true",
		"HTTP_PROXY=http://127.0.0.1:1", "HTTPS_PROXY=http://127.0.0.1:1", "NO_PROXY=127.0.0.1",
		"http_proxy=http://127.0.0.1:1", "https_proxy=http://127.0.0.1:1", "no_proxy=127.0.0.1",
	}
	env = append(env, credentials...)
	p := &process{t: t, cmd: exec.Command(e.publisher, args...), done: make(chan error, 1)}
	p.cmd.Env, p.cmd.Dir = env, home
	p.cmd.Stdout, p.cmd.Stderr = &p.stdout, &p.stderr
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	go func() { p.done <- p.cmd.Wait() }()
	return p
}

// wait returns the result and checks that no secret was printed.
func (p *process) wait(limit time.Duration) outcome {
	p.t.Helper()
	var err error
	select {
	case err = <-p.done:
	case <-time.After(limit):
		p.cmd.Process.Kill()
		<-p.done
		p.t.Errorf("the publisher did not finish in %v\n%s%s", limit, &p.stdout, &p.stderr)
	}
	var exit *exec.ExitError
	if err != nil && !errors.As(err, &exit) {
		p.t.Error(err)
	}
	r := outcome{p.cmd.ProcessState.ExitCode(), p.stdout.String(), p.stderr.String()}
	for _, secret := range []string{secretKey, sessionToken, secretMarker, privateText, "X-Amz-Signature", "AWS4-HMAC-SHA256"} {
		if strings.Contains(r.all(), secret) {
			p.t.Errorf("the output contains %q\n%s", secret, r)
		}
	}
	return r
}

// target is a site, or a hand-made inventory, published to one bucket.
type target struct {
	e        *s3env
	bucket   string
	endpoint string
	source   []string // --site, or --inventory and --media-root
	extra    []string
}

func (e *s3env) target(b *bucket, endpoint string, source ...string) target {
	return target{e: e, bucket: b.name, endpoint: endpoint, source: source}
}

func (g target) args(command string) []string {
	return slices.Concat([]string{command}, g.source, []string{"--bucket", g.bucket, "--endpoint", g.endpoint,
		"--path-style", "--region", "us-east-1"}, g.extra)
}

func (g target) start(t *testing.T, command string) *process {
	t.Helper()
	return g.e.start(t, keys(secretKey), g.args(command)...)
}

// expect runs a command and requires its exit code and the given texts.
func (g target) expect(t *testing.T, command string, code int, texts ...string) outcome {
	t.Helper()
	r := g.start(t, command).wait(90 * time.Second)
	r.require(t, code, texts...)
	return r
}

func (r outcome) require(t *testing.T, code int, texts ...string) {
	t.Helper()
	if r.code != code {
		t.Fatalf("want exit %d, got %s", code, r)
	}
	for _, text := range texts {
		if !strings.Contains(r.all(), text) {
			t.Errorf("the output does not mention %q: %s", text, r)
		}
	}
}

// Sites.

type testSite struct {
	t   *testing.T
	dir string // of the example site
}

// copyExample copies the module and one of its example sites.
func copyExample(t *testing.T, example string) *testSite {
	t.Helper()
	root := t.TempDir()
	for _, name := range []string{"go.mod", "go.sum", "hugo.toml", "layouts", "i18n", "cmd", "internal", example} {
		from := filepath.Join("..", name)
		err := filepath.WalkDir(from, func(file string, d fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(from, file)
			to := filepath.Join(root, name, rel)
			if d.IsDir() {
				if name == example && rel == "build" {
					return filepath.SkipDir
				}
				return os.MkdirAll(to, 0o755)
			}
			body, err := os.ReadFile(file)
			if err != nil {
				return err
			}
			return os.WriteFile(to, body, 0o644)
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return &testSite{t, filepath.Join(root, example)}
}

func (s *testSite) path(name string) string { return filepath.Join(s.dir, filepath.FromSlash(name)) }

func (s *testSite) read(name string) []byte {
	s.t.Helper()
	b, err := os.ReadFile(s.path(name))
	if err != nil {
		s.t.Fatal(err)
	}
	return b
}

func (s *testSite) write(name string, body []byte) {
	s.t.Helper()
	writeFile(s.t, s.path(name), body)
}

func writeFile(t *testing.T, name string, body []byte) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(name, body, 0o644); err != nil {
		t.Fatal(err)
	}
}

func (s *testSite) replace(name, old, new string) {
	s.t.Helper()
	body := string(s.read(name))
	if n := strings.Count(body, old); n != 1 {
		s.t.Fatalf("%s contains %q %d times, want once", name, old, n)
	}
	s.write(name, []byte(strings.Replace(body, old, new, 1)))
}

// build runs the real build helper with the pinned Hugo.
func (s *testSite) build(e *s3env, flags ...string) {
	s.t.Helper()
	hugo, err := filepath.Abs("../.tools/bin/hugo")
	if err != nil {
		s.t.Fatal(err)
	}
	cmd := exec.Command(e.helper, append([]string{"build", "--site", s.dir, "--hugo", hugo}, flags...)...)
	if out, err := cmd.CombinedOutput(); err != nil {
		s.t.Fatalf("podcasts build: %v\n%s", err, out)
	}
}

func (s *testSite) inventory() inventory.Inventory {
	s.t.Helper()
	var inv inventory.Inventory
	if err := json.Unmarshal(s.read("build/podcasts/production/inventory.json"), &inv); err != nil {
		s.t.Fatal(err)
	}
	return inv
}

// remote returns the records in s3 mode, by object key.
func (s *testSite) remote() map[string]inventory.Asset {
	s.t.Helper()
	remote := map[string]inventory.Asset{}
	for _, a := range s.inventory().Assets {
		if a.Mode == inventory.S3 {
			remote[a.Destination] = a
		}
	}
	return remote
}

// generated is an inventory written by the test, with files of any size.
type generated struct {
	inventory, root string
}

func makeInventory(t *testing.T, files map[string][]byte) generated {
	t.Helper()
	dir := t.TempDir()
	g := generated{filepath.Join(dir, "inventory.json"), filepath.Join(dir, "media")}
	inv := inventory.Inventory{Schema: inventory.Schema, Version: inventory.Version, Profile: "production", DigestAlgorithm: "sha256"}
	for _, key := range slices.Sorted(func(yield func(string) bool) {
		for key := range files {
			if !yield(key) {
				return
			}
		}
	}) {
		writeFile(t, filepath.Join(g.root, filepath.FromSlash(key)), files[key])
		address := media.PublicURL("https://media.example.org/", key)
		inv.Assets = append(inv.Assets, inventory.Asset{
			Ref: "episode/test/" + key, Kind: media.Audio, Mode: inventory.S3, Source: key, Destination: key,
			PublicURL: address, EffectiveURL: address, MIMEType: "audio/mpeg",
			Size: int64(len(files[key])), Digest: digest(files[key]), UsedBy: []string{"episode/test/" + path.Base(key)},
		})
	}
	b, err := json.Marshal(inv)
	if err != nil {
		t.Fatal(err)
	}
	writeFile(t, g.inventory, b)
	return g
}

func (g generated) source() []string {
	return []string{"--inventory", g.inventory, "--media-root", g.root}
}

func digest(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

func randomBytes(seed string, size int) []byte {
	b := make([]byte, size)
	mathrand.NewChaCha8(sha256.Sum256([]byte(seed))).Read(b)
	return b
}

// closedPort returns a loopback address where nothing listens.
func closedPort(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	return "http://" + l.Addr().String()
}
