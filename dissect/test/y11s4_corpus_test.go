package test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"github.com/redraskal/r6-dissect/dissect"
)

// Tests on Y11S4 (Y11S4_Alpha05, code version 10050079) rounds from the macro-siege corpus. Those
// replays are real players' data, so they are never committed: set R6_DISSECT_CORPUS to a folder
// holding the named match folders (macro-siege keeps them in its fixtures/). A test skips when
// its match is not there.

// corpusRound opens <R6_DISSECT_CORPUS>/<match>/<match>-R<nn>.rec and reads it.
func corpusRound(t *testing.T, match string, round int) *dissect.Reader {
	t.Helper()
	root := os.Getenv("R6_DISSECT_CORPUS")
	if root == "" {
		t.Skip("R6_DISSECT_CORPUS not set")
	}
	path := filepath.Join(root, match, match+"-R"+twoDigits(round)+".rec")
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		t.Skipf("%s not in the corpus", filepath.Base(path))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := dissect.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Read(); !dissect.Ok(err) {
		t.Fatal(err)
	}
	return r
}

func twoDigits(n int) string {
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
}

// Late in these rounds a player already in the round is sent again as a record with an empty
// username and no operator block. readPlayer used to Seek to EOF on it and leave a warning.
func TestY11S4_ReconnectRecordLeavesNoWarning(t *testing.T) {
	for _, tc := range []struct {
		match string
		round int
	}{
		{"Match-2026-12-11_20-08-43-19900", 5},
		{"Match-2026-12-11_20-08-43-19900", 7},
		{"Match-2026-12-11_21-06-44-38020", 4},
		{"Match-2026-12-12_01-54-26-50592", 4},
		{"Match-2026-12-12_19-36-06-44260", 4},
		{"Match-2026-12-13_15-42-30-22760", 3},
		{"Match-2026-12-13_17-42-31-31128", 3},
		{"Match-2026-12-13_21-26-56-31128", 4},
		{"Match-2026-12-13_21-54-36-31128", 3},
	} {
		t.Run(tc.match+"-R"+twoDigits(tc.round), func(t *testing.T) {
			r := corpusRound(t, tc.match, tc.round)
			if len(r.Warnings) != 0 {
				t.Errorf("warnings: %+v", r.Warnings)
			}
		})
	}
}

// In these rounds a player who disconnected and did not come back is sent with operator 0.
// readPlayer used to treat that as an empty slot and drop them, so the round had fewer than 10
// players. They are now kept as NoOperator. before is the player count the old reader gave.
func TestY11S4_DisconnectedPlayersAreKept(t *testing.T) {
	for _, tc := range []struct {
		match  string
		round  int
		before int
	}{
		{"Match-2026-12-10_23-18-16-26548", 4, 9},
		{"Match-2026-12-10_23-18-16-26548", 5, 9},
		{"Match-2026-12-11_16-08-37-2160", 2, 9},
		{"Match-2026-12-11_16-36-15-2160", 4, 9},
		{"Match-2026-12-11_16-36-15-2160", 5, 9},
		{"Match-2026-12-11_20-08-43-19900", 4, 9},
		{"Match-2026-12-11_20-08-43-19900", 5, 9},
		{"Match-2026-12-11_20-08-43-19900", 7, 9},
		{"Match-2026-12-11_21-17-55-19900", 5, 9},
		{"Match-2026-12-11_21-17-55-19900", 6, 9},
		{"Match-2026-12-11_21-17-55-19900", 7, 9},
		{"Match-2026-12-11_21-17-55-19900", 8, 9},
		{"Match-2026-12-11_21-17-55-19900", 9, 9},
		{"Match-2026-12-11_22-07-31-13540", 5, 9},
		{"Match-2026-12-11_22-07-31-13540", 6, 9},
		{"Match-2026-12-11_23-17-56-50592", 5, 9},
		{"Match-2026-12-11_23-17-56-50592", 6, 9},
		{"Match-2026-12-11_23-17-56-50592", 7, 9},
		{"Match-2026-12-11_23-17-56-50592", 8, 9},
		{"Match-2026-12-11_23-17-56-50592", 9, 9},
		{"Match-2026-12-12_13-25-30-10088", 1, 9},
		{"Match-2026-12-12_14-45-36-14324", 2, 9},
		{"Match-2026-12-12_19-36-06-44260", 4, 9},
		{"Match-2026-12-13_15-42-30-22760", 3, 9},
		{"Match-2026-12-13_17-42-31-31128", 3, 9},
		{"Match-2026-12-13_21-18-33-31128", 1, 9},
		{"Match-2026-12-13_21-18-33-31128", 2, 8},
		{"Match-2026-12-13_21-26-56-31128", 4, 9},
	} {
		t.Run(tc.match+"-R"+twoDigits(tc.round), func(t *testing.T) {
			r := corpusRound(t, tc.match, tc.round)
			if n := len(r.Header.Players); n != 10 {
				t.Errorf("got %d players, want 10", n)
			}
			noOp := 0
			for _, p := range r.Header.Players {
				if p.Operator == dissect.NoOperator {
					noOp++
					if p.ProfileID == "" || len(p.DissectID) != 4 {
						t.Errorf("NoOperator player without ids: profile %q, DissectID %x", p.ProfileID, p.DissectID)
					}
				}
			}
			if want := 10 - tc.before; noOp != want {
				t.Errorf("got %d NoOperator players, want %d", noOp, want)
			}
			if len(r.Warnings) != 0 {
				t.Errorf("warnings: %+v", r.Warnings)
			}
		})
	}
}

// This Quick Match round also has operator-0 records for players joining in progress, which have
// no id marker before their profile id. They stay empty slots: reading them as players ran a
// Seek to EOF on one and gave another the DissectID of a later record.
func TestY11S4_JoinInProgressRecordsStayEmpty(t *testing.T) {
	r := corpusRound(t, "Match-2026-12-12_13-25-30-10088", 1)
	if len(r.Warnings) != 0 {
		t.Errorf("warnings: %+v", r.Warnings)
	}
	if n := len(r.Header.Players); n != 10 {
		t.Errorf("got %d players, want 10", n)
	}
}

// A teamkill took a player's score below zero in these rounds; it came out as 4294967226.
func TestY11S4_NegativeScoreIsSigned(t *testing.T) {
	for _, round := range []int{1, 2} {
		t.Run("R"+twoDigits(round), func(t *testing.T) {
			r := corpusRound(t, "Match-2026-12-11_14-19-33-2160", round)
			negative := false
			for _, s := range r.PlayerStats() {
				if s.Score > 1<<20 {
					t.Errorf("%d is not a plausible score", s.Score)
				}
				negative = negative || s.Score < 0
			}
			if !negative {
				t.Error("no negative score")
			}
		})
	}
}

// These matches are on map IDs the reader did not know (Map(<id>) in the output). The maps were
// told apart by their sites and spawns.
func TestY11S4_NewMapIDs(t *testing.T) {
	for _, tc := range []struct {
		match string
		want  dissect.Map
	}{
		{"Match-2026-12-11_16-36-15-2160", dissect.OutbackY10},
		{"Match-2026-12-12_13-25-30-10088", dissect.YachtY10},
		{"Match-2026-12-12_19-12-38-44260", dissect.OutbackY10},
		{"Match-2026-12-12_23-23-56-5196", dissect.OregonY10},
		{"Match-2026-12-13_13-21-09-7312", dissect.OregonY10},
		{"Match-2026-12-13_16-09-49-22760", dissect.OutbackY10},
		{"Match-2026-12-13_16-45-34-22760", dissect.OregonY10},
		{"Match-2026-12-13_18-09-50-31128", dissect.OutbackY10},
		{"Match-2026-12-13_18-45-35-31128", dissect.OregonY10},
		{"Match-2026-12-13_21-54-36-31128", dissect.OregonY10},
	} {
		t.Run(tc.match, func(t *testing.T) {
			r := corpusRound(t, tc.match, 1)
			if r.Header.Map != tc.want || !r.Header.Map.Known() {
				t.Errorf("map %v (known %v), want %v", r.Header.Map, r.Header.Map.Known(), tc.want)
			}
		})
	}
}

// In this match one player's record leaves the username field empty. The player was dropped, so
// every round had 9 players and the kill feed named someone who was not on the roster.
// The user identified these two games from one session: the Lair game was Ranked Solo/Duo and
// the Calypso Casino game Ranked Flex. Their headers differ only in map and match type.
func TestY11S4_RankedQueuesHaveDistinctMatchTypes(t *testing.T) {
	for _, tc := range []struct {
		match string
		want  dissect.MatchType
	}{
		{"Match-2026-12-13_21-09-22-16216", dissect.RankedSoloDuo},
		{"Match-2026-12-13_21-53-19-16216", dissect.Ranked},
	} {
		t.Run(tc.match, func(t *testing.T) {
			r := corpusRound(t, tc.match, 1)
			if r.Header.MatchType != tc.want {
				t.Errorf("match type %v, want %v", r.Header.MatchType, tc.want)
			}
		})
	}
}

func TestY11S4_EmptyUsernameFieldIsNamed(t *testing.T) {
	for round := 1; round <= 8; round++ {
		t.Run("R"+twoDigits(round), func(t *testing.T) {
			r := corpusRound(t, "Match-2026-12-13_16-09-49-22760", round)
			if n := len(r.Header.Players); n != 10 {
				t.Errorf("got %d players, want 10", n)
			}
			roster := map[string]bool{}
			for _, p := range r.Header.Players {
				if p.Username == "" {
					t.Error("a player has no username")
				}
				roster[p.Username] = true
			}
			for _, u := range r.MatchFeedback {
				if u.Type != dissect.Kill {
					continue
				}
				if !roster[u.Username] || !roster[u.Target] {
					t.Errorf("kill at %s names a player not on the roster", u.Time)
				}
			}
		})
	}
}

// In these matches a player disconnected and has no scoreboard row in a round they missed. Their
// cumulative score came out as 0 there, a drop from the round before.
func TestY11S4_AbsentPlayersScoreDoesNotDrop(t *testing.T) {
	root := os.Getenv("R6_DISSECT_CORPUS")
	if root == "" {
		t.Skip("R6_DISSECT_CORPUS not set")
	}
	for _, match := range []string{
		"Match-2026-12-11_16-36-15-2160",
		"Match-2026-12-11_20-08-43-19900",
		"Match-2026-12-11_21-17-55-19900",
		"Match-2026-12-11_23-17-56-50592",
	} {
		t.Run(match, func(t *testing.T) {
			dir := filepath.Join(root, match)
			if _, err := os.Stat(dir); os.IsNotExist(err) {
				t.Skipf("%s not in the corpus", match)
			}
			var out struct {
				Rounds []struct {
					Stats []struct {
						Username string `json:"username"`
						Score    int    `json:"score"`
					} `json:"stats"`
				} `json:"rounds"`
			}
			if err := json.Unmarshal(readMatchJSON(t, dir), &out); err != nil {
				t.Fatal(err)
			}
			prev := map[string]int{}
			for i, r := range out.Rounds {
				for _, s := range r.Stats {
					if p, ok := prev[s.Username]; ok && s.Score < p {
						t.Errorf("round %d: a score went down %d -> %d", i+1, p, s.Score)
					}
					prev[s.Username] = s.Score
				}
			}
		})
	}
}
