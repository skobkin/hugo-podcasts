package media

import "testing"

// Cyrillic small a followed by a stress mark is already NFC.
// No precomposed character exists for this sequence.
func TestReviewValidNFCWithStress(t *testing.T) {
	if err := CheckPath("audio/ма\u0301ма.mp3"); err != nil {
		t.Errorf("valid NFC filename rejected: %v", err)
	}
}
