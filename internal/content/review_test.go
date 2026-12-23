package content_test

import "testing"

// Different shows may use the same content path under separate language
// roots. Explicit translation keys keep them unrelated. Their public pages
// and feed URLs are distinct. Swapping IDs must not change parentage.
func TestReviewShowOwnershipAcrossLanguages(t *testing.T) {
	for _, ids := range [][2]string{{"alpha", "zulu"}, {"zulu", "alpha"}} {
		t.Run(ids[0], func(t *testing.T) {
			s := newSite(t)
			s.show("/radio", "en", `{"id":"`+ids[0]+`","author":"One"}`).TranslationKey = "show-en"
			s.show("/radio", "ru", `{"id":"`+ids[1]+`","author":"Two"}`).TranslationKey = "show-ru"
			s.episode("/radio/one", "en", ep("one", ""))
			s.episode("/radio/two", "ru", ep("two", ""))
			got := s.resolve().Catalog
			for _, tc := range []struct{ page, want string }{
				{"en:/radio/one", ids[0]},
				{"ru:/radio/two", ids[1]},
			} {
				if actual := got.Pages[tc.page].Show; actual != tc.want {
					t.Errorf("%s belongs to %q, want %q", tc.page, actual, tc.want)
				}
			}
		})
	}
}
