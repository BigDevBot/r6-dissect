package dissect

import "testing"

// Y11S4 splits Ranked into two queues: ID 2 keeps the Ranked name (Ranked Flex there, and the
// only Ranked queue in earlier seasons) and ID 22 is Ranked Solo/Duo.
func TestMatchTypeNames(t *testing.T) {
	for _, tc := range []struct {
		id   MatchType
		want string
	}{
		{2, "Ranked"},
		{9, "Unranked"},
		{22, "RankedSoloDuo"},
		{23, "MatchType(23)"},
	} {
		if got := tc.id.String(); got != tc.want {
			t.Errorf("MatchType(%d).String() = %q, want %q", int(tc.id), got, tc.want)
		}
	}
}
