package dissect

import (
	"encoding/binary"
	"encoding/json"
	"math"
	"reflect"
	"slices"
	"testing"

	"github.com/redraskal/r6-dissect/dissect/recformat"
	wire "github.com/redraskal/r6-dissect/dissect/wire"
)

// tenMsClock is a prep phase of 1 s from tick 100 and then an action phase, at 10 ms a tick.
func tenMsClock(actionTicks int) *msClock {
	c := newMsClock()
	c.observe(1, clockTok(fieldRoundTimer, 1))
	for i := 0; i <= 100; i++ {
		c.observe(uint32(100+i), clockTok(fieldRoundClockMs, uint32(1000-10*i)))
	}
	for i := 0; i <= actionTicks; i++ {
		c.observe(uint32(201+i), clockTok(fieldRoundClockMs, uint32(180000-10*i)))
	}
	return c
}

func moveTo(tick uint32, x float32) entityUpdate {
	b := []byte{0x80, 0x01}
	for _, v := range []float32{x, 2, 3, 0} {
		b = binary.LittleEndian.AppendUint32(b, math.Float32bits(v))
	}
	return entityUpdate{tick, b}
}

func times(s []PositionSample) (out [][2]float64) {
	for _, x := range s {
		out = append(out, [2]float64{float64(x.ElapsedMs), x.Pos[0]})
	}
	return out
}

func kinds(p *Positions) (out []string) {
	for _, w := range p.Warnings {
		out = append(out, w.Kind+":"+w.Username)
	}
	slices.Sort(out)
	return out
}

var pawnA, pawnB, pawnC = wire.HandleOf(0xF000000A), wire.HandleOf(0xF000000B), wire.HandleOf(0xF000000C)

// At most one sample per fifth of a second, the last state in it, on the timeline's clock:
// negative in prep, and nothing after the end.
func TestSampleTrack_RateAndEnd(t *testing.T) {
	c := tenMsClock(100)
	var ups []entityUpdate
	ups = append(ups, moveTo(50, -1)) // before the clock starts: its first moment
	for tick := uint32(100); tick < 300; tick++ {
		ups = append(ups, moveTo(tick, float32(tick)))
	}
	got := sampleTrack([]recformat.PawnChange{{Pawn: pawnA}}, map[wire.Handle][]entityUpdate{pawnA: ups}, c, 250)
	want := [][2]float64{{-810, 119}, {-610, 139}, {-410, 159}, {-210, 179}, {-10, 199}, {190, 220}, {390, 240}, {490, 250}}
	if !reflect.DeepEqual(times(got), want) {
		t.Errorf("got %v", times(got))
	}
	if got[0].Yaw != nil {
		t.Error("a yaw the replay never gave")
	}
}

// Skopos's track goes on from where her other shell stands, at the moment she moves to it.
func TestSampleTrack_Switch(t *testing.T) {
	c := tenMsClock(300)
	ups := map[wire.Handle][]entityUpdate{
		pawnA: {moveTo(210, 1), moveTo(260, 2), moveTo(320, 99)}, // 99: moved while she was away
		pawnB: {moveTo(205, 50), moveTo(330, 51)},
	}
	got := sampleTrack([]recformat.PawnChange{{Tick: 0, Pawn: pawnA}, {Tick: 300, Pawn: pawnB}}, ups, c, 400)
	if want := [][2]float64{{90, 1}, {590, 2}, {990, 50}, {1290, 51}}; !reflect.DeepEqual(times(got), want) {
		t.Errorf("got %v, want %v", times(got), want)
	}
	// a shell that never moves again still gives its place
	ups[pawnB] = ups[pawnB][:1]
	got = sampleTrack([]recformat.PawnChange{{Tick: 0, Pawn: pawnA}, {Tick: 300, Pawn: pawnB}}, ups, c, 400)
	if want := [][2]float64{{90, 1}, {590, 2}, {990, 50}}; !reflect.DeepEqual(times(got), want) {
		t.Errorf("got %v, want %v", times(got), want)
	}
}

// Match-2026-12-13_20-36-32 R04: the plant finished with 44.6 s left, so the timer went back up
// to 45 s and the elapsed time went back with it. Samples must stay in order.
func TestSampleTrack_ClockGoesBack(t *testing.T) {
	c := newMsClock()
	c.observe(1, clockTok(fieldRoundTimer, 179))
	// small steps near 45 s: a larger drop to it would be a plant
	for i, ms := range []uint32{179000, 100000, 46500, 45600, 44615, 44981, 44700, 44300} {
		c.observe(uint32(10*(i+1)), clockTok(fieldRoundClockMs, ms))
	}
	var ups []entityUpdate
	for i := 1; i <= 8; i++ {
		ups = append(ups, moveTo(uint32(10*i), float32(i)))
	}
	got := times(sampleTrack([]recformat.PawnChange{{Pawn: pawnA}}, map[wire.Handle][]entityUpdate{pawnA: ups}, c, 80))
	want := [][2]float64{{0, 1}, {79000, 2}, {132500, 3}, {133400, 4}, {134385, 7}, {134700, 8}}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("got %v, want %v", got, want)
	}
}

func assign(players []Player, by map[uint64][]recformat.PawnChange, spawns ...wire.Handle) (*Positions, [][]recformat.PawnChange) {
	p, set := newPositions(), map[wire.Handle]bool{}
	for _, h := range spawns {
		set[h] = true
	}
	return p, p.assignCharacters(players, by, set)
}

func one(h wire.Handle) []recformat.PawnChange { return []recformat.PawnChange{{Pawn: h}} }

func TestAssignCharacters(t *testing.T) {
	two := []recformat.PawnChange{{Pawn: pawnA}, {Tick: 9, Pawn: pawnB}}
	anna := Player{Username: "anna", accountID: 1, Operator: Ash}
	ben := Player{Username: "ben", accountID: 2, Operator: Ash}
	cleo := Player{Username: "cleo", accountID: 3, Operator: Ash}
	for name, tc := range map[string]struct {
		players []Player
		by      map[uint64][]recformat.PawnChange
		spawns  []wire.Handle
		pawns   [][]recformat.PawnChange
		status  []string
		warn    []string
	}{
		"each their own": {[]Player{anna, ben}, map[uint64][]recformat.PawnChange{1: one(pawnA), 2: one(pawnB)},
			[]wire.Handle{pawnA, pawnB}, [][]recformat.PawnChange{one(pawnA), one(pawnB)}, []string{"observed", "observed"}, nil},
		"by the header's id": {[]Player{{Username: "anna", ID: 1, Operator: Ash}}, map[uint64][]recformat.PawnChange{1: one(pawnA)},
			[]wire.Handle{pawnA}, [][]recformat.PawnChange{one(pawnA)}, []string{"observed"}, nil},
		"the last one left": {[]Player{anna, ben}, map[uint64][]recformat.PawnChange{1: one(pawnA)},
			[]wire.Handle{pawnA, pawnB}, [][]recformat.PawnChange{one(pawnA), one(pawnB)}, []string{"observed", "derived"},
			[]string{"derivedCharacter:ben"}},
		"two left are not guessed": {[]Player{anna, ben, cleo}, map[uint64][]recformat.PawnChange{1: one(pawnA)},
			[]wire.Handle{pawnA, pawnB, pawnC}, [][]recformat.PawnChange{one(pawnA), nil, nil}, []string{"observed", "missing", "missing"},
			[]string{"noCharacter:ben", "noCharacter:cleo"}},
		"shared is left out for both": {[]Player{anna, ben}, map[uint64][]recformat.PawnChange{1: one(pawnA), 2: one(pawnA)},
			[]wire.Handle{pawnA}, [][]recformat.PawnChange{nil, nil}, []string{"missing", "missing"},
			[]string{"sharedCharacter:anna", "sharedCharacter:ben"}},
		"disconnected": {[]Player{anna, {Username: "ben", accountID: 2, noOperatorRecord: true}}, map[uint64][]recformat.PawnChange{1: one(pawnA)},
			[]wire.Handle{pawnA, pawnB}, [][]recformat.PawnChange{one(pawnA), nil}, []string{"observed", "missing"},
			[]string{"disconnected:ben"}},
		"a hologram is not followed": {[]Player{{Username: "anna", accountID: 1, Operator: Iana}}, map[uint64][]recformat.PawnChange{1: two},
			[]wire.Handle{pawnA, pawnB}, [][]recformat.PawnChange{one(pawnA)}, []string{"observed"}, []string{"secondCharacter:anna"}},
		"Skopos is": {[]Player{{Username: "anna", accountID: 1, Operator: Skopos}}, map[uint64][]recformat.PawnChange{1: two},
			[]wire.Handle{pawnA, pawnB}, [][]recformat.PawnChange{two}, []string{"observed"}, nil},
	} {
		p, pawns := assign(tc.players, tc.by, tc.spawns...)
		var status []string
		for _, pl := range p.Players {
			status = append(status, pl.Status)
		}
		if !reflect.DeepEqual(pawns, tc.pawns) || !reflect.DeepEqual(status, tc.status) || !reflect.DeepEqual(kinds(p), tc.warn) {
			t.Errorf("%s: pawns %v, status %v, warnings %v", name, pawns, status, kinds(p))
		}
	}
}

// deathReader has a kill at 0.49 s of the action phase whose victim the feed calls "oldname".
func deathReader(dead ...int) (*Reader, *tickIndex) {
	idx := &tickIndex{first: 1, last: 400}
	for tick := uint32(1); tick < 400; tick++ {
		idx.spans = append(idx.spans, tickSpan{int(tick) * 10, int(tick)*10 + 10, tick})
	}
	r := &Reader{MatchFeedback: []MatchUpdate{
		{Type: Kill, Username: "ben", Target: "anna", Phase: ActionPhase, offset: 2300},
		{Type: Kill, Username: "ben", Target: "oldname", Phase: ActionPhase, offset: 2500},
	}}
	r.Header.Players = []Player{{Username: "anna"}, {Username: "ben"}, {Username: "newname"}, {Username: "dan"}}
	for _, i := range append([]int{0}, dead...) {
		r.healthTransitions = append(r.healthTransitions, healthTransition{player: i, state: healthStateDead, offset: 2490})
	}
	return r, idx
}

// Match-2026-12-12_01-54-26 R05 and R06: a renamed player dies under the old name.
func TestDeaths_RenamedPlayer(t *testing.T) {
	for name, tc := range map[string]struct {
		dead []int
		who  string
		warn []string
	}{
		"found by health":      {[]int{2}, "newname", []string{"derivedDeath:newname"}},
		"two could be it":      {[]int{2, 3}, "", []string{"unknownDeath:oldname"}},
		"nobody's health fits": {nil, "", []string{"unknownDeath:oldname"}},
	} {
		r, idx := deathReader(tc.dead...)
		p := newPositions()
		got := p.deaths(r, idx, tenMsClock(150))
		want := map[string]TrackEnd{"anna": {Tick: 230, ElapsedMs: 290, Reason: "death"}}
		if tc.who != "" {
			want[tc.who] = TrackEnd{Tick: 250, ElapsedMs: 490, Reason: "death"}
		}
		if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(kinds(p), tc.warn) {
			t.Errorf("%s: %v, warnings %v", name, got, kinds(p))
		}
	}
}

func TestWarnGapsAndClockStops(t *testing.T) {
	c := tenMsClock(300)
	p := newPositions()
	p.warnGaps([]uint32{50, 100, 130, 171, 180}, c) // 410 ms between 130 and 171
	if len(p.Warnings) != 1 || *p.Warnings[0].FromMs != -700 || *p.Warnings[0].ToMs != -290 {
		t.Errorf("gaps: %+v", p.Warnings)
	}

	// the clock reaches 0:00 and waits there while the plant finishes
	c = tenMsClock(17999)
	last := c.samples[len(c.samples)-1]
	c.observe(last.Tick+400, clockTok(fieldRoundClockMs, 45000))
	p = newPositions()
	p.StartMs, p.EndMs = -1000, 180000
	p.warnClockStops(c)
	if got := kinds(p); !reflect.DeepEqual(got, []string{"clockStopped:"}) {
		t.Errorf("clock stops: %+v", p.Warnings)
	}
}

func TestPositionSample_JSON(t *testing.T) {
	yaw := -12.5
	for want, s := range map[string]PositionSample{
		"[-10,1.5,2,3,null]":  {ElapsedMs: -10, Pos: [3]float64{1.5, 2, 3}},
		"[-10,1.5,2,3,-12.5]": {ElapsedMs: -10, Pos: [3]float64{1.5, 2, 3}, Yaw: &yaw},
	} {
		b, err := json.Marshal(s)
		if err != nil || string(b) != want {
			t.Errorf("%s %v, want %s", b, err, want)
		}
		var back PositionSample
		if err := json.Unmarshal(b, &back); err != nil || !reflect.DeepEqual(back, s) {
			t.Errorf("read back %+v %v", back, err)
		}
	}
}

// The account id is the one of this record, wherever it is after the profile id.
func TestAccountIDAfter(t *testing.T) {
	id := append(append([]byte{0x22}, accountIDProperty...), 0x2A, 1, 0, 0, 0, 0, 0, 0)
	pad := make([]byte, 300)
	for name, tc := range map[string]struct {
		b    []byte
		want uint64
	}{
		"right after":     {id, 298},
		"further on":      {slices.Concat(pad, id), 298},
		"without 0x22":    {slices.Concat(pad, id[1:]), 298},
		"too far":         {slices.Concat(pad, pad, id), 0},
		"the next record": {slices.Concat(pad, playerRecordPattern, id), 0},
		"cut short":       {id[:10], 0},
		"none":            {nil, 0},
	} {
		r := &Reader{b: tc.b}
		if got := r.accountIDAfter(0); got != tc.want || r.offset != 0 {
			t.Errorf("%s: got %d, want %d; offset %d", name, got, tc.want, r.offset)
		}
	}
}

func TestDropYaw(t *testing.T) {
	yaw := 90.0
	p, pl := newPositions(), PlayerTrack{Username: "anna", Samples: []PositionSample{{ElapsedMs: 1, Yaw: &yaw}, {ElapsedMs: 2}}}
	p.dropYaw(&pl)
	if pl.Samples[0].Yaw != nil || pl.Samples[1].Yaw != nil || !reflect.DeepEqual(kinds(p), []string{"noYaw:anna"}) {
		t.Errorf("%+v, warnings %v", pl.Samples, kinds(p))
	}
}

func TestPositions_NotEnabled(t *testing.T) {
	if _, err := (&Reader{}).Positions(); err != ErrPositionsDisabled {
		t.Error(err)
	}
}
