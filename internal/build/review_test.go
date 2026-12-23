package build

import (
	"strings"
	"testing"
)

// Test against the real written files in the pinned Hugo version. Each
// collision has a control build that first proves the target path.
func TestReviewStaticAndBundleOwnership(t *testing.T) {
	for _, tc := range []struct{ name, source, target string }{
		{"translated page", "content/ru/posts/local/index-note.txt", "ru/posts/local/index-note.txt"},
		{"renamed sibling", "content/en/posts/local/other.txt", "posts/local/other.txt"},
		{"home", "content/en/pictures/note.txt", "pictures/note.txt"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			s := newSite(t)
			switch tc.name {
			case "translated page":
				s.page("content/en/posts/local/index.md", "title: English")
				s.page("content/ru/posts/local/index.md", "title: Russian")
			case "renamed sibling":
				s.page("content/en/posts/local/index.md", "title: Local\nresources: [{src: a.txt, name: notes}]")
				s.write("content/en/posts/local/a.txt", "renamed")
			}
			s.write(tc.source, "bundle")
			if got := tree(t, s.build())[tc.target]; got != "bundle" {
				t.Fatalf("control: check the actual Hugo output path for %s, got %q at %s", tc.source, got, tc.target)
			}
			s.write("static/"+tc.target, "different static bytes")
			_, err := Build(s.options())
			if err == nil {
				t.Fatalf("two writers silently accepted for %s", tc.target)
			}
			if !strings.Contains(err.Error(), tc.target) {
				t.Errorf("expected a collision diagnostic naming %s, got %v", tc.target, err)
			}
		})
	}
}

// Distinct language-specific resources with the same basename are allowed.
func TestReviewDistinctTranslationsDoNotConflict(t *testing.T) {
	s := newSite(t)
	for _, lang := range []string{"en", "ru"} {
		s.page("content/"+lang+"/posts/local/index.md", "title: "+lang)
		s.write("content/"+lang+"/posts/local/note.txt", lang)
	}
	out := tree(t, s.build())
	if out["posts/local/note.txt"] != "en" || out["ru/posts/local/note.txt"] != "ru" {
		t.Fatalf("unexpected localized outputs: en=%q ru=%q", out["posts/local/note.txt"], out["ru/posts/local/note.txt"])
	}
}
