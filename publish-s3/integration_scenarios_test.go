//go:build unix

package main

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	awshttp "github.com/aws/aws-sdk-go-v2/aws/transport/http"
	"github.com/aws/aws-sdk-go-v2/service/s3"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

const (
	mib        = 1 << 20
	pilotPage  = "content/en/@example-show/episodes/getting-started.md"
	dawnPage   = "content/en/field-notes/episodes/dawn.md"
	sharedFile = "data/podcasts/assets.yaml"
)

// TestS3 runs every scenario against one container, each in its own bucket.
func TestS3(t *testing.T) {
	if os.Getenv("PUBLISH_S3_TEST") != "1" {
		t.Skip("set PUBLISH_S3_TEST=1 to test against a real S3 server in Docker")
	}
	e := newS3Env(t)
	for name, scenario := range map[string]func(*testing.T, *s3env){
		"mixed site, local default":    func(t *testing.T, e *s3env) { testMixed(t, e, false) },
		"mixed site, s3 default":       func(t *testing.T, e *s3env) { testMixed(t, e, true) },
		"local-only site":              testLocalOnly,
		"preview and changed source":   testInvalidAndStale,
		"pre-existing objects":         testExisting,
		"previous example":             testPreviousExample,
		"race of different publishers": testRace,
		"identical publishers":         testIdentical,
		"multipart":                    testMultipart,
		"memory":                       testMemory,
		"lost responses":               testLostResponse,
		"edit during the transfer":     testEditDuringTransfer,
		"interrupted":                  testInterrupted,
		"unreachable server":           testUnreachable,
		"wrong secret":                 testWrongSecret,
		"restricted credentials":       testRestricted,
		"missing bucket":               testMissingBucket,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			scenario(t, e)
		})
	}
}

// mixedSite changes a copy of the example so that it covers both overrides, a
// shared asset, a legacy URL and names with special characters.
func mixedSite(t *testing.T, e *s3env, s3Default bool) *testSite {
	t.Helper()
	s := copyExample(t, "exampleSite")
	// The fixtures repeat each other; absence by digest needs distinct files.
	err := filepath.WalkDir(s.path("media"), func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !slices.Contains([]string{".mp3", ".png", ".srt"}, filepath.Ext(name)) {
			return err
		}
		body, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(s.dir, name)
		// In a transcript the name joins the last cue: after a blank line it
		// would be a cue without timing.
		if filepath.Ext(name) != ".srt" {
			body = append(body, '\n')
		}
		return os.WriteFile(name, append(body, filepath.ToSlash(rel)+"\n"...), 0o644)
	})
	if err != nil {
		t.Fatal(err)
	}
	s.replace(pilotPage, "language: en\n", "language: en\n      mode: s3\n")
	s.replace(sharedFile, "source: images/bonus-cover.png", "source: images/bonus-cover.png\n  mode: s3")
	if s3Default {
		s.replace("hugo.toml", `mode = "local"`, `mode = "s3"`)
		s.replace(dawnPage, "audio: field-notes/dawn.mp3", "audio: {source: field-notes/dawn.mp3, mode: local}")
	}
	episode := func(id, audio string) {
		s.write("content/en/field-notes/episodes/"+id+".md", []byte("---\ntitle: "+id+
			"\ntype: podcast-episode\ndate: 2024-06-01T00:00:00Z\npodcast:\n  id: "+id+"\n  guid: {value: \"urn:test:"+id+
			"\", isPermaLink: false}\n  audio: "+audio+"\n---\n"))
	}
	for id, name := range map[string]string{
		"odd-plus": "odd/a b+c.mp3", "odd-percent": "odd/100%20 sure.mp3", "odd-hash": "odd/#1.mp3",
		"odd-question": "odd/who?.mp3", "odd-unicode": "odd/Ünïcode — тест.mp3",
	} {
		s.write("media/"+name, []byte("audio "+name))
		episode(id, `{source: "`+name+`", mode: s3}`)
	}
	versioned := []byte("a file with a versioned name")
	s.write("media/odd/versioned.mp3", versioned)
	episode("versioned", `{source: odd/versioned.mp3, destination: "v/show-`+digest(versioned)[:8]+`.mp3", mode: s3}`)
	s.build(e)
	return s
}

func testMixed(t *testing.T, e *s3env, s3Default bool) {
	s := mixedSite(t, e, s3Default)
	remote := s.remote()
	refs := map[string]inventory.Asset{}
	for _, a := range s.inventory().Assets {
		refs[a.Ref] = a
	}
	for ref, mode := range map[string]string{
		"episode/example-show/pilot/audio": "s3", "episode/example-show/pilot/transcript/en.srt": "s3",
		"shared/bonus-cover": "s3", "episode/field-notes/dawn/audio": "local", "episode/field-notes/dusk/audio": map[bool]string{false: "local", true: "s3"}[s3Default],
	} {
		if refs[ref].Mode != mode {
			t.Fatalf("%s has mode %q, want %q", ref, refs[ref].Mode, mode)
		}
	}
	if refs["episode/example-show/pilot/audio"].LegacyURL == "" {
		t.Fatal("the pilot has no legacy URL")
	}
	for _, key := range []string{"shows/sample/Part 1+2-v2.mp3", "shows/odd/a b+c.mp3", "shows/odd/100%20 sure.mp3",
		"shows/odd/#1.mp3", "shows/odd/who?.mp3", "shows/odd/Ünïcode — тест.mp3"} {
		if _, ok := remote[key]; !ok {
			t.Fatalf("the inventory has no s3 destination %q", key)
		}
	}

	b := e.newBucket(t)
	b.put("unrelated/keep.txt", []byte("not ours"), "text/plain", "", nil)
	unrelated := b.get("unrelated/keep.txt")
	p := e.newProxy(t)
	g := e.target(b, p.url, "--site", s.dir)

	g.expect(t, "compare", 3)
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("compare wrote: %q", w)
	}
	if keys := b.keys(); !slices.Equal(keys, []string{"unrelated/keep.txt"}) {
		t.Fatalf("after compare the bucket has %q", keys)
	}

	g.expect(t, "upload", 0)
	p.take()
	want := slices.Sorted(maps.Keys(remote))
	want = append(want, writeCheckKey, "unrelated/keep.txt")
	slices.Sort(want)
	keys := b.keys()
	if !slices.Equal(keys, want) {
		t.Fatalf("keys in the bucket:\n%q\nwant:\n%q", keys, want)
	}

	uploaded := map[string]object{}
	presign := s3.NewPresignClient(e.client)
	for _, key := range keys {
		o := b.get(key)
		uploaded[key] = o
		a, ok := remote[key]
		if !ok {
			continue
		}
		source := s.read("media/" + a.Source)
		if !bytes.Equal(o.body, source) || digest(o.body) != a.Digest {
			t.Errorf("%q does not have the bytes of %s", key, a.Source)
		}
		cache := stableCache
		if strings.HasPrefix(key, "shows/v/") {
			cache = foreverCache
		}
		if o.contentType != a.MIMEType || o.cacheControl != cache || o.metadata[digestName] != a.Digest ||
			o.encoding != "" || o.disposition != "" {
			t.Errorf("%q: type %q, cache %q, metadata %v, encoding %q, disposition %q", key,
				o.contentType, o.cacheControl, o.metadata, o.encoding, o.disposition)
		}

		head, err := presign.PresignHeadObject(context.Background(), &s3.HeadObjectInput{Bucket: &b.name, Key: &key})
		if err != nil {
			t.Fatal(err)
		}
		response, _ := fetch(t, head.Method, head.URL, "")
		if response.StatusCode != http.StatusOK || response.ContentLength != a.Size || response.Header.Get("Content-Type") != a.MIMEType {
			t.Errorf("HEAD %q: %d, length %d, type %q", key, response.StatusCode, response.ContentLength, response.Header.Get("Content-Type"))
		}
		get, err := presign.PresignGetObject(context.Background(), &s3.GetObjectInput{Bucket: &b.name, Key: &key})
		if err != nil {
			t.Fatal(err)
		}
		response, body := fetch(t, get.Method, get.URL, "bytes=2-9")
		if response.StatusCode != http.StatusPartialContent || !bytes.Equal(body, source[2:10]) {
			t.Errorf("range of %q: %d %q", key, response.StatusCode, body)
		}
	}

	// Whatever is not selected for S3 stays absent, also under another name.
	selected := map[string]bool{}
	for _, a := range remote {
		selected[a.Digest] = true
	}
	stored := map[string]string{}
	for key, o := range uploaded {
		stored[digest(o.body)] = key
	}
	private := 0
	err := filepath.WalkDir(s.path("media"), func(name string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		body, err := os.ReadFile(name)
		if err != nil {
			return err
		}
		if strings.Contains(name, "/private/") {
			private++
			if selected[digest(body)] {
				t.Errorf("%s is selected for upload", name)
			}
		}
		if key, ok := stored[digest(body)]; ok && !selected[digest(body)] {
			t.Errorf("%s was uploaded as %q", name, key)
		}
		return nil
	})
	if err != nil || private != 4 {
		t.Errorf("looked at %d private files, want 4: %v", private, err)
	}
	for _, a := range refs {
		if _, shared := remote[a.Destination]; a.Mode == inventory.Local && !shared && slices.Contains(keys, a.Destination) {
			t.Errorf("local destination %q is in the bucket", a.Destination)
		}
	}

	// A second run writes nothing. The pause makes a rewrite visible in the time.
	time.Sleep(1100 * time.Millisecond)
	g.expect(t, "upload", 0)
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("the second upload wrote: %q", w)
	}
	g.expect(t, "compare", 0)
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("compare wrote: %q", w)
	}
	if after := b.keys(); !slices.Equal(after, keys) {
		t.Errorf("keys changed: %q", after)
	}
	for key, o := range uploaded {
		if now := b.get(key); now.stamp != o.stamp || now.etag != o.etag {
			t.Errorf("%q was rewritten", key)
		}
	}
	if now := b.get("unrelated/keep.txt"); now.stamp != unrelated.stamp || string(now.body) != "not ours" {
		t.Error("the unrelated object changed")
	}
}

func fetch(t *testing.T, method, address, byteRange string) (*http.Response, []byte) {
	t.Helper()
	r, err := http.NewRequest(method, address, nil)
	if err != nil {
		t.Fatal(err)
	}
	if byteRange != "" {
		r.Header.Set("Range", byteRange)
	}
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, body
}

func testLocalOnly(t *testing.T, e *s3env) {
	s := copyExample(t, "exampleLocalSite")
	s.build(e)
	if n := len(s.remote()); n != 0 {
		t.Fatalf("the local example selects %d objects", n)
	}
	// Neither media nor S3 settings are needed.
	if err := os.RemoveAll(s.path("media")); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"compare", "upload"} {
		e.start(t, nil, command, "--site", s.dir).wait(30*time.Second).require(t, 0)
	}
}

func testInvalidAndStale(t *testing.T, e *s3env) {
	s := copyExample(t, "exampleSite")
	s.build(e)
	s.build(e, "--preview")
	b := e.newBucket(t)
	p := e.newProxy(t)
	preview := e.target(b, p.url, "--site", s.dir, "--inventory", s.path("build/podcasts/preview/inventory.json"))
	for _, command := range []string{"compare", "upload"} {
		preview.expect(t, command, 1, "preview")
	}
	if requests := p.take(); len(requests) > 0 || len(b.keys()) > 0 {
		t.Errorf("a preview inventory led to requests %q", requests)
	}

	g := e.target(b, p.url, "--site", s.dir)
	g.expect(t, "upload", 0)
	p.take()
	keys := b.keys()

	name := s.path("media/example-show/pilot.mp3")
	info, err := os.Stat(name)
	if err != nil {
		t.Fatal(err)
	}
	body := s.read("media/example-show/pilot.mp3")
	body[len(body)-1] ^= 1
	s.write("media/example-show/pilot.mp3", body)
	if err := os.Chtimes(name, info.ModTime(), info.ModTime()); err != nil {
		t.Fatal(err)
	}
	for _, command := range []string{"compare", "upload"} {
		g.expect(t, command, 1, "pilot.mp3")
	}
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("a changed source led to writes %q", w)
	}
	if after := b.keys(); !slices.Equal(after, keys) {
		t.Errorf("keys changed: %q", after)
	}
}

func testExisting(t *testing.T, e *s3env) {
	s := copyExample(t, "exampleSite")
	s.replace(pilotPage, "language: en\n", "language: en\n      mode: s3\n")
	s.build(e)
	remote := s.remote()
	source := func(key string) []byte { return s.read("media/" + remote[key].Source) }
	meta := func(digest string) map[string]string { return map[string]string{digestName: digest} }
	const (
		bytesKey = "shows/sample/Part 1+2-v2.mp3"
		bareKey  = "shows/example-show/pilot.mp3"
		cacheKey = "shows/example-show/outtakes.mp3"
		typeKey  = "shows/example-show/trailer.mp3"
	)
	b := e.newBucket(t)
	other := source(bytesKey)
	other[0] ^= 1
	b.put(bytesKey, other, "audio/mpeg", stableCache, meta(digest(other)))
	b.put(bareKey, source(bareKey), "audio/mpeg", stableCache, nil)
	b.put(cacheKey, source(cacheKey), "audio/mpeg", "no-cache", meta(remote[cacheKey].Digest))
	// Whatever another writer put into the headers and metadata stays private.
	if _, err := e.client.PutObject(context.Background(), &s3.PutObjectInput{
		Bucket: &b.name, Key: new(typeKey), Body: bytes.NewReader(append(source(typeKey), 0)),
		ContentType: new("text/" + privateText), CacheControl: new("ext=" + privateText),
		ContentEncoding: new(privateText), ContentDisposition: new("attachment; filename=" + privateText),
		Metadata: map[string]string{digestName: privateText, privateText: privateText},
	}); err != nil {
		t.Fatalf("PutObject %q: %v", typeKey, err)
	}
	if len(remote) <= 4 {
		t.Fatalf("want a fifth, absent object; the site has %d", len(remote))
	}
	before := b.objects()
	// The server keeps the markers, so the publisher gets to see them.
	marked := before[typeKey]
	for _, value := range []string{marked.contentType, marked.cacheControl, marked.encoding, marked.disposition,
		marked.metadata[digestName], marked.metadata[strings.ToLower(privateText)]} {
		if !strings.Contains(value, privateText) {
			t.Fatalf("the server did not keep a marker: %q, metadata %v", value, marked.metadata)
		}
	}

	p := e.newProxy(t)
	g := e.target(b, p.url, "--site", s.dir)
	time.Sleep(1100 * time.Millisecond)
	for _, command := range []string{"compare", "upload"} {
		r := g.expect(t, command, 1, bytesKey, bareKey, cacheKey, typeKey,
			"its size is not ", "it has no podcasts-sha256 metadata", "its podcasts-sha256 is not ",
			`its Content-Type is not "audio/mpeg"`, "its Cache-Control is not ",
			"it has a Content-Encoding, but none is expected", "it has a Content-Disposition, but none is expected")
		// Metadata names arrive in lower case, which wait does not look for.
		if strings.Contains(strings.ToLower(r.all()), strings.ToLower(privateText)) {
			t.Errorf("the output repeats what the server said: %s", r)
		}
	}
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("writes despite conflicts: %q", w)
	}
	if keys := b.keys(); !slices.Equal(keys, slices.Sorted(maps.Keys(before))) {
		t.Errorf("keys changed: %q", keys)
	}
	b.expectKept(before)
}

// testPreviousExample publishes the example over the bucket of its previous
// version, whose audio of parts one and two was the start of today's file.
func testPreviousExample(t *testing.T, e *s3env) {
	const (
		oldKey    = "shows/sample/Part 1+2.mp3"
		oldSize   = 4123
		oldDigest = "2fe03dbb21c89121652025498dc0d2dc6d7ddc8422029f19110d20d1aa5a0b8f"
	)
	s := copyExample(t, "exampleSite")
	s.build(e)
	remote := s.remote()
	var added inventory.Asset
	for _, a := range remote {
		if a.Ref == "episode/example-show/mixing/audio" {
			added = a
		}
	}
	newKey := added.Destination
	if newKey == "" {
		t.Fatal("the audio of parts one and two is not an s3 file")
	}
	old := s.read("media/" + added.Source)[:oldSize]
	if digest(old) != oldDigest {
		t.Fatalf("the first %d bytes of %s are not the previous audio", oldSize, added.Source)
	}
	b := e.newBucket(t)
	b.put(oldKey, old, added.MIMEType, stableCache, map[string]string{digestName: oldDigest})
	for key, a := range remote {
		if key != newKey {
			b.put(key, s.read("media/"+a.Source), a.MIMEType, stableCache, map[string]string{digestName: a.Digest})
		}
	}
	before := b.objects()

	p := e.newProxy(t)
	g := e.target(b, p.url, "--site", s.dir)
	// The pause makes a rewrite visible in the time.
	time.Sleep(1100 * time.Millisecond)
	r := g.expect(t, "compare", 3, `upload "`+newKey+`"`, "to upload: 1. ")
	if strings.Contains(r.all(), "conflict") {
		t.Errorf("compare reports a conflict: %s", r)
	}
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("compare wrote: %q", w)
	}

	g.expect(t, "upload", 0, `uploaded "`+newKey+`"`)
	for _, w := range writes(p.take()) {
		if !strings.Contains(w, "/"+newKey+"?") && !strings.Contains(w, "/"+writeCheckKey+"?") {
			t.Errorf("upload wrote another object: %q", w)
		}
	}
	want := slices.Sorted(maps.Keys(before))
	want = append(want, writeCheckKey, newKey)
	slices.Sort(want)
	if keys := b.keys(); !slices.Equal(keys, want) {
		t.Errorf("keys in the bucket:\n%q\nwant:\n%q", keys, want)
	}
	if digest(b.get(newKey).body) != added.Digest {
		t.Errorf("%q does not have the bytes of %s", newKey, added.Source)
	}
	b.expectKept(before)
}

// meet holds the matching requests until two of them have arrived, so that both
// publishers have seen the key as absent before either of them creates it.
func meet(match func(*http.Request) bool) func(http.ResponseWriter, *http.Request) bool {
	var mu sync.Mutex
	arrived := map[string]int{}
	gates := map[string]chan struct{}{}
	return func(_ http.ResponseWriter, r *http.Request) bool {
		if !match(r) {
			return false
		}
		mu.Lock()
		gate := gates[r.URL.Path]
		if gate == nil {
			gate = make(chan struct{})
			gates[r.URL.Path] = gate
		}
		arrived[r.URL.Path]++
		if arrived[r.URL.Path] == 2 {
			close(gate)
		}
		mu.Unlock()
		select {
		case <-gate:
		case <-time.After(20 * time.Second):
		}
		return false
	}
}

// creation matches the request which makes an object appear.
func creation(r *http.Request) bool {
	q := r.URL.Query()
	return strings.HasSuffix(r.URL.Path, ".mp3") &&
		(r.Method == http.MethodPut && !q.Has("partNumber") || r.Method == http.MethodPost && q.Has("uploadId"))
}

func testRace(t *testing.T, e *s3env) {
	for name, size := range map[string]int{"small": 4 << 10, "multipart": 11 * mib} {
		t.Run(name, func(t *testing.T) {
			b := e.newBucket(t)
			p := e.newProxy(t)
			p.setHook(meet(creation))
			for round := range 10 {
				key := "race/" + name + "-" + string(rune('a'+round)) + ".mp3"
				var bodies [2][]byte
				var targets [2]target
				for i := range bodies {
					bodies[i] = randomBytes(key+string(rune('0'+i)), size)
					targets[i] = e.target(b, p.url, makeInventory(t, map[string][]byte{key: bodies[i]}).source()...)
					targets[i].extra = []string{"--part-size", "5"}
				}
				processes := [2]*process{targets[0].start(t, "upload"), targets[1].start(t, "upload")}
				results := [2]outcome{processes[0].wait(90 * time.Second), processes[1].wait(90 * time.Second)}
				winner := 0
				if results[1].code == 0 {
					winner = 1
				}
				if results[winner].code != 0 || results[1-winner].code != 1 {
					t.Fatalf("%s: want one winner\n%s\n%s", key, results[0], results[1])
				}
				if loser := strings.ToLower(results[1-winner].all()); !strings.Contains(loser, "conflict") || !strings.Contains(loser, key) {
					t.Errorf("%s: the loser does not report a conflict: %s", key, results[1-winner])
				}
				if o := b.get(key); !bytes.Equal(o.body, bodies[winner]) || o.metadata[digestName] != digest(bodies[winner]) {
					t.Errorf("%s does not hold the bytes of the winner", key)
				}
				b.remove(key)
			}
			if uploads := b.uploads(); len(uploads) > 0 {
				t.Errorf("unfinished uploads: %q", uploads)
			}
		})
	}
}

func testIdentical(t *testing.T, e *s3env) {
	for name, size := range map[string]int{"small": 4 << 10, "multipart": 11 * mib} {
		t.Run(name, func(t *testing.T) {
			b := e.newBucket(t)
			p := e.newProxy(t)
			p.setHook(meet(creation))
			key := "same/" + name + ".mp3"
			body := randomBytes(key, size)
			g := e.target(b, p.url, makeInventory(t, map[string][]byte{key: body}).source()...)
			g.extra = []string{"--part-size", "5"}
			first, second := g.start(t, "upload"), g.start(t, "upload")
			first.wait(90*time.Second).require(t, 0)
			second.wait(90*time.Second).require(t, 0)
			if !bytes.Equal(b.get(key).body, body) {
				t.Error("wrong bytes")
			}
			if uploads := b.uploads(); len(uploads) > 0 {
				t.Errorf("unfinished uploads: %q", uploads)
			}
		})
	}
}

// bigPublication is a multipart publication of one generated file of five parts.
func bigPublication(t *testing.T, e *s3env, endpoint, key string) (*bucket, target, generated, []byte) {
	t.Helper()
	b := e.newBucket(t)
	body := randomBytes(key, 23*mib)
	source := makeInventory(t, map[string][]byte{key: body})
	g := e.target(b, endpoint, source.source()...)
	g.extra = []string{"--part-size", "5"}
	return b, g, source, body
}

func checkStored(t *testing.T, b *bucket, key string, body []byte) {
	t.Helper()
	o := b.get(key)
	if !bytes.Equal(o.body, body) || digest(o.body) != digest(body) {
		t.Errorf("%q has other bytes", key)
	}
	if o.contentType != "audio/mpeg" || o.cacheControl != stableCache || o.metadata[digestName] != digest(body) {
		t.Errorf("%q: type %q, cache %q, metadata %v", key, o.contentType, o.cacheControl, o.metadata)
	}
}

func testMultipart(t *testing.T, e *s3env) {
	const key = "big/episode.mp3"
	p := e.newProxy(t)
	b, g, _, body := bigPublication(t, e, p.url, key)
	other, err := e.client.CreateMultipartUpload(context.Background(), &s3.CreateMultipartUploadInput{Bucket: &b.name, Key: new(key)})
	if err != nil {
		t.Fatal(err)
	}
	foreign := []string{key + " " + *other.UploadId}
	g.expect(t, "upload", 0)
	parts := 0
	for _, r := range p.take() {
		if strings.Contains(r, "/"+key+"?") && strings.Contains(r, "partNumber=") {
			parts++
		}
	}
	if parts != 5 {
		t.Errorf("sent %d parts, want 5", parts)
	}
	checkStored(t, b, key, body)
	if uploads := b.uploads(); !slices.Equal(uploads, foreign) {
		t.Errorf("unfinished uploads %q, want only the foreign one %q", uploads, foreign)
	}
	g.expect(t, "upload", 0)
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("the rerun wrote: %q", w)
	}
}

// testMemory publishes a file that is much larger than the memory the publisher
// may use: one part of 16 MiB on top of what the program needs anyway.
func testMemory(t *testing.T, e *s3env) {
	if runtime.GOOS != "linux" {
		t.Skip("reads the peak memory from /proc")
	}
	const key, limit = "big/long.mp3", 80 * mib
	b := e.newBucket(t)
	body := randomBytes(key, 160*mib)
	process := e.target(b, e.endpoint, makeInventory(t, map[string][]byte{key: body}).source()...).start(t, "upload")
	// The resource usage that Wait returns also counts this test process, from
	// which the publisher was forked. So watch the peak of the new program.
	peak := make(chan int64)
	go func() {
		var last int64
		for {
			status, err := os.ReadFile(fmt.Sprintf("/proc/%d/status", process.cmd.Process.Pid))
			_, after, found := strings.Cut(string(status), "VmHWM:")
			if err != nil || !found { // it has exited
				peak <- last
				return
			}
			var kib int64
			if _, err := fmt.Sscan(after, &kib); err == nil && strings.Contains(string(status), "publish-s3") {
				last = kib * 1024
			}
			time.Sleep(2 * time.Millisecond)
		}
	}()
	process.wait(90*time.Second).require(t, 0)
	got := <-peak
	t.Logf("peak memory %d MiB for a file of %d MiB", got/mib, len(body)/mib)
	if got == 0 || got > limit {
		t.Errorf("peak memory is %d MiB, want at most %d", got/mib, limit/mib)
	}
	checkStored(t, b, key, body)
}

// testLostResponse lets the server create the object and drops its answer.
func testLostResponse(t *testing.T, e *s3env) {
	for name, size := range map[string]int{"small": 4 << 10, "multipart": 11 * mib} {
		t.Run(name, func(t *testing.T) {
			p := e.newProxy(t)
			b := e.newBucket(t)
			key := "lost/" + name + ".mp3"
			body := randomBytes(key, size)
			var once sync.Once
			p.setHook(func(_ http.ResponseWriter, r *http.Request) bool {
				lost := false
				if creation(r) {
					once.Do(func() { lost = true })
				}
				if lost {
					p.forward.ServeHTTP(httptest.NewRecorder(), r)
					panic(http.ErrAbortHandler)
				}
				return false
			})
			g := e.target(b, p.url, makeInventory(t, map[string][]byte{key: body}).source()...)
			g.extra = []string{"--part-size", "5"}
			g.expect(t, "upload", 0, key)
			checkStored(t, b, key, body)
			if uploads := b.uploads(); len(uploads) > 0 {
				t.Errorf("unfinished uploads: %q", uploads)
			}
		})
	}
}

func testEditDuringTransfer(t *testing.T, e *s3env) {
	const key = "big/edited.mp3"
	p := e.newProxy(t)
	b, g, source, body := bigPublication(t, e, p.url, key)
	var once sync.Once
	p.setHook(func(_ http.ResponseWriter, r *http.Request) bool {
		if strings.HasSuffix(r.URL.Path, key) && r.URL.Query().Get("partNumber") == "1" {
			once.Do(func() {
				changed := bytes.Clone(body)
				changed[len(changed)-1] ^= 1
				if err := os.WriteFile(filepath.Join(source.root, filepath.FromSlash(key)), changed, 0o644); err != nil {
					t.Error(err)
				}
			})
		}
		return false
	})
	g.expect(t, "upload", 1, key)
	if keys := b.keys(); slices.Contains(keys, key) {
		t.Errorf("a changed file was published: %q", keys)
	}
	if uploads := b.uploads(); len(uploads) > 0 {
		t.Errorf("unfinished uploads: %q", uploads)
	}
}

func testInterrupted(t *testing.T, e *s3env) {
	const key = "big/interrupted.mp3"
	p := e.newProxy(t)
	b, g, _, body := bigPublication(t, e, p.url, key)
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	p.setHook(func(_ http.ResponseWriter, r *http.Request) bool {
		if !strings.HasSuffix(r.URL.Path, key) || r.URL.Query().Get("partNumber") != "3" {
			return false
		}
		once.Do(func() { close(reached) })
		<-release
		panic(http.ErrAbortHandler)
	})
	// Registered after the proxy, so it runs before the server is closed.
	releaseOnce := sync.OnceFunc(func() { close(release) })
	t.Cleanup(releaseOnce)
	process := g.start(t, "upload")
	select {
	case <-reached:
	case <-time.After(60 * time.Second):
		process.cmd.Process.Kill()
		t.Fatalf("the third part was never sent: %s", process.wait(10*time.Second))
	}
	if uploads := b.uploads(); len(uploads) != 1 {
		t.Errorf("during the transfer: unfinished uploads %q, want one", uploads)
	}
	if err := process.cmd.Process.Signal(syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	process.wait(40*time.Second).require(t, 1, key)
	if keys := b.keys(); slices.Contains(keys, key) {
		t.Errorf("an interrupted upload left an object: %q", keys)
	}
	if uploads := b.uploads(); len(uploads) > 0 {
		t.Errorf("unfinished uploads after the interruption: %q", uploads)
	}
	p.setHook(nil)
	releaseOnce()
	g.expect(t, "upload", 0)
	checkStored(t, b, key, body)
}

func testUnreachable(t *testing.T, e *s3env) {
	files := map[string][]byte{"down/a.mp3": []byte("first"), "down/b.mp3": []byte("second")}
	source := makeInventory(t, files).source()
	b := e.newBucket(t)
	start := time.Now()
	// The server refuses session tokens, so one is used where nothing verifies
	// it, to check that it is not printed.
	token := append(keys(secretKey), "AWS_SESSION_TOKEN="+sessionToken)
	r := e.start(t, token, e.target(b, closedPort(t), source...).args("upload")...).wait(time.Minute)
	r.require(t, 1)
	if !strings.Contains(r.stderr, "refused") {
		t.Errorf("the message does not say that the connection was refused: %s", r)
	}
	// The server disappears after the first object.
	p := e.newProxy(t)
	var mu sync.Mutex
	down := false
	p.setHook(func(w http.ResponseWriter, request *http.Request) bool {
		mu.Lock()
		defer mu.Unlock()
		if down {
			panic(http.ErrAbortHandler)
		}
		if request.Method == http.MethodPut && strings.HasSuffix(request.URL.Path, "down/a.mp3") {
			p.forward.ServeHTTP(w, request)
			down = true
			return true
		}
		return false
	})
	e.target(b, p.url, source...).expect(t, "upload", 1, "down/a.mp3", "down/b.mp3")
	if time.Since(start) > time.Minute {
		t.Errorf("giving up took %v", time.Since(start))
	}
	if keys := b.keys(); slices.Contains(keys, "down/b.mp3") {
		t.Errorf("keys: %q", keys)
	}
}

func testWrongSecret(t *testing.T, e *s3env) {
	source := makeInventory(t, map[string][]byte{"auth/a.mp3": []byte("x")}).source()
	b := e.newBucket(t)
	g := e.target(b, e.endpoint, source...)
	for _, command := range []string{"compare", "upload"} {
		r := e.start(t, keys("wrong-"+secretKey), g.args(command)...).wait(60 * time.Second)
		r.require(t, 1)
		withToken := append(keys(secretKey), "AWS_SESSION_TOKEN="+sessionToken)
		e.start(t, withToken, g.args(command)...).wait(60*time.Second).require(t, 1)
		if !strings.Contains(r.stderr, "403") && !strings.Contains(strings.ToLower(r.stderr), "denied") &&
			!strings.Contains(strings.ToLower(r.stderr), "credential") {
			t.Errorf("the message does not point to the credentials: %s", r)
		}
	}
	if keys := b.keys(); len(keys) > 0 {
		t.Errorf("keys: %q", keys)
	}
}

// testRestricted publishes with credentials that may only touch objects, as
// recommended for R2 and possible on AWS. versitygw 1.12.0 answers such a user
// 403 for HeadBucket, but 404 for a missing object, although the policy does not
// grant s3:ListBucket. AWS answers 403 there, which only the unit tests cover.
func testRestricted(t *testing.T, e *s3env) {
	const small, big = "restricted/small.mp3", "restricted/big.mp3"
	writer, stranger := e.newUser(t, "0002"), e.newUser(t, "0003")
	b := e.newBucket(t)
	policy := `{"Version":"2012-10-17","Statement":[{"Effect":"Allow","Principal":{"AWS":["` + writer.access + `"]},` +
		`"Action":["s3:GetObject","s3:PutObject","s3:AbortMultipartUpload"],"Resource":["arn:aws:s3:::` + b.name + `/*"]}]}`
	if _, err := e.client.PutBucketPolicy(context.Background(), &s3.PutBucketPolicyInput{Bucket: &b.name, Policy: &policy}); err != nil {
		t.Fatalf("PutBucketPolicy: %v", err)
	}
	// Without this the test would prove nothing.
	_, err := e.newClient(writer.access, writer.secret).HeadBucket(context.Background(), &s3.HeadBucketInput{Bucket: &b.name})
	if response, ok := errors.AsType[*awshttp.ResponseError](err); !ok || response.HTTPStatusCode() != http.StatusForbidden {
		t.Fatalf("HeadBucket of the restricted user: %v, want 403", err)
	}

	p := e.newProxy(t)
	files := map[string][]byte{small: randomBytes(small, 4<<10), big: randomBytes(big, 11*mib)}
	g := e.target(b, p.url, makeInventory(t, files).source()...)
	g.extra = []string{"--part-size", "5"}
	run := func(u user, g target, command string, code int, texts ...string) {
		t.Helper()
		e.start(t, u.environment(), g.args(command)...).wait(90*time.Second).require(t, code, texts...)
	}

	for _, command := range []string{"compare", "upload"} {
		run(stranger, g, command, 1, "access denied")
	}
	run(writer, g, "compare", 3)
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("writes without permission or by compare: %q", w)
	}
	if keys := b.keys(); len(keys) > 0 {
		t.Fatalf("keys: %q", keys)
	}

	run(writer, g, "upload", 0)
	for key, body := range files {
		checkStored(t, b, key, body)
	}
	if uploads := b.uploads(); len(uploads) > 0 {
		t.Errorf("unfinished uploads: %q", uploads)
	}
	// Nothing was asked about the bucket itself.
	for _, r := range p.take() {
		if _, rest, _ := strings.Cut(r, " /"+b.name); !strings.HasPrefix(rest, "/") {
			t.Errorf("a request to the bucket: %q", r)
		}
	}
	run(writer, g, "upload", 0, "Unchanged: 2")
	run(writer, g, "compare", 0)
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("writes for objects that are there: %q", w)
	}

	other := e.target(b, p.url, makeInventory(t, map[string][]byte{small: []byte("other")}).source()...)
	before := b.get(small)
	for _, command := range []string{"compare", "upload"} {
		run(writer, other, command, 1, "conflict", small)
	}
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("writes despite a conflict: %q", w)
	}
	if now := b.get(small); now.etag != before.etag || !bytes.Equal(now.body, files[small]) {
		t.Errorf("%q was changed", small)
	}
}

func testMissingBucket(t *testing.T, e *s3env) {
	p := e.newProxy(t)
	source := makeInventory(t, map[string][]byte{"none/a.mp3": []byte("x")}).source()
	suffix := make([]byte, 6)
	rand.Read(suffix)
	g := e.target(&bucket{name: "missing-" + hex.EncodeToString(suffix)}, p.url, source...)
	for _, command := range []string{"compare", "upload"} {
		g.expect(t, command, 1, "NoSuchBucket", "does not create buckets")
	}
	if w := writes(p.take()); len(w) > 0 {
		t.Errorf("writes to a missing bucket: %q", w)
	}
}
