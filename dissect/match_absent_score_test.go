package dissect

import (
	"encoding/json"
	"reflect"
	"testing"
)

// roundWith builds a read round with these players; scores gives the scoreboard rows that were
// read, by player index. A player missing from scores had no scoreboard row that round.
func roundWith(players []Player, scores map[int]uint32) *Reader {
	r := &Reader{Header: Header{Players: players}, lastPlayerScores: map[int]uint32{}}
	for i := range players {
		row := r.scoreboardRow(i)
		if s, ok := scores[i]; ok {
			row.Score = s
			r.lastPlayerScores[i] = s
		}
	}
	return r
}

// matchScores returns each round's score per player, as MatchReader's JSON gives them.
func matchScores(t *testing.T, m *MatchReader) []map[string]int {
	t.Helper()
	b, err := json.Marshal(m.Data())
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Rounds []struct {
			Stats []struct {
				Username string `json:"username"`
				Score    int    `json:"score"`
			} `json:"stats"`
		} `json:"rounds"`
	}
	if err := json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	var scores []map[string]int
	for _, r := range out.Rounds {
		s := map[string]int{}
		for _, p := range r.Stats {
			s[p.Username] = p.Score
		}
		scores = append(scores, s)
	}
	return scores
}

// A player who disconnected has no scoreboard row in the rounds they miss. Their cumulative score
// must not read as 0 there (a drop from 510): it stays at the last round's until a row restates it.
func TestMatchDataCarriesAbsentPlayersScore(t *testing.T) {
	here := Player{Username: "gone", Operator: Ash}
	absent := Player{Username: "gone", Operator: NoOperator, noOperatorRecord: true}
	other := Player{Username: "other", Operator: Ash}
	m := &MatchReader{rounds: []*Reader{
		roundWith([]Player{here, other}, map[int]uint32{0: 510, 1: 300}),
		roundWith([]Player{absent, other}, map[int]uint32{1: 400}),
		roundWith([]Player{absent, other}, map[int]uint32{0: 530, 1: 500}), // a row restates it
	}}
	want := []map[string]int{
		{"gone": 510, "other": 300},
		{"gone": 510, "other": 400},
		{"gone": 530, "other": 500},
	}
	if got := matchScores(t, m); !reflect.DeepEqual(got, want) {
		t.Fatalf("scores %v, want %v", got, want)
	}
}

// Only NoOperator players' missing rows are carried: a player with an operator and no scoreboard
// row keeps the 0 the round gives (for example a round forfeited in prep).
func TestMatchDataKeepsOtherMissingScores(t *testing.T) {
	p := Player{Username: "p", Operator: Ash}
	m := &MatchReader{rounds: []*Reader{
		roundWith([]Player{p}, map[int]uint32{0: 200}),
		roundWith([]Player{p}, nil),
	}}
	if got := matchScores(t, m)[1]["p"]; got != 0 {
		t.Fatalf("score %d, want 0", got)
	}
}
