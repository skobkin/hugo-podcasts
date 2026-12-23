package media

import (
	"crypto/sha256"
	"encoding/hex"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestCheckPath(t *testing.T) {
	for _, p := range []string{
		"a.mp3", "sample/Part 1+2.mp3", "100% #1?.mp3", "a%20b.mp3", "подкаст/й.mp3", "日本/ガ.srt", "한국.srt", ".hidden", "a..b/c",
	} {
		if err := CheckPath(p); err != nil {
			t.Errorf("CheckPath(%q) = %v, want nil", p, err)
		}
	}
	for name, p := range map[string]string{
		"empty": "", "absolute": "/etc/passwd", "traversal": "../a", "inner traversal": "a/../../b", "dot": "./a",
		"double slash": "a//b", "trailing slash": "a/", "backslash": `a\b`, "NUL": "a\x00b", "newline": "a\nb",
		"invalid UTF-8": "a\xff", "NFD e": "cafe\u0301.mp3", "NFD kana": "カ\u3099.mp3", "NFD hangul": "\u1112\u1161\u11ab.mp3",
		"leading space": "a/ b", "trailing space": "a /b", "too long": strings.Repeat("a", 1025),
	} {
		if err := CheckPath(p); err == nil {
			t.Errorf("%s: CheckPath(%q) = nil, want an error", name, p)
		}
	}
}

// TestNormalization includes characters outside the combining diacritical marks
// that still have a composed form, and sequences that have none.
func TestNormalization(t *testing.T) {
	for in, want := range map[string]string{
		"cafe\u0301.mp3":     "caf\u00e9.mp3",
		"\u212b.mp3":         "\u00c5.mp3",       // Angstrom sign
		"\u0928\u093c.mp3":   "\u0929.mp3",       // Devanagari nukta
		"a\u0301\u0323.mp3":  "\u1ea1\u0301.mp3", // marks in another order
		"\u043c\u0430\u0301": "\u043c\u0430\u0301",
		"\u1100\u1161/x":     "\uac00/x",
	} {
		if got := Normalize(in); got != want {
			t.Errorf("Normalize(%+q) = %+q, want %+q", in, got, want)
		}
		if err := CheckSource(in); err != nil {
			t.Errorf("CheckSource(%+q) = %v", in, err)
		}
		if err := CheckPath(in); (err == nil) != (in == want) {
			t.Errorf("CheckPath(%+q) = %v", in, err)
		}
		if FoldPath(in) != FoldPath(strings.ToUpper(want)) {
			t.Errorf("%+q and its composed upper-case form should fold to one value", in)
		}
	}
	if CheckSource("../a") == nil || CheckSource("a\x00") == nil {
		t.Error("CheckSource accepts an unsafe path")
	}
}

func TestFoldPath(t *testing.T) {
	for _, pair := range [][2]string{{"A/b.MP3", "a/B.mp3"}, {"ПОДКАСТ", "подкаст"}, {"Σ", "ς"}, {"I", "i"}} {
		if FoldPath(pair[0]) != FoldPath(pair[1]) {
			t.Errorf("%q and %q should fold to the same value", pair[0], pair[1])
		}
	}
	// Turkish dotted and dotless i are distinct letters in every locale.
	if FoldPath("ı") == FoldPath("i") || FoldPath("é") == FoldPath("e") {
		t.Error("distinct letters must not fold together")
	}
}

func TestPublicURL(t *testing.T) {
	for _, tc := range []struct{ base, path, want string }{
		{"https://site.example.org/radio/", "texts/one.srt", "https://site.example.org/radio/texts/one.srt"},
		{"https://media.example.org/", "shows/sample/Part 1+2.mp3", "https://media.example.org/shows/sample/Part%201%2B2.mp3"},
		{"https://media.example.org", "a.mp3", "https://media.example.org/a.mp3"},
		{"https://media.example.org/", "100% #1?.mp3", "https://media.example.org/100%25%20%231%3F.mp3"},
		{"https://media.example.org/", "a%20b.mp3", "https://media.example.org/a%2520b.mp3"},
		{"https://media.example.org/", "é/Й.mp3", "https://media.example.org/%C3%A9/%D0%99.mp3"},
		{"https://site.example.org/", "@show/feed.xml", "https://site.example.org/@show/feed.xml"},
	} {
		if got := PublicURL(tc.base, tc.path); got != tc.want {
			t.Errorf("PublicURL(%q, %q) = %q, want %q", tc.base, tc.path, got, tc.want)
		}
	}
}

func TestJoinPrefix(t *testing.T) {
	for _, tc := range [][3]string{{"", "a", "a"}, {"shows", "a", "shows/a"}, {"shows/", "a", "shows/a"}} {
		if got := JoinPrefix(tc[0], tc[1]); got != tc[2] {
			t.Errorf("JoinPrefix(%q, %q) = %q, want %q", tc[0], tc[1], got, tc[2])
		}
	}
}

func TestCheckURLs(t *testing.T) {
	const secret = "hunter2"
	for u, valid := range map[string]bool{
		"https://site.example.org/radio/": true, "http://localhost:1313/": true,
		"https://site.example.org/?x=1": false, "https://site.example.org/#x": false,
		"/radio/": false, "": false, "//site.example.org/": false, "https://user:" + secret + "@site.example.org/": false,
	} {
		if err := CheckSiteBase(u); (err == nil) != valid {
			t.Errorf("CheckSiteBase(%q) = %v", u, err)
		}
	}
	for _, u := range []string{"https://media.example.org/", "https://media.example.org/podcasts"} {
		if err := CheckPublicBase(u); err != nil {
			t.Errorf("CheckPublicBase(%q) = %v", u, err)
		}
	}
	for _, u := range []string{
		"", "media.example.org", "http://media.example.org/", "https://user:" + secret + "@media.example.org/",
		"https://media.example.org/?token=" + secret, "https://media.example.org/#x", "s3://bucket/", "https:///x",
		"https://account." + "r2.cloudflarestorage.com/bucket",
	} {
		err := CheckPublicBase(u)
		if err == nil {
			t.Errorf("CheckPublicBase(%q) = nil, want an error", u)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("error repeats a secret: %v", err)
		}
	}
	for _, u := range []string{
		"http://old.example.org/a%20b.mp3", "https://site.example.org/radio/audio/old-name.mp3?source=feed&x=1", "https://example.org/a+b.mp3",
	} {
		if err := CheckLink(u); err != nil {
			t.Errorf("CheckLink(%q) = %v", u, err)
		}
	}
	for _, u := range []string{
		"/audio/a.mp3", "javascript:alert(1)", "https://example.org/a b.mp3", "https://example.org/é.mp3", "https://example.org/%zz",
		"https://user:" + secret + "@example.org/", "https://example.org/a.mp3?X-Amz-Signature=" + secret,
	} {
		err := CheckLink(u)
		if err == nil {
			t.Errorf("CheckLink(%q) = nil, want an error", u)
		} else if strings.Contains(err.Error(), secret) {
			t.Errorf("error repeats a secret: %v", err)
		}
	}
}

func TestCheckURI(t *testing.T) {
	for u, valid := range map[string]bool{
		"https://social.example.net/@show/1": true, "at://did:plc:abc/post/3k": true, "urn:example:thread": true,
		"": false, "no-scheme": false, "at:": false, "urn:example:a b": false, "https:///x": false,
		"https://user:secret@social.example.net/1": false, "https://social.example.net/1?X-Amz-Signature=1": false,
	} {
		if err := CheckURI(u); (err == nil) != valid {
			t.Errorf("CheckURI(%q) = %v", u, err)
		}
	}
}

func TestType(t *testing.T) {
	for _, tc := range []struct {
		kind         Kind
		format, want string
	}{
		{Audio, "mp3", "audio/mpeg"},
		{Transcript, "srt", "application/x-subrip"},
		{Transcript, "json", "application/json"},
		{Chapters, "json", "application/json+chapters"},
		{Image, "png", "image/png"},
	} {
		if got, err := Type(tc.kind, tc.format); err != nil || got != tc.want {
			t.Errorf("Type(%s, %s) = %q, %v; want %q", tc.kind, tc.format, got, err, tc.want)
		}
	}
	if _, err := Type(Audio, "json"); err == nil {
		t.Error("JSON must not be accepted as audio")
	}
}

func TestInspect(t *testing.T) {
	dir := t.TempDir()
	write := func(name, body string) {
		t.Helper()
		name = filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(name), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	large := strings.Repeat("0123456789abcdef", 100_000)
	write("media/large.mp3", large)
	write("media/one.srt", "1")
	write("media/two.srt", "2")
	write("media/empty.srt", "")
	write("media/fake.png", "plain text")
	write("private/secret.srt", "secret")
	for link, target := range map[string]string{
		"media/inside.srt":  "one.srt",
		"media/escape.srt":  "../private/secret.srt",
		"media/linkdir":     "../private",
		"media/private.srt": filepath.Join(dir, "private/secret.srt"),
	} {
		if err := os.Symlink(target, filepath.Join(dir, link)); err != nil {
			t.Fatal(err)
		}
	}
	root, err := os.OpenRoot(filepath.Join(dir, "media"))
	if err != nil {
		t.Fatal(err)
	}
	defer root.Close()

	sum := sha256.Sum256([]byte(large))
	info, err := Inspect(root, "large.mp3", "audio/mpeg")
	if err != nil || info.Size != int64(len(large)) || info.Digest != hex.EncodeToString(sum[:]) {
		t.Errorf("Inspect(large.mp3) = %+v, %v", info, err)
	}
	one, _ := Inspect(root, "one.srt", "application/x-subrip")
	two, _ := Inspect(root, "two.srt", "application/x-subrip")
	if one.Size != two.Size || one.Digest == two.Digest {
		t.Error("a same-size change must change the digest")
	}
	if inside, err := Inspect(root, "inside.srt", "application/x-subrip"); err != nil || inside != one {
		t.Errorf("a symlink within the root should work, got %+v, %v", inside, err)
	}
	for _, name := range []string{"missing.srt", "empty.srt", "escape.srt", "linkdir/secret.srt", "private.srt", "linkdir", "."} {
		_, err := Inspect(root, name, "application/x-subrip")
		if err == nil {
			t.Errorf("Inspect(%q) should fail", name)
		} else if strings.Contains(err.Error(), dir) {
			t.Errorf("error leaks an absolute path: %v", err)
		}
	}
	if _, err := Inspect(root, "fake.png", "image/png"); err == nil {
		t.Error("text must not be accepted as a PNG image")
	}
}
