package build

import (
	"bytes"
	"encoding/json"
	"fmt"
	"html"
	"image/png"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"git.skobk.in/skobkin/hugo-podcasts/internal/inventory"
)

// These tests serve a finished site with an ordinary static file server.
//
// The generated site decides which files exist, at which addresses, with which
// bytes, and which type its pages and its inventory announce. Content-Type
// headers, byte ranges, validators and caching belong to the server that hosts
// it: the range checks here show that the files can be served that way by Go's
// server, not that every server does so.

// static is a directory served below the path of its public base URL, with
// nothing outside that path.
type static struct {
	t      *testing.T
	base   string // public base URL, ending with a slash
	root   string // the same on the test server
	client *http.Client
}

func serveStatic(t *testing.T, dir, base string) *static {
	t.Helper()
	u, err := url.Parse(base)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	mux.Handle(u.Path, http.StripPrefix(strings.TrimSuffix(u.Path, "/"), http.FileServer(http.Dir(dir))))
	server := httptest.NewServer(mux)
	t.Cleanup(server.Close)
	return &static{t: t, base: base, root: server.URL + u.Path, client: server.Client()}
}

// open requests a public address below the base, exactly as it is written.
func (h *static) open(method, address string, header ...string) *http.Response {
	h.t.Helper()
	rest, ok := strings.CutPrefix(address, h.base)
	if !ok {
		h.t.Fatalf("%s is not below %s", address, h.base)
	}
	r, err := http.NewRequest(method, h.root+rest, nil)
	if err != nil {
		h.t.Fatal(err)
	}
	for i := 0; i < len(header); i += 2 {
		r.Header.Set(header[i], header[i+1])
	}
	response, err := h.client.Do(r)
	if err != nil {
		h.t.Fatal(err)
	}
	return response
}

func (h *static) request(method, address string, header ...string) (*http.Response, string) {
	h.t.Helper()
	response := h.open(method, address, header...)
	defer response.Body.Close()
	body, err := io.ReadAll(response.Body)
	if err != nil {
		h.t.Fatal(err)
	}
	return response, string(body)
}

func (h *static) get(address string, header ...string) (*http.Response, string) {
	h.t.Helper()
	return h.request(http.MethodGet, address, header...)
}

// at is the public address of an unencoded path below the base.
func (h *static) at(name string) string {
	return h.base + strings.TrimPrefix((&url.URL{Path: "/" + name}).EscapedPath(), "/")
}

// crawled is what the links of a site lead to.
type crawled struct {
	seen     map[string]bool   // public addresses on the site
	types    map[string]string // type attribute of asset links, by reference
	external []string
}

var typeAttribute = regexp.MustCompile(` type="([^"]*)"`)

// crawl follows every link from the home page. Everything on the site must be
// there, except legacy URLs, which only the hosting can provide.
func (h *static) crawl(assets map[string]inventory.Asset) crawled {
	h.t.Helper()
	legacy := map[string]bool{}
	for _, a := range assets {
		if a.LegacyURL != "" {
			legacy[a.LegacyURL] = true
		}
	}
	base, err := url.Parse(h.base)
	if err != nil {
		h.t.Fatal(err)
	}
	c := crawled{seen: map[string]bool{h.base: true}, types: map[string]string{}}
	for queue := []string{h.base}; len(queue) > 0; queue = queue[1:] {
		page := queue[0]
		response, body := h.get(page)
		if response.StatusCode != http.StatusOK {
			h.t.Errorf("%s: %s", page, response.Status)
			continue
		}
		if !strings.HasSuffix(page, "/") && !strings.HasSuffix(page, ".html") {
			continue
		}
		for _, m := range assetElement.FindAllStringSubmatch(body, -1) {
			if found := typeAttribute.FindStringSubmatch(m[0]); found != nil {
				c.types[html.UnescapeString(m[1])] = html.UnescapeString(found[1])
			}
		}
		from, err := url.Parse(page)
		if err != nil {
			h.t.Fatal(err)
		}
		for _, m := range linkTarget.FindAllStringSubmatch(body, -1) {
			ref, err := url.Parse(html.UnescapeString(m[1]))
			if err != nil {
				h.t.Errorf("%s links to %q: %v", page, m[1], err)
				continue
			}
			target := from.ResolveReference(ref)
			target.Fragment, target.RawFragment = "", ""
			address := target.String()
			switch {
			case target.Host != base.Host:
				c.external = append(c.external, address)
			case legacy[address]:
			case !strings.HasPrefix(address, h.base):
				h.t.Errorf("%s links outside the base path: %s", page, address)
			case !c.seen[address]:
				c.seen[address] = true
				queue = append(queue, address)
			}
		}
	}
	return c
}

// checkLinked expects a link from some page to every local asset.
func (c crawled) checkLinked(t *testing.T, assets map[string]inventory.Asset) {
	t.Helper()
	local := 0
	for ref, a := range assets {
		if a.Mode == inventory.Local {
			local++
			if !c.seen[a.EffectiveURL] {
				t.Errorf("no page links to %s at %s", ref, a.EffectiveURL)
			}
		}
	}
	if local == 0 {
		t.Error("there is no local asset")
	}
}

// deployed is a site that was moved away from its sources, which are gone.
type deployed struct {
	*static
	assets map[string]inventory.Asset
	media  map[string]string // the former media root
}

func deploy(t *testing.T, s *site, o *Options, base string) *deployed {
	t.Helper()
	public, err := Build(o)
	if err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	d := &deployed{assets: s.inventory(o.Profile()), media: tree(t, s.path("media"))}
	www := filepath.Join(t.TempDir(), "www")
	if err := os.Rename(public, www); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(s.dir); err != nil {
		t.Fatal(err)
	}
	d.static = serveStatic(t, www, base)
	return d
}

func (d *deployed) want(ref string) string { return d.media[d.assets[ref].Source] }

const radio = "https://site.example.org/radio/"

// oddNames gives local assets names that have to survive a URL.
func oddNames(s *site) map[string]string {
	s.t.Helper()
	audio := "nested dir/deeper/Part a+b 100% %20 ünï.mp3"
	if runtime.GOOS != "windows" {
		audio = "nested dir/deeper/Part #1? a+b 100% %20 ünï.mp3"
	}
	s.replace(dawnFile, "audio: field-notes/dawn.mp3", "audio: {source: field-notes/dawn.mp3, destination: \""+audio+"\"}")
	s.replace(dawnFile, "source: texts/dawn.srt", "source: texts/dawn.srt\n      destination: \"plus/a+b c.srt\"")
	// The source name is decomposed, the destination is composed.
	s.write("media/texts/cafe\u0301 au lait.srt", "1\n00:00:00,000 --> 00:00:01,000\nSynthetic coffee.\n")
	s.write("media/field-notes/extra.mp3", s.read("media/field-notes/dawn.mp3")+"extra")
	s.page("content/en/field-notes/episodes/extra.md", `
title: Extra
date: 2024-06-01T00:00:00Z
type: podcast-episode
podcast:
  id: extra
  guid: extra
  audio: field-notes/extra.mp3
  transcripts: [{source: "texts/cafe`+"\u0301"+` au lait.srt", language: en}]`)
	return map[string]string{
		"episode/field-notes/dawn/audio":              audio,
		"episode/field-notes/dawn/transcript/en.srt":  "plus/a+b c.srt",
		"episode/field-notes/extra/transcript/en.srt": "texts/caf\u00e9 au lait.srt",
	}
}

func TestStaticHosting(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	names := oddNames(s)
	d := deploy(t, s, s.options(), radio)

	t.Run("crawl", func(t *testing.T) {
		c := d.crawl(d.assets)
		c.checkLinked(t, d.assets)
		for _, page := range []string{"ru/@example-show/", "ru/@example-show/episodes/getting-started/", "field-notes/episodes/dawn/"} {
			if !c.seen[radio+page] {
				t.Errorf("%s is not reachable from the home page", page)
			}
		}
		// The pages announce the type of the inventory, whatever the server says.
		types := map[string]string{
			".mp3": "audio/mpeg", ".srt": "application/x-subrip", ".png": "image/png", ".json": "application/json+chapters",
		}
		for ref, a := range d.assets {
			if a.Mode == inventory.Local {
				if want := types[path.Ext(a.Source)]; a.MIMEType != want {
					t.Errorf("%s: inventory type %q, want %q", ref, a.MIMEType, want)
				}
				if got, ok := c.types[ref]; ok && got != a.MIMEType {
					t.Errorf("%s: link type %q, want %q", ref, got, a.MIMEType)
				}
			}
		}
		for _, ref := range []string{"episode/field-notes/dawn/audio", "episode/example-show/pilot/chapters", "episode/example-show/pilot/transcript/en.srt"} {
			if c.types[ref] == "" {
				t.Errorf("%s has no link with a type", ref)
			}
		}
	})

	t.Run("assets", func(t *testing.T) {
		for ref, a := range d.assets {
			if a.Mode != inventory.Local {
				continue
			}
			t.Run(ref, func(t *testing.T) {
				h := *d.static
				h.t = t
				checkServed(&h, a, d.want(ref))
			})
		}
	})

	t.Run("seeking", func(t *testing.T) {
		seeked := 0
		for ref, a := range d.assets {
			if a.Mode == inventory.Local && a.Kind == "audio" {
				checkSeeking(t, d.static, a.PublicURL, d.want(ref))
				seeked++
			}
		}
		if seeked < 3 {
			t.Errorf("only %d audio files", seeked)
		}
	})

	t.Run("formats", func(t *testing.T) {
		checkFormats(t, d)
	})

	t.Run("names", func(t *testing.T) {
		for ref, name := range names {
			a := d.assets[ref]
			if a.Destination != name {
				t.Errorf("%s: destination %q, want %q", ref, a.Destination, name)
			}
			if response, body := d.get(a.PublicURL); response.StatusCode != http.StatusOK || body != d.want(ref) {
				t.Errorf("%s: %s: %s", ref, a.PublicURL, response.Status)
			}
		}
		// A plus sign is itself in a path, never a space.
		ref := "episode/field-notes/dawn/transcript/en.srt"
		address := d.assets[ref].PublicURL
		if !strings.Contains(address, "%2B") {
			t.Fatalf("%s does not encode the plus sign", address)
		}
		if _, body := d.get(strings.ReplaceAll(address, "%2B", "+")); body != d.want(ref) {
			t.Error("a literal plus sign does not find the file")
		}
		if response, _ := d.get(strings.ReplaceAll(address, "%2B", "%20")); response.StatusCode != http.StatusNotFound {
			t.Errorf("a space in place of the plus sign: %s", response.Status)
		}
	})

	t.Run("not available", func(t *testing.T) {
		published := map[string]bool{}
		for _, a := range d.assets {
			if a.Mode == inventory.Local {
				published[a.Destination] = true
			}
		}
		missing := []string{
			"catalog.json", "inventory.json", "feeds.json", "build/podcasts/production/inventory.json",
			"@example-show/episodes/unreleased/", "@example-show/episodes/scheduled/", "@example-show/episodes/retired/",
		}
		// Sources of S3 assets, private and unreferenced files, and the former
		// names of renamed local files.
		for name := range d.media {
			if !published[name] {
				missing = append(missing, name, "media/"+name)
			}
		}
		remote := 0
		for _, a := range d.assets {
			if a.Mode == inventory.S3 {
				missing = append(missing, a.Source, a.Destination)
				remote++
			}
		}
		if remote == 0 || !slices.Contains(missing, "private/unreferenced.mp3") || !slices.Contains(missing, "private/unreleased.mp3") {
			t.Fatalf("the example lacks S3 or private files: %q", missing)
		}
		for _, name := range missing {
			if response, _ := d.get(d.at(name)); response.StatusCode != http.StatusNotFound {
				t.Errorf("%s: %s", name, response.Status)
			}
		}
		// Keeping a legacy URL is the job of the hosting, not of the output.
		legacy := d.assets["episode/example-show/pilot/audio"].LegacyURL
		if response, _ := d.get(legacy); response.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %s", legacy, response.Status)
		}
		// Nothing is served outside the base path.
		outside := strings.TrimSuffix(d.root, "radio/") + d.assets["episode/field-notes/dusk/audio"].Destination
		response, err := d.client.Get(outside)
		if err != nil {
			t.Fatal(err)
		}
		response.Body.Close()
		if response.StatusCode != http.StatusNotFound {
			t.Errorf("%s: %s", outside, response.Status)
		}
	})
}

// checkServed expects one file in full, its headers and every kind of range.
func checkServed(h *static, a inventory.Asset, want string) {
	t, n := h.t, len(want)
	t.Helper()
	response, body := h.get(a.PublicURL)
	if response.StatusCode != http.StatusOK || body != want || response.ContentLength != int64(n) || sum(body) != a.Digest || int64(n) != a.Size {
		t.Errorf("GET: %s, %d bytes, want %d", response.Status, len(body), n)
	}
	head, empty := h.request(http.MethodHead, a.PublicURL)
	if head.StatusCode != http.StatusOK || empty != "" || head.ContentLength != int64(n) {
		t.Errorf("HEAD: %s, length %d", head.Status, head.ContentLength)
	}
	for _, name := range []string{"Content-Type", "Content-Length", "Last-Modified", "Accept-Ranges"} {
		if got, want := head.Header.Get(name), response.Header.Get(name); got != want || want == "" {
			t.Errorf("HEAD: %s %q, GET %q", name, got, want)
		}
	}

	suffix := min(7, n)
	for header, part := range map[string][2]int{
		"bytes=0-":                             {0, n},
		fmt.Sprintf("bytes=%d-%d", n/3, 2*n/3): {n / 3, 2*n/3 + 1},
		fmt.Sprintf("bytes=-%d", suffix):       {n - suffix, n},
		fmt.Sprintf("bytes=%d-", n/2):          {n / 2, n},
	} {
		response, body := h.get(a.PublicURL, "Range", header)
		contentRange := fmt.Sprintf("bytes %d-%d/%d", part[0], part[1]-1, n)
		if response.StatusCode != http.StatusPartialContent || body != want[part[0]:part[1]] || response.Header.Get("Content-Range") != contentRange {
			t.Errorf("%s: %s, Content-Range %q, want %q", header, response.Status, response.Header.Get("Content-Range"), contentRange)
		}
	}
	response, _ = h.get(a.PublicURL, "Range", fmt.Sprintf("bytes=%d-", n))
	if got := response.Header.Get("Content-Range"); response.StatusCode != http.StatusRequestedRangeNotSatisfiable || got != fmt.Sprintf("bytes */%d", n) {
		t.Errorf("unsatisfiable range: %s, %q", response.Status, got)
	}

	// A resumed download continues only if the file is the same.
	modified, err := http.ParseTime(head.Header.Get("Last-Modified"))
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		since  time.Time
		status int
		body   string
	}{{modified, http.StatusPartialContent, want[n/2:]}, {modified.Add(-time.Hour), http.StatusOK, want}} {
		response, body := h.get(a.PublicURL, "Range", fmt.Sprintf("bytes=%d-", n/2), "If-Range", tc.since.UTC().Format(http.TimeFormat))
		if response.StatusCode != tc.status || body != tc.body {
			t.Errorf("If-Range %v: %s, %d bytes", tc.since, response.Status, len(body))
		}
	}
}

// checkSeeking does what a player does: ask for the size, start to stream,
// stop, and continue somewhere else.
func checkSeeking(t *testing.T, h *static, address, want string) {
	t.Helper()
	sync := []byte{0xff, 0xfb} // starts every frame of the synthetic MP3 files
	n := strings.Index(want[len(want)/2:], string(sync)) + len(want)/2
	if n < len(want)/2 {
		t.Fatalf("%s: no frame in the second half", address)
	}
	head, _ := h.request(http.MethodHead, address)
	if head.ContentLength != int64(len(want)) || head.Header.Get("Accept-Ranges") != "bytes" {
		t.Errorf("%s: HEAD %v", address, head.Header)
	}

	response := h.open(http.MethodGet, address, "Range", "bytes=0-")
	start := make([]byte, 3)
	if _, err := io.ReadFull(response.Body, start); err != nil || string(start) != want[:3] {
		t.Errorf("%s: start %q, %v", address, start, err)
	}
	response.Body.Close()

	response, rest := h.get(address, "Range", fmt.Sprintf("bytes=%d-", n))
	if response.StatusCode != http.StatusPartialContent || !bytes.HasPrefix([]byte(rest), sync) {
		t.Errorf("%s: seek to %d: %s", address, n, response.Status)
	}
	_, first := h.get(address, "Range", fmt.Sprintf("bytes=0-%d", n-1))
	if first+rest != want {
		t.Errorf("%s: consecutive ranges do not give the file", address)
	}
}

// checkFormats reads each kind of file as its consumer would, minimally.
func checkFormats(t *testing.T, d *deployed) {
	t.Helper()
	checked := map[string]int{}
	for ref, a := range d.assets {
		if a.Mode != inventory.Local || a.Kind == "audio" {
			continue
		}
		_, body := d.get(a.PublicURL)
		if body != d.want(ref) {
			t.Errorf("%s differs from its source", ref)
		}
		checked[string(a.Kind)]++
		var err error
		switch {
		case a.Kind == "chapters":
			var c struct {
				Version  string
				Chapters []struct {
					StartTime *float64
					Title     string
				}
			}
			if err = json.Unmarshal([]byte(body), &c); err == nil && (c.Version == "" || len(c.Chapters) == 0 || c.Chapters[0].StartTime == nil) {
				t.Errorf("%s: %+v", ref, c)
			}
		case a.MIMEType == "application/x-subrip":
			if !strings.Contains(body, " --> ") {
				t.Errorf("%s has no cue", ref)
			}
		case a.MIMEType == "text/vtt":
			if !strings.HasPrefix(body, "WEBVTT") {
				t.Errorf("%s is not WebVTT", ref)
			}
		case a.MIMEType == "application/json":
			var transcript struct{ Segments []struct{ Body string } }
			if err = json.Unmarshal([]byte(body), &transcript); err == nil && len(transcript.Segments) == 0 {
				t.Errorf("%s has no segment", ref)
			}
		case a.MIMEType == "image/png":
			_, err = png.Decode(strings.NewReader(body))
		default:
			t.Errorf("%s: no check for %s", ref, a.MIMEType)
		}
		if err != nil {
			t.Errorf("%s: %v", ref, err)
		}
	}
	for _, kind := range []string{"chapters", "transcript", "image"} {
		if checked[kind] == 0 {
			t.Errorf("no local %s was checked", kind)
		}
	}
}

// TestLocalOnlyHosting builds the local-only example without any credentials
// and with a proxy that refuses every connection, then serves it.
func TestLocalOnlyHosting(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := "http://" + l.Addr().String()
	l.Close()
	for _, name := range []string{"HTTP_PROXY", "HTTPS_PROXY", "ALL_PROXY", "http_proxy", "https_proxy", "all_proxy"} {
		t.Setenv(name, closed)
	}
	t.Setenv("NO_PROXY", "")
	t.Setenv("no_proxy", "")
	for _, variable := range os.Environ() {
		if name, _, _ := strings.Cut(variable, "="); strings.HasPrefix(name, "AWS_") || strings.HasPrefix(name, "S3_") {
			t.Setenv(name, "") // restores the variable after the test
			os.Unsetenv(name)
		}
	}

	s := copySite(t, "exampleLocalSite")
	const base = "https://podcast.example.org/show/"
	d := deploy(t, s, s.options(), base)
	for ref, a := range d.assets {
		if a.Mode != inventory.Local {
			t.Errorf("%s has mode %q", ref, a.Mode)
		}
	}
	c := d.crawl(d.assets)
	c.checkLinked(t, d.assets)
	if len(c.external) > 0 {
		t.Errorf("links that leave the site: %q", c.external)
	}
	for ref, a := range d.assets {
		checkServed(d.static, a, d.want(ref))
		if got, ok := c.types[ref]; ok && got != a.MIMEType {
			t.Errorf("%s: link type %q, want %q", ref, got, a.MIMEType)
		}
		if a.Kind == "audio" {
			checkSeeking(t, d.static, a.PublicURL, d.want(ref))
		}
	}
	checkFormats(t, d)
}

// TestPreviewHosting serves a preview and the production site of one source.
func TestPreviewHosting(t *testing.T) {
	t.Parallel()
	s := newSite(t)
	s.replace(unreleasedFile, "mode: s3", "mode: local")
	production, err := Build(s.options())
	if err != nil {
		t.Fatalf("%v\n%s", err, &s.log)
	}
	www := filepath.Join(t.TempDir(), "production")
	if err := os.Rename(production, www); err != nil {
		t.Fatal(err)
	}
	live := serveStatic(t, www, radio)
	o := s.options()
	o.Preview = true
	d := deploy(t, s, o, radio) // removes the sources
	c := d.crawl(d.assets)
	c.checkLinked(t, d.assets)

	const ref, page = "episode/example-show/unreleased/audio", radio + "@example-show/episodes/unreleased/"
	audio := d.assets[ref]
	if !c.seen[page] || !c.seen[audio.PublicURL] {
		t.Errorf("the preview does not link the draft and its audio")
	}
	if response, body := d.get(audio.PublicURL); response.StatusCode != http.StatusOK || body != d.want(ref) {
		t.Errorf("draft audio in the preview: %s", response.Status)
	}
	for _, address := range []string{page, audio.PublicURL} {
		if response, _ := live.get(address); response.StatusCode != http.StatusNotFound {
			t.Errorf("%s in production: %s", address, response.Status)
		}
	}
}

// TestRootHosting deploys at the root of a host.
func TestRootHosting(t *testing.T) {
	t.Parallel()
	const base = "https://site.example.org/"
	s := newSite(t)
	o := s.options()
	o.BaseURL = base
	d := deploy(t, s, o, base)
	d.crawl(d.assets).checkLinked(t, d.assets)
	for ref, a := range d.assets {
		if a.Mode == inventory.Local {
			if a.PublicURL != d.at(a.Destination) {
				t.Errorf("%s: public URL %s", ref, a.PublicURL)
			}
			if response, body := d.get(a.PublicURL); response.StatusCode != http.StatusOK || body != d.want(ref) {
				t.Errorf("%s: %s", ref, response.Status)
			}
		}
	}
}
