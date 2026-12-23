package inventory_test

import (
	"strings"
	"testing"
)

// Two different recordings cannot be served at a single enclosure URL.
// These cases have distinct storage destinations and distinct episode GUIDs.
func TestReviewAmbiguousMediaURL(t *testing.T) {
	for _, tc := range []struct{ name, settings, a, b string }{
		{
			"two legacy URLs",
			`{}`,
			`{"source":"a.mp3","legacyURL":"https://old.example.org/show.mp3"}`,
			`{"source":"b.mp3","legacyURL":"https://old.example.org/show.mp3"}`,
		},
		{
			"legacy equals public",
			`{}`,
			`{"source":"a.mp3","legacyURL":"https://site.example.org/radio/b.mp3"}`,
			`{"source":"b.mp3"}`,
		},
		{
			"local and S3 converge",
			`{"media":{"s3":{"publicBaseURL":"https://site.example.org/radio/"}}}`,
			`{"source":"a.mp3","destination":"shared.mp3","mode":"local"}`,
			`{"source":"b.mp3","destination":"shared.mp3","mode":"s3"}`,
		},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := newFixture(t, tc.settings)
			f.write("media/a.mp3", "first recording")
			f.write("media/b.mp3", "second recording")
			f.episode("a", `"audio":`+tc.a)
			f.episode("b", `"audio":`+tc.b)
			inv, _, err := f.build()
			if err == nil {
				t.Fatalf("accepted two distinct recordings at one URL: %+v", inv)
			}
			for _, ref := range []string{audioRef, "episode/s/b/audio"} {
				if !strings.Contains(err.Error(), ref) {
					t.Errorf("missing conflicting owner %q in %v", ref, err)
				}
			}
		})
	}
}
