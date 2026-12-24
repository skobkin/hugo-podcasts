package build

import (
	"bufio"
	"bytes"
	"errors"
	"fmt"
	"html"
	"io"
	"log"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// These tests run the real development server behind the helper's server.

const unreleasedFile = "content/en/@example-show/episodes/unreleased.md"

// syncBuffer is a log that may be read while the server writes it.
type syncBuffer struct {
	mu sync.Mutex
	b  bytes.Buffer
}

func (s *syncBuffer) Write(p []byte) (int, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.Write(p)
}

func (s *syncBuffer) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.b.String()
}

// testPort returns a free port, which Serve binds a little later. Tests that use
// it must not be parallel: Go runs them before all parallel ones, whose servers
// and connections could otherwise take the port in between.
func testPort(t *testing.T) int {
	t.Helper()
	port, err := freePort()
	if err != nil {
		t.Fatal(err)
	}
	return port
}

// recordingHugo stands for the real Hugo, but notes the process of its server
// and writes the output of the server to hugo.log.
func (s *site) recordingHugo() string {
	s.t.Helper()
	s.script("if [ \"$1\" = server ]; then echo $$ > hugo.tmp; mv hugo.tmp hugo.pid; exec >hugo.log 2>&1; fi\nexec '" + hugoPath + "' \"$@\"\n")
	return s.path("hugo.sh")
}

func (s *site) hugoProcess() *os.Process {
	s.t.Helper()
	pid, err := strconv.Atoi(strings.TrimSpace(s.read("hugo.pid")))
	if err != nil {
		s.t.Fatal(err)
	}
	p, err := os.FindProcess(pid)
	if err != nil {
		s.t.Fatal(err)
	}
	return p
}

// server is a running Serve.
type server struct {
	*site
	port int
	base string // address on this machine, with the base path
	log  syncBuffer
}

// serve runs Serve until the test ends, which it does by stopping Hugo.
func (s *site) serve(baseURL string) *server {
	s.t.Helper()
	if runtime.GOOS == "windows" {
		s.t.Skip("Hugo is wrapped in a shell script")
	}
	srv := &server{site: s, port: testPort(s.t)}
	o := s.options()
	o.Hugo, o.Log, o.BaseURL = s.recordingHugo(), &srv.log, baseURL
	root := "/radio/"
	if baseURL != "" {
		u, err := url.Parse(baseURL)
		if err != nil {
			s.t.Fatal(err)
		}
		root = u.Path
	}
	srv.base = fmt.Sprintf("http://localhost:%d%s", srv.port, root)
	done := make(chan error, 1)
	go func() { done <- Serve(o, srv.port) }()
	s.t.Cleanup(func() {
		if exists(s.path("hugo.pid")) {
			_ = s.hugoProcess().Signal(syscall.SIGTERM)
		}
		select {
		case err := <-done:
			if err != nil {
				s.t.Errorf("serve: %v\n%s", err, &srv.log)
			}
		case <-time.After(30 * time.Second):
			s.t.Error("the server did not stop")
		}
	})
	waitForPage(s.t, srv.base, done)
	return srv
}

// waitForPage polls until the address answers.
func waitForPage(t *testing.T, address string, done chan error) {
	t.Helper()
	deadline := time.After(time.Minute)
	for {
		response, err := http.Get(address)
		if err == nil {
			response.Body.Close()
			if response.StatusCode == http.StatusOK {
				return
			}
		}
		select {
		case err := <-done:
			done <- err
			t.Fatalf("the server stopped: %v", err)
		case <-deadline:
			t.Fatalf("no answer from %s: %v", address, err)
		case <-time.After(20 * time.Millisecond):
		}
	}
}

func (s *server) request(method, address string, header ...string) (*http.Response, string) {
	s.t.Helper()
	r, err := http.NewRequest(method, address, nil)
	if err != nil {
		s.t.Fatal(err)
	}
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	response, err := http.DefaultClient.Do(r)
	if err != nil {
		s.t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return response, string(body)
}

func (s *server) get(address string) (*http.Response, string) {
	s.t.Helper()
	return s.request(http.MethodGet, address)
}

// address of a raw path below the base.
func (s *server) address(destination string) string {
	return s.base + strings.TrimPrefix((&url.URL{Path: "/" + destination}).EscapedPath(), "/")
}

func (s *server) assets() map[string]inventory.Asset {
	s.t.Helper()
	return s.inventory(fmt.Sprintf("serve-%d", s.port))
}

// links returns the addresses of the assets that a page shows.
func (s *server) links(page string) map[string]string {
	s.t.Helper()
	response, body := s.get(s.base + page)
	if response.StatusCode != http.StatusOK {
		s.t.Fatalf("%s: %s", page, response.Status)
	}
	links := map[string]string{}
	for _, m := range assetElement.FindAllStringSubmatch(body, -1) {
		if target := linkTarget.FindStringSubmatch(m[0]); target != nil {
			links[html.UnescapeString(m[1])] = html.UnescapeString(target[1])
		}
	}
	return links
}

var examplePages = []string{
	"", "@example-show/", "@example-show/episodes/getting-started/", "@example-show/episodes/unreleased/",
	"ru/@example-show/", "ru/@example-show/episodes/getting-started/", "field-notes/",
	"field-notes/episodes/dawn/",
}

func TestServeMedia(t *testing.T) {
	s := newSite(t)
	// A name that needs encoding, a local asset with a legacy URL and a draft.
	const odd = "nested dir/Ünï +100%#?.mp3"
	s.replace(dawnFile, "audio: field-notes/dawn.mp3", "audio:\n    source: field-notes/dawn.mp3\n    destination: \""+odd+"\"")
	s.replace(pilotFile, "source: example-show/pilot.mp3\n    mode: s3", "source: example-show/pilot.mp3\n    mode: local")
	s.replace(unreleasedFile, "mode: s3", "mode: local")
	authored := tree(t, s.path("media"))
	srv := s.serve("")
	assets := srv.assets()

	t.Run("bytes and types", func(t *testing.T) {
		types := map[string]bool{}
		for _, a := range assets {
			if a.Mode != inventory.Local {
				continue
			}
			want := s.read("media/" + a.Source)
			response, body := srv.get(srv.address(a.Destination))
			wantType := a.MIMEType
			if strings.HasPrefix(wantType, "text/") {
				wantType += "; charset=utf-8"
			}
			if response.StatusCode != http.StatusOK || body != want || response.ContentLength != int64(len(want)) {
				t.Errorf("GET %s: %s, %d bytes, want %d", a.Destination, response.Status, len(body), len(want))
			}
			if got := response.Header.Get("Content-Type"); got != wantType {
				t.Errorf("%s: type %q, want %q", a.Destination, got, wantType)
			}
			if got := response.Header.Get("Cache-Control"); got != "no-store" {
				t.Errorf("%s: Cache-Control %q", a.Destination, got)
			}
			head, body := srv.request(http.MethodHead, srv.address(a.Destination))
			if head.StatusCode != http.StatusOK || body != "" || head.ContentLength != int64(len(want)) || head.Header.Get("Content-Type") != wantType {
				t.Errorf("HEAD %s: %s, %d, %v", a.Destination, head.Status, head.ContentLength, head.Header)
			}
			types[a.MIMEType] = true
		}
		for _, want := range []string{"audio/mpeg", "application/x-subrip", "application/json+chapters", "image/png"} {
			if !types[want] {
				t.Errorf("no local asset of type %s was checked", want)
			}
		}
	})

	t.Run("ranges", func(t *testing.T) {
		a := assets["episode/field-notes/dawn/audio"]
		want := s.read("media/" + a.Source)
		n := len(want)
		for header, part := range map[string][2]int{"bytes=0-9": {0, 10}, "bytes=10-19": {10, 20}, "bytes=-7": {n - 7, n}} {
			response, body := srv.request(http.MethodGet, srv.address(a.Destination), "Range", header)
			contentRange := fmt.Sprintf("bytes %d-%d/%d", part[0], part[1]-1, n)
			if response.StatusCode != http.StatusPartialContent || body != want[part[0]:part[1]] || response.Header.Get("Content-Range") != contentRange {
				t.Errorf("%s: %s, Content-Range %q", header, response.Status, response.Header.Get("Content-Range"))
			}
		}
		response, _ := srv.request(http.MethodGet, srv.address(a.Destination), "Range", fmt.Sprintf("bytes=%d-", n))
		if response.StatusCode != http.StatusRequestedRangeNotSatisfiable || response.Header.Get("Content-Range") != fmt.Sprintf("bytes */%d", n) {
			t.Errorf("unsatisfiable range: %s, %q", response.Status, response.Header.Get("Content-Range"))
		}
	})

	t.Run("pages", func(t *testing.T) {
		linked := map[string]string{}
		for _, page := range examplePages {
			maps.Copy(linked, srv.links(page))
		}
		for ref, link := range linked {
			a := assets[ref]
			if a.Mode != inventory.Local {
				if link != a.EffectiveURL {
					t.Errorf("%s: link %s, want %s", ref, link, a.EffectiveURL)
				}
				continue
			}
			if link != a.PublicURL || !strings.HasPrefix(link, srv.base) {
				t.Errorf("%s: link %s does not point to this server", ref, link)
			}
			if response, body := srv.get(link); response.StatusCode != http.StatusOK || body != s.read("media/"+a.Source) {
				t.Errorf("%s: %s: %s", ref, link, response.Status)
			}
		}
		for _, ref := range []string{"episode/field-notes/dawn/audio", "episode/example-show/pilot/audio", "episode/example-show/unreleased/audio"} {
			if linked[ref] == "" {
				t.Errorf("%s is on no page", ref)
			}
		}
		if a := assets["episode/example-show/pilot/audio"]; a.LegacyURL == "" || a.EffectiveURL != a.LegacyURL {
			t.Errorf("the pilot should have a legacy URL: %+v", a)
		}
	})

	t.Run("nothing else", func(t *testing.T) {
		var private []string
		for _, name := range []string{"private/unreferenced.mp3", "private/retired.mp3", "private/scheduled.mp3", "example-show/trailer.mp3"} {
			if a := assets["episode/example-show/intro/audio"]; strings.Contains(name, "trailer") && a.Mode != inventory.S3 {
				t.Fatalf("the trailer should be on S3: %+v", a)
			}
			private = append(private, s.read("media/"+name))
		}
		paths := []string{
			"private/unreferenced.mp3", "media/private/unreferenced.mp3", "catalog.json", "inventory.json",
			fmt.Sprintf("build/podcasts/serve-%d/inventory.json", srv.port),
			"../media/private/unreferenced.mp3", "../", "%2e%2e%2fmedia/private/unreferenced.mp3",
			"..%2f..%2fdata/podcasts/assets.yaml", "nested%20dir/..%2f..%2fprivate/unreferenced.mp3",
		}
		for _, a := range assets {
			if a.Mode == inventory.S3 {
				paths = append(paths, strings.TrimPrefix(srv.address(a.Destination), srv.base))
			}
		}
		for _, p := range paths {
			_, body := srv.get(srv.base + p)
			if slices.Contains(private, body) || strings.Contains(body, inventory.Schema) || strings.Contains(body, "Files used in more than one place") {
				t.Errorf("%s gives a private file", p)
			}
			for _, a := range assets {
				if a.Mode == inventory.S3 && body == s.read("media/"+a.Source) && !slices.ContainsFunc(slices.Collect(maps.Values(assets)), func(b inventory.Asset) bool { return b.Mode == inventory.Local && b.Digest == a.Digest }) {
					t.Errorf("%s gives the file of %s", p, a.Ref)
				}
			}
		}
	})

	if !maps.Equal(authored, tree(t, s.path("media"))) {
		t.Error("the authored media changed")
	}

	t.Run("edits and removals", func(t *testing.T) {
		a := assets["episode/field-notes/dawn/audio"]
		s.write("media/"+a.Source, "new bytes")
		if _, body := srv.get(srv.address(a.Destination)); body != "new bytes" {
			t.Errorf("after an edit: %q", body)
		}
		if err := os.Remove(s.path("media/" + a.Source)); err != nil {
			t.Fatal(err)
		}
		if response, _ := srv.get(srv.address(a.Destination)); response.StatusCode != http.StatusNotFound {
			t.Errorf("a removed file: %s", response.Status)
		}
		if got := strings.Count(srv.log.String(), `"`+a.Source+`" is not available`); got != 1 {
			t.Errorf("the log names the file %d times:\n%s", got, &srv.log)
		}
		if strings.Contains(srv.log.String(), s.dir) {
			t.Errorf("the log contains an absolute path:\n%s", &srv.log)
		}
	})
}

// fileHandler serves a.mp3 in dir as local media, without Hugo.
func fileHandler(t *testing.T, dir string, logs io.Writer) http.Handler {
	t.Helper()
	root, err := os.OpenRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { root.Close() })
	return &mediaHandler{
		base: "https://site.example.org/radio/", root: root, log: log.New(logs, "", 0), next: http.NotFoundHandler(),
		assets: map[string]inventory.Asset{"a.mp3": {Source: "a.mp3", MIMEType: "audio/mpeg"}},
	}
}

func serveFile(t *testing.T, dir string) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(fileHandler(t, dir, io.Discard))
	t.Cleanup(server.Close)
	return server
}

func fetch(t *testing.T, server *httptest.Server, header ...string) (*http.Response, string) {
	t.Helper()
	r, err := http.NewRequest(http.MethodGet, server.URL+"/radio/a.mp3", nil)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	client := *server.Client()
	client.Timeout = 10 * time.Second
	response, err := client.Do(r)
	if err != nil {
		t.Fatal(err)
	}
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		t.Fatal(err)
	}
	return response, string(body)
}

// TestServeConditionalRequests replaces a file by one of the same size and
// modification time. Whatever a client has kept of the old one, it must get the
// new bytes, and never a part that it could add to old ones.
func TestServeConditionalRequests(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	name := filepath.Join(dir, "a.mp3")
	if err := os.WriteFile(name, []byte("0123456789"), 0o644); err != nil {
		t.Fatal(err)
	}
	server := serveFile(t, dir)
	first, _ := fetch(t, server)
	part, _ := fetch(t, server, "Range", "bytes=0-3")
	modified := stat(t, name).ModTime()
	date := modified.UTC().Format(http.TimeFormat)
	// What a client may send: anything it has received, or could have received
	// from an earlier version or from another server on this port.
	tags := []string{fmt.Sprintf(`"%x-%x"`, 10, modified.UnixNano()), `"other"`}
	dates := []string{date, modified.Add(time.Hour).UTC().Format(http.TimeFormat)}
	for _, response := range []*http.Response{first, part} {
		if tag := response.Header.Get("Etag"); tag != "" {
			tags = append(tags, tag)
		}
		if date := response.Header.Get("Last-Modified"); date != "" {
			dates = append(dates, date)
		}
	}

	changed := disguise(t, name)
	full := func(header ...string) {
		t.Helper()
		response, body := fetch(t, server, header...)
		if response.StatusCode != http.StatusOK || body != changed {
			t.Errorf("%q: %s, %q, want all of the new file", header, response.Status, body)
		}
	}
	for _, tag := range tags {
		full("If-None-Match", tag)
		full("If-None-Match", "W/"+strings.TrimPrefix(tag, "W/"))
		full("If-None-Match", tag, "If-Modified-Since", date)
		full("If-Range", tag, "Range", "bytes=4-")
	}
	for _, date := range dates {
		full("If-Modified-Since", date)
		full("If-Range", date, "Range", "bytes=4-")
	}
	// Without If-Range, the client asks for a part of whatever is there now.
	for _, header := range [][]string{{}, {"If-None-Match", tags[0]}, {"If-Modified-Since", date}} {
		response, body := fetch(t, server, append(header, "Range", "bytes=4-6")...)
		if response.StatusCode != http.StatusPartialContent || body != changed[4:7] || response.Header.Get("Content-Range") != "bytes 4-6/10" {
			t.Errorf("a range with %q: %s, %q, %v", header, response.Status, body, response.Header)
		}
		for _, name := range []string{"Etag", "Last-Modified"} {
			if got := response.Header.Get(name); got != "" {
				t.Errorf("%s %q cannot be known to be right", name, got)
			}
		}
	}
}

// TestServeSeeksWithoutReading would run into the timeout of the client if a
// range request read the whole file. The file is sparse.
func TestServeSeeksWithoutReading(t *testing.T) {
	t.Parallel()
	if runtime.GOOS != "linux" {
		t.Skip("needs sparse files")
	}
	const size, end = 1 << 40, "END-MARKER"
	dir := t.TempDir()
	f, err := os.Create(filepath.Join(dir, "a.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	_, err = f.WriteAt([]byte(end), size-int64(len(end)))
	if err := errors.Join(err, f.Close()); err != nil {
		t.Skipf("no file of %d bytes: %v", int64(size), err)
	}
	server := serveFile(t, dir)
	for range 20 {
		response, body := fetch(t, server, "Range", fmt.Sprintf("bytes=-%d", len(end)))
		if response.StatusCode != http.StatusPartialContent || body != end {
			t.Fatalf("%s, %q", response.Status, body)
		}
	}
}

func TestServeLiveReload(t *testing.T) {
	s := newSite(t)
	srv := s.serve("")
	_, page := srv.get(srv.base)
	if want := fmt.Sprintf("port=%d&amp;path=radio/livereload", srv.port); !strings.Contains(page, want) {
		t.Errorf("the live reload script does not use the public port:\n%s", page)
	}
	if response, _ := srv.get(srv.base + "livereload.js"); response.StatusCode != http.StatusOK {
		t.Errorf("livereload.js: %s", response.Status)
	}

	host := fmt.Sprintf("localhost:%d", srv.port)
	conn, err := net.Dial("tcp", host)
	if err != nil {
		t.Fatal(err)
	}
	defer conn.Close()
	conn.SetDeadline(time.Now().Add(30 * time.Second))
	fmt.Fprintf(conn, "GET /radio/livereload HTTP/1.1\r\nHost: %[1]s\r\nOrigin: http://%[1]s\r\nConnection: Upgrade\r\nUpgrade: websocket\r\nSec-WebSocket-Version: 13\r\nSec-WebSocket-Key: dGhlIHNhbXBsZSBub25jZQ==\r\n\r\n", host)
	reader := bufio.NewReader(conn)
	response, err := http.ReadResponse(reader, nil)
	if err != nil {
		t.Fatal(err)
	}
	if response.StatusCode != http.StatusSwitchingProtocols {
		t.Fatalf("handshake: %s", response.Status)
	}
	// A change of the content must arrive as a command to reload.
	s.replace(dawnFile, "Notes from an early morning.", "Notes from a late evening.")
	var received []byte
	for !bytes.Contains(received, []byte(`"command":"reload"`)) {
		b, err := reader.ReadByte()
		if err != nil {
			t.Fatalf("no reload message: %v, got %q", err, received)
		}
		received = append(received, b)
	}
}

func TestServeBaseURL(t *testing.T) {
	s := newSite(t)
	srv := s.serve("https://preview.example.org/other/pod/")
	_, page := srv.get(srv.base)
	if !strings.Contains(page, "port=443&amp;path=other/pod/livereload") {
		t.Errorf("the live reload script does not use the port of the base URL:\n%s", page)
	}
	a := srv.assets()["episode/field-notes/dawn/audio"]
	if want := "https://preview.example.org/other/pod/" + a.Destination; a.PublicURL != want {
		t.Errorf("public URL %s, want %s", a.PublicURL, want)
	}
	if _, body := srv.get(srv.address(a.Destination)); body != s.read("media/"+a.Source) {
		t.Error("the media is not below the base path")
	}
}

func TestPublicHost(t *testing.T) {
	for bind, want := range map[string]string{
		"127.0.0.1": "localhost", "::1": "localhost", "0.0.0.0": "localhost", "::": "localhost",
		"127.0.0.2": "127.0.0.2", "localhost": "localhost", "192.0.2.7": "192.0.2.7", "2001:db8::7": "2001:db8::7", "box.example.org": "box.example.org",
	} {
		if got := publicHost(bind); got != want {
			t.Errorf("publicHost(%q) = %q, want %q", bind, got, want)
		}
	}
}

func TestServePortTaken(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	port := l.Addr().(*net.TCPAddr).Port
	err = Serve(s.options(), port)
	if err == nil || !strings.Contains(err.Error(), fmt.Sprintf("port %d", port)) {
		t.Fatalf("serve on a taken port: %v", err)
	}
	if exists(s.path(fmt.Sprintf("build/podcasts/serve-%d", port))) {
		t.Error("the site was prepared although the port is taken")
	}
}

func TestServeReportsHugoFailure(t *testing.T) {
	s := newSite(t)
	s.script("if [ \"$1\" = server ]; then exit 3; fi\nexec '" + hugoPath + "' \"$@\"\n")
	o := s.options()
	o.Hugo = s.path("hugo.sh")
	port := testPort(t)
	if err := Serve(o, port); err == nil || !strings.Contains(err.Error(), "exit status 3") {
		t.Errorf("serve: %v", err)
	}
	checkPortFree(t, port)
}

func checkPortFree(t *testing.T, port int) {
	t.Helper()
	l, err := net.Listen("tcp", net.JoinHostPort("127.0.0.1", strconv.Itoa(port)))
	if err != nil {
		t.Errorf("the port is still in use: %v", err)
		return
	}
	l.Close()
}

// TestServeStops signals the built helper: SIGTERM to it alone, and an interrupt
// to it and Hugo, as Ctrl-C in a terminal does.
func TestServeStops(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows cannot send signals")
	}
	helper := filepath.Join(t.TempDir(), "podcasts")
	build := exec.Command("go", "build", "-o", helper, "./cmd/podcasts")
	build.Dir = repository
	if out, err := build.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	for name, tc := range map[string]struct {
		signal os.Signal
		toHugo bool
	}{
		"SIGTERM": {signal: syscall.SIGTERM},
		"Ctrl-C":  {signal: os.Interrupt, toHugo: true},
	} {
		t.Run(name, func(t *testing.T) {
			s := newSite(t)
			port := testPort(t)
			cmd := exec.Command(helper, "serve", "--site", s.dir, "--hugo", s.recordingHugo(), "--port", strconv.Itoa(port), "--bind", "127.0.0.1")
			log := &syncBuffer{}
			cmd.Stdout, cmd.Stderr = log, log
			cmd.WaitDelay = 10 * time.Second // an orphan would keep the output open
			if err := cmd.Start(); err != nil {
				t.Fatal(err)
			}
			done := make(chan error, 1)
			go func() { done <- cmd.Wait() }()
			defer cmd.Process.Kill()
			waitForPage(t, fmt.Sprintf("http://localhost:%d/radio/", port), done)
			hugo := s.hugoProcess()
			if tc.toHugo {
				if err := hugo.Signal(tc.signal); err != nil {
					t.Fatal(err)
				}
			}
			// The helper may have noticed Hugo's end already.
			if err := cmd.Process.Signal(tc.signal); err != nil && !errors.Is(err, os.ErrProcessDone) {
				t.Fatal(err)
			}
			select {
			case err := <-done:
				if err != nil {
					t.Errorf("exit: %v\n%s", err, log)
				}
			case <-time.After(30 * time.Second):
				t.Fatal("the helper did not stop")
			}
			if hugo.Signal(syscall.Signal(0)) == nil {
				_ = hugo.Kill()
				t.Error("Hugo is still running")
			}
			checkPortFree(t, port)
		})
	}
}

func TestServeRejectsPort(t *testing.T) {
	t.Parallel()
	for _, port := range []int{-1, 0, 65536} {
		if err := Serve(&Options{Site: t.TempDir(), Hugo: "no-such-hugo", Log: io.Discard}, port); err == nil || !strings.Contains(err.Error(), "between 1 and 65535") {
			t.Errorf("port %d: %v", port, err)
		}
	}
}
