package filesystem

import "testing"

func TestOutputSlotsRespectDirectoryCasePolicy(t *testing.T) {
	folded := outputNames{fold: true}
	exact := outputNames{}
	for _, pair := range [][2]string{{"Movie.mp4", "movie.MP4"}, {"Café.mp4", "CAFE\u0301.mp4"}, {"Straße", "STRASSE"}} {
		if folded.slot("dir", pair[0]) != folded.slot("dir", pair[1]) {
			t.Errorf("folded slots differ for %q and %q", pair[0], pair[1])
		}
		if exact.slot("dir", pair[0]) == exact.slot("dir", pair[1]) {
			t.Errorf("case-sensitive slots collide for %q and %q", pair[0], pair[1])
		}
	}
}
