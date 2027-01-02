package build

import (
	"bufio"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// The browser test of the player runs testdata/browser/player.py with
// Playwright, by default in a container of this image without any network.
const playwrightImage = "mcr.microsoft.com/playwright/python:v1.66.1-noble"

const (
	browserRadio = "http://localhost:8907/radio/" // the script serves these
	browserShow  = "http://localhost:8907/show/"
	// The stated duration differs from the real one, so that both can be told
	// apart.
	longStated  = 14400
	longSeconds = 14500
)

// writeLongMP3 repeats the frames of a fixture, which are silent and do not
// depend on each other, until they last longer than longSeconds.
func writeLongMP3(t *testing.T, fixture, name string) {
	t.Helper()
	b, err := os.ReadFile(fixture)
	if err != nil {
		t.Fatal(err)
	}
	// The ID3 tag states its size with 7 bits per byte.
	size := binary.BigEndian.Uint32(b[6:10])
	tag := 10 + int(size&0x7f|size>>1&0x3f80|size>>2&0x1fc000|size>>3&0xfe00000)
	frames := b[tag:]
	const rate = 32000 / 8 // bytes per second
	f, err := os.Create(name)
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(f)
	w.Write(b[:tag])
	for written := 0; written <= longSeconds*rate; written += len(frames) {
		w.Write(frames)
	}
	if err := w.Flush(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
}

// longNotes is Markdown with what can push a layout or hide below a bar.
func longNotes(language string) string {
	word := map[string]string{"en": "Notes", "ru": "Заметки"}[language]
	var b strings.Builder
	for i := 1; i <= 25; i++ {
		fmt.Fprintf(&b, "%s %d: a paragraph with [a link](https://example.org/%d) and more words, "+
			"so that the page is much longer than a window.\n\n", word, i, i)
	}
	b.WriteString("| " + strings.Repeat("Column heading | ", 12) + "\n|" + strings.Repeat("---|", 12) +
		"\n| " + strings.Repeat("value-of-a-cell | ", 12) + "\n\n")
	b.WriteString("```\n" + strings.Repeat("long_code_line = 1; ", 20) + "\n```\n\n")
	b.WriteString("- [One of the last links](https://example.org/a)\n- [The very last link](https://example.org/z)\n")
	return b.String()
}

// browserSites builds the two example sites for the address of the script.
func browserSites(t *testing.T) (radio, show string) {
	t.Helper()
	build := func(s *site, base string) string {
		o := s.options()
		o.BaseURL = base
		public, err := Build(o)
		if err != nil {
			t.Fatalf("build failed: %v\n%s", err, &s.log)
		}
		return public
	}

	s := newSite(t)
	writeLongMP3(t, s.path("media/example-show/pilot.mp3"), s.path("media/example-show/long.mp3"))
	s.write("media/chapters/long.json", `{"version": "1.2.0", "chapters": [{"startTime": 0, "title": "Start"}, {"startTime": 3600, "title": "One hour"}]}`)
	s.write("media/texts/long.srt", "1\n00:00:00,000 --> 00:00:05,000\nSynthetic words.\n")
	s.write("content/en/@example-show/episodes/long.md", "---\ntitle: A very long episode\ntype: podcast-episode\n"+
		"date: 2024-04-01T09:00:00+01:00\npodcast:\n  id: long\n  guid: browser-long\n"+
		fmt.Sprintf("  duration: %d\n  audio: example-show/long.mp3\n", longStated)+
		"  chapters: chapters/long.json\n  transcripts:\n    - source: texts/long.srt\n      language: en\n---\n"+longNotes("en"))
	s.write("content/ru/@example-show/episodes/long.md", "---\ntitle: Очень длинный выпуск с довольно длинным названием\n"+
		"type: podcast-episode\ndate: 2024-04-01T09:00:00+01:00\npodcast:\n  id: long\n---\n"+longNotes("ru"))
	// Another show with the same episode ID.
	dawn, err := os.ReadFile(s.path("media/field-notes/dawn.mp3"))
	if err != nil {
		t.Fatal(err)
	}
	s.write("media/field-notes/long.mp3", string(dawn))
	s.write("content/en/field-notes/episodes/long.md", "---\ntitle: A namesake\ntype: podcast-episode\n"+
		"date: 2024-04-02T09:00:00+01:00\npodcast:\n  id: long\n  guid: browser-namesake\n"+
		"  audio: field-notes/long.mp3\n---\nSynthetic notes.\n")
	return build(s, browserRadio), build(copySite(t, "exampleLocalSite"), browserShow)
}

// TestBrowser needs Docker, or Python with Playwright and its browsers.
func TestBrowser(t *testing.T) {
	if os.Getenv("PODCASTS_BROWSER_TEST") != "1" {
		t.Skip("set PODCASTS_BROWSER_TEST=1 or run \"make test-browser\"; it needs Docker and the image " + playwrightImage)
	}
	abs := func(name string) string {
		if name == "" {
			return ""
		}
		p, err := filepath.Abs(name)
		if err != nil {
			t.Fatal(err)
		}
		return p
	}
	python := os.Getenv("PODCASTS_BROWSER_PYTHON")
	library := abs(os.Getenv("PODCASTS_BROWSER_PYLIB"))
	shots := abs(os.Getenv("PODCASTS_BROWSER_SHOTS"))
	script := abs("testdata/browser/player.py")
	if shots != "" {
		if err := os.MkdirAll(shots, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	// container is the start of a "docker run" command.
	container := func(mounts ...string) []string {
		args := []string{"run", "--rm", "--init", "--network", "none", "--ipc=host",
			"--user", fmt.Sprintf("%d:%d", os.Getuid(), os.Getgid()), "-e", "HOME=/tmp", "-e", "PYTHONDONTWRITEBYTECODE=1"}
		if library != "" {
			args = append(args, "-e", "PYTHONPATH=/pylib", "-v", library+":/pylib:ro")
		}
		for _, m := range mounts {
			args = append(args, "-v", m)
		}
		return append(args, playwrightImage)
	}
	check := exec.Command("docker", append(container(), "python3", "-c", "import playwright")...)
	if python != "" {
		check = exec.Command(python, "-c", "import playwright")
	}
	if out, err := check.CombinedOutput(); err != nil {
		t.Fatalf("Playwright for Python cannot be imported: %v\n%s\n"+
			"The image has the browsers but not the package. Install it into a directory and name that:\n"+
			"  docker run --rm --user $(id -u):$(id -g) -e HOME=/tmp -v DIR:/out "+playwrightImage+" pip install --target /out 'playwright==1.66.*'\n"+
			"  PODCASTS_BROWSER_PYLIB=DIR make test-browser\n"+
			"Or set PODCASTS_BROWSER_PYTHON to an interpreter with Playwright and its browsers.", err, out)
	}

	radio, show := browserSites(t)
	// Each local process serves the same port, so they run one at a time.
	workers := 4
	if python != "" {
		workers = 1
	}
	slots := make(chan struct{}, workers)
	for _, engine := range []string{"chromium", "firefox"} {
		for _, group := range []string{"enhancement", "playback", "compact", "failures", "seeking", "layout", "links", "sharing",
			"progress", "finishing", "identity", "resume", "continuation"} {
			t.Run(engine+"/"+group, func(t *testing.T) {
				t.Parallel()
				slots <- struct{}{}
				defer func() { <-slots }()

				arguments := func(radio, show, shots string) []string {
					args := []string{"--radio", radio, "--show", show, "--engine", engine, "--group", group}
					if shots != "" {
						args = append(args, "--shots", shots)
					}
					return args
				}
				var command *exec.Cmd
				if python != "" {
					command = exec.Command(python, append([]string{script}, arguments(radio, show, shots)...)...)
				} else {
					mounts := []string{radio + ":/radio:ro", show + ":/show:ro", script + ":/player.py:ro"}
					inside := ""
					if shots != "" {
						mounts, inside = append(mounts, shots+":/shots"), "/shots"
					}
					args := append(container(mounts...), "timeout", "900", "python3", "/player.py")
					command = exec.Command("docker", append(args, arguments("/radio", "/show", inside)...)...)
				}
				out, err := command.CombinedOutput()
				io.WriteString(t.Output(), string(out))
				if err != nil {
					t.Errorf("the browser script failed: %v", err)
				}
			})
		}
	}
}
