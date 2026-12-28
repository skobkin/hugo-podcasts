// Command fixtures generates the synthetic media of the example sites. The
// output is deterministic, so that the committed files can be checked.
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"maps"
	"os"
	"path/filepath"
	"slices"
)

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: go run ./internal/fixtures <example|local> <directory>")
		os.Exit(2)
	}
	if err := generate(os.Args[1], os.Args[2]); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}

// generate writes the fixtures of one site below dir and leaves other files
// alone.
func generate(site, dir string) error {
	files, err := fixtures(site)
	if err != nil {
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(files)) {
		target := filepath.Join(dir, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(target), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(target, files[name], 0o644); err != nil {
			return err
		}
	}
	return nil
}

// spec describes the files of one site by their slash-separated paths.
type spec struct {
	audio  map[string]string     // ID3 title
	frames map[string]int        // of audio files that last more than a second
	images map[string]color.RGBA // fill colour
	texts  map[string]string     // whole content
}

// The titles and colours keep the files distinct.
var specs = map[string]spec{
	"example": exampleSpec,
	"local":   localSpec,
}

var exampleSpec = spec{
	audio: map[string]string{
		"example-show/pilot.mp3":    "Synthetic pilot episode",
		"example-show/Part 1+2.mp3": "Synthetic parts one and two",
		"example-show/outtakes.mp3": "Synthetic outtakes",
		"example-show/trailer.mp3":  "Synthetic trailer",
		"example-show/teaser.mp3":   "Synthetic teaser",
		"field-notes/dawn.mp3":      "Synthetic dawn notes",
		"field-notes/dusk.mp3":      "Synthetic dusk notes",
		"private/unreleased.mp3":    "Synthetic unreleased draft",
		"private/scheduled.mp3":     "Synthetic scheduled episode",
		"private/retired.mp3":       "Synthetic retired episode",
		"private/unreferenced.mp3":  "Synthetic unreferenced file",
	},
	// About five seconds, for chapters that are seconds apart.
	frames: map[string]int{"example-show/Part 1+2.mp3": 192},
	images: map[string]color.RGBA{
		"images/example-show-cover.png":  {R: 0x1f, G: 0x6f, B: 0xb2, A: 0xff},
		"images/example-show-banner.png": {R: 0x2e, G: 0x8b, B: 0x57, A: 0xff},
		"images/field-notes-cover.png":   {R: 0xc8, G: 0x7f, B: 0x0a, A: 0xff},
		"images/bonus-cover.png":         {R: 0x8e, G: 0x44, B: 0xad, A: 0xff},
		"images/ada.png":                 {R: 0xc0, G: 0x39, B: 0x2b, A: 0xff},
	},
	texts: map[string]string{
		"texts/pilot.en.srt": `1
00:00:00,000 --> 00:00:00,400
This is a synthetic transcript.

2
00:00:00,400 --> 00:00:01,000
The audio is silent,
so these words are made up.
`,
		"texts/pilot.ru.srt": `1
00:00:00,000 --> 00:00:00,400
Это синтетическая расшифровка.

2
00:00:00,400 --> 00:00:01,000
Звука здесь нет,
поэтому эти слова выдуманы.
`,
		"texts/dawn.srt": `1
00:00:00,000 --> 00:00:00,500
Synthetic field notes at dawn.

2
00:00:00,500 --> 00:00:01,000
Nothing was recorded.
`,
		"chapters/pilot.json": `{
  "version": "1.2.0",
  "chapters": [
    {"startTime": 0, "title": "Synthetic introduction"},
    {"startTime": 0.5, "title": "Synthetic ending"}
  ]
}
`,
		"chapters/parts.json": `{
  "version": "1.2.0",
  "author": "Example Studio",
  "title": "Synthetic chapters of two parts",
  "chapters": [
    {"startTime": 0.5, "title": "Part one begins"},
    {"startTime": 1.2, "title": "Questions & <answers>"},
    {"startTime": 1.8, "title": "A page about it", "url": "https://example.org/notes", "img": "https://example.org/notes.png"},
    {"startTime": 2, "img": "https://example.org/marker.png", "toc": false},
    {"startTime": 2.4, "title": "Part two begins"},
    {"startTime": 2.9},
    {"startTime": 3.5, "endTime": 4, "title": "A short aside"},
    {"startTime": 4.2, "title": "Goodbye"}
  ]
}
`,
	},
}

var localSpec = spec{
	audio: map[string]string{
		"audio/pilot.mp3": "Synthetic local pilot",
		"audio/short.mp3": "Synthetic local short episode",
	},
	images: map[string]color.RGBA{
		"images/show-cover.png":  {R: 0x00, G: 0x80, B: 0x80, A: 0xff},
		"images/show-banner.png": {R: 0x55, G: 0x6b, B: 0x2f, A: 0xff},
		"images/pilot-cover.png": {R: 0x80, G: 0x00, B: 0x40, A: 0xff},
		"images/host.png":        {R: 0x46, G: 0x46, B: 0x8c, A: 0xff},
	},
	texts: map[string]string{
		"texts/pilot.vtt": `WEBVTT

00:00.000 --> 00:01.000
This local transcript is synthetic.
`,
		"texts/pilot.json": `{
  "version": "1.0.0",
  "segments": [
    {"startTime": 0, "endTime": 1, "body": "This local transcript is synthetic."}
  ]
}
`,
		"chapters/pilot.json": `{
  "version": "1.2.0",
  "chapters": [
    {"startTime": 0, "title": "Synthetic local chapter"}
  ]
}
`,
	},
}

// fixtures returns the content of every file of a site by its slash-separated
// path.
func fixtures(site string) (map[string][]byte, error) {
	s, ok := specs[site]
	if !ok {
		return nil, fmt.Errorf("unknown site %q", site)
	}
	files := map[string][]byte{}
	for name, title := range s.audio {
		frames, ok := s.frames[name]
		if !ok {
			frames = 39 // about a second
		}
		files[name] = silentMP3(title, frames)
	}
	for name, c := range s.images {
		b, err := solidPNG(c)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", name, err)
		}
		files[name] = b
	}
	for name, text := range s.texts {
		files[name] = []byte(text)
	}
	return files, nil
}

// silentMP3 returns an ID3v2.3 tag with a title, followed by frames of silent
// MPEG-1 Layer III audio: mono, 44.1 kHz, 32 kbit/s.
func silentMP3(title string, frames int) []byte {
	const (
		bitRate    = 32000
		sampleRate = 44100 // a frame has 1152 samples
	)

	// TIT2 body: encoding byte 0 (ISO-8859-1), then the ASCII title.
	text := append([]byte{0}, title...)
	frame := []byte("TIT2")
	frame = binary.BigEndian.AppendUint32(frame, uint32(len(text)))
	frame = append(frame, 0, 0)
	frame = append(frame, text...)

	n := len(frame) // the tag size uses 7 bits per byte
	out := []byte{'I', 'D', '3', 3, 0, 0, byte(n >> 21 & 0x7f), byte(n >> 14 & 0x7f), byte(n >> 7 & 0x7f), byte(n & 0x7f)}
	out = append(out, frame...)

	// A frame is 104.49 bytes on average, so some frames carry a padding byte.
	// All-zero side information and data decode to silence.
	remainder := 0
	for range frames {
		length, padding := 144*bitRate/sampleRate, 0
		if remainder += 144 * bitRate % sampleRate; remainder >= sampleRate {
			remainder -= sampleRate
			padding = 1
		}
		audio := make([]byte, length+padding)
		copy(audio, []byte{0xff, 0xfb, 0x10 | byte(padding<<1), 0xc0})
		out = append(out, audio...)
	}
	return out
}

func solidPNG(c color.RGBA) ([]byte, error) {
	const side = 32
	img := image.NewRGBA(image.Rect(0, 0, side, side))
	for y := range side {
		for x := range side {
			img.SetRGBA(x, y, c)
		}
	}
	// Compressed output may change between Go releases.
	encoder := png.Encoder{CompressionLevel: png.NoCompression}
	var b bytes.Buffer
	err := encoder.Encode(&b, img)
	return b.Bytes(), err
}
