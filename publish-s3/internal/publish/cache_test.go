package publish

import "testing"

func TestCacheControl(t *testing.T) {
	const digest = "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	for _, tc := range []struct {
		key       string
		versioned bool
	}{
		{"01234567.mp3", true},
		{"shows/episode.01234567.mp3", true},
		{"shows/episode-012345678.mp3", true},
		{"shows/episode_0123456789abcdef_final.mp3", true},
		{"a-" + digest + ".mp3", true},
		{"episode.0123456.mp3", false},  // too short
		{"episode.12345678.mp3", false}, // not the start of the digest
		{"episode.01234568.mp3", false}, // another digest
		{"episode01234567.mp3", false},  // not a token of its own
		{"episode.01234567x.mp3", false},
		{"01234567/episode.mp3", false}, // only the directory
		{"episode.89ABCDEF.mp3", false},
		{"episode.mp3", false},
	} {
		want := stable
		if tc.versioned {
			want = versioned
		}
		if got := CacheControl(tc.key, digest); got != want {
			t.Errorf("CacheControl(%q) = %q", tc.key, got)
		}
	}
	if got := CacheControl("a.ABCDEF01.mp3", "abcdef01"+digest[8:]); got != stable {
		t.Errorf("an upper-case token matched: %q", got)
	}
}
