package routes

import (
	"strings"
	"testing"
)

func TestOutputFile(t *testing.T) {
	for in, want := range map[string]string{
		"": "index.html", "/": "index.html", "x/": "x/index.html", "/x//": "x/index.html", "x/index.html": "x/index.html",
		"@show/feed.xml": "@show/feed.xml", "a/../b/": "b/index.html", "legacy.html": "legacy.html",
	} {
		if got := OutputFile(in); got != want {
			t.Errorf("OutputFile(%q) = %q, want %q", in, got, want)
		}
	}
	for in, want := range map[string]string{
		"/old/one": "old/one/index.html", "/old/": "old/index.html", "/old.html": "old.html", "/old.htm": "old.htm", "/a.txt": "a.txt/index.html",
	} {
		if got := AliasFile(in); got != want {
			t.Errorf("AliasFile(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestResourceDir(t *testing.T) {
	for in, want := range map[string]string{
		"index.html": ".", "x/index.html": "x", "x/y.html": "x/y", "x/y.z.html": "x/y.z",
	} {
		if got := ResourceDir(in); got != want {
			t.Errorf("ResourceDir(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestRelative(t *testing.T) {
	const base = "https://site.example.org/radio/"
	for in, want := range map[string]string{
		"https://site.example.org/radio/":                 "",
		"https://site.example.org/radio/@show/":           "@show/",
		"https://site.example.org/radio/%D0%B9/a%20b.mp3": "й/a b.mp3",
	} {
		if got, ok := Relative(base, in); !ok || got != want {
			t.Errorf("Relative(%q) = %q, %v; want %q", in, got, ok, want)
		}
	}
	for _, in := range []string{"https://site.example.org/other/", "https://other.example.org/radio/", "http://site.example.org/radio/"} {
		if got, ok := Relative(base, in); ok {
			t.Errorf("Relative(%q) = %q, want no result", in, got)
		}
	}
	if got, ok := RelativePath(base, "/radio/With Space/É"); !ok || got != "With Space/É" {
		t.Errorf("RelativePath = %q, %v", got, ok)
	}
	if got, ok := RelativePath(base, "/radiostation/"); ok {
		t.Errorf("RelativePath = %q, want no result", got)
	}
	if got, ok := Relative("https://site.example.org", "https://site.example.org/x/"); !ok || got != "x/" {
		t.Errorf("a base without a trailing slash: got %q, %v", got, ok)
	}
}

func TestConflicts(t *testing.T) {
	page := func(p string) Claim { return Claim{Path: p, Owner: "page " + p} }
	podcast := func(p string) Claim { return Claim{Path: p, Owner: "podcast " + p, Podcast: true} }
	for name, tc := range map[string]struct {
		claims []Claim
		want   []string // substrings of the single message; nil means no conflict
	}{
		"distinct":             {[]Claim{page("a/index.html"), podcast("b/index.html"), podcast("a/b/index.html")}, nil},
		"same file":            {[]Claim{page("a/index.html"), podcast("a/index.html")}, []string{`"/a/index.html"`, "page a/index.html", "podcast a/index.html"}},
		"case with podcast":    {[]Claim{page("A/x.png"), podcast("a/x.png")}, []string{"letter case", "page A/x.png", "podcast a/x.png"}},
		"case without podcast": {[]Claim{page("A/x.png"), page("a/x.png")}, nil},
		"file and directory by case without podcast": {[]Claim{page("LICENSE"), page("license/index.html")}, nil},
		"file and directory by case with podcast":    {[]Claim{page("SHOW"), page("show/a.html"), podcast("show/index.html")}, []string{`"/SHOW"`, "needs a directory", "podcast show/index.html"}},
		"file and directory":                         {[]Claim{podcast("a"), page("a/index.html")}, []string{`"/a"`, "needs a directory", "page a/index.html"}},
		"file and deep directory":                    {[]Claim{page("x/y/z/index.html"), podcast("x/y")}, []string{`"/x/y"`, "needs a directory"}},
		"similar names, no parent":                   {[]Claim{podcast("a.b"), page("a.bc/index.html"), page("a/index.html")}, nil},
	} {
		t.Run(name, func(t *testing.T) {
			got := Conflicts(tc.claims)
			if tc.want == nil {
				if len(got) != 0 {
					t.Fatalf("unexpected conflicts: %q", got)
				}
				return
			}
			if len(got) != 1 {
				t.Fatalf("got %d messages %q, want one", len(got), got)
			}
			for _, s := range tc.want {
				if !strings.Contains(got[0], s) {
					t.Errorf("message %q does not mention %q", got[0], s)
				}
			}
		})
	}
}
