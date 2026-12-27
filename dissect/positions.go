package dissect

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strings"

	"github.com/redraskal/r6-dissect/dissect/recformat"
	wire "github.com/redraskal/r6-dissect/dissect/wire"
)

// PositionsHz is the most position samples kept per player and per second.
const PositionsHz = 5

const positionsBinMs = 1000 / PositionsHz

// maxPositionGapMs is how long the replay may go without any entity update before it is
// reported as a gap. Over 348 real rounds the next one came within 0.1 s, but for some 90 gaps.
const maxPositionGapMs = 300

// Positions is the opt-in per-round sidecar that says where every player was. Its times are
// the elapsedMs of the timeline's events, from the same clock.
type Positions struct {
	Version  int      `json:"version"`
	SampleHz int      `json:"sampleHz"`
	Columns  []string `json:"columns"` // what the numbers of a sample are
	// StartMs and EndMs are the first and last moment of the round clock.
	StartMs  int64              `json:"startMs"`
	EndMs    int64              `json:"endMs"`
	Players  []PlayerTrack      `json:"players"`
	Warnings []PositionsWarning `json:"warnings"`
}

// PlayerTrack is where one player was. A sample is the last known state of its fifth of a
// second. None is written while nothing about the player changes: until the next sample, or
// the end of the track, they stayed where the last one says.
type PlayerTrack struct {
	Username  string           `json:"username"`
	ProfileID string           `json:"profileID,omitempty"`
	TeamIndex int              `json:"teamIndex"`
	Entity    string           `json:"entity,omitempty"` // the round-local handle of the first character
	Status    string           `json:"status"`           // "observed" | "derived" | "missing"
	Samples   []PositionSample `json:"samples"`
	End       *TrackEnd        `json:"end,omitempty"` // nil without samples
}

// PositionSample is one moment of a track: metres on the map's own axes with z up, and the
// degrees the player faces (0 = +x, 90 = +y), nil until the replay first says. In JSON it is
// the array [elapsedMs, x, y, z, yaw].
type PositionSample struct {
	ElapsedMs int64
	Pos       [3]float64
	Yaw       *float64
}

func (s PositionSample) MarshalJSON() ([]byte, error) {
	return json.Marshal([]any{s.ElapsedMs, s.Pos[0], s.Pos[1], s.Pos[2], s.Yaw})
}

func (s *PositionSample) UnmarshalJSON(b []byte) error {
	return json.Unmarshal(b, &[]any{&s.ElapsedMs, &s.Pos[0], &s.Pos[1], &s.Pos[2], &s.Yaw})
}

// TrackEnd is when and why a track ends. Reason is "death" or "roundEnd".
type TrackEnd struct {
	Tick      uint32 `json:"tick"`
	ElapsedMs int64  `json:"elapsedMs"`
	Reason    string `json:"reason"`
}

// PositionsWarning is something a track cannot be trusted for. Kind is one of the
// PositionsWarn constants.
type PositionsWarning struct {
	Kind     string `json:"kind"`
	Username string `json:"username,omitempty"`
	FromMs   *int64 `json:"fromMs,omitempty"`
	ToMs     *int64 `json:"toMs,omitempty"`
	Message  string `json:"message"`
}

const (
	PositionsWarnUnreadable      = "unreadable"       // no positions at all
	PositionsWarnDisconnected    = "disconnected"     // a player without an operator has no character
	PositionsWarnNoCharacter     = "noCharacter"      // the player's character was not found
	PositionsWarnNoSamples       = "noSamples"        // the character never says where it is
	PositionsWarnSharedCharacter = "sharedCharacter"  // several players are tied to one character
	PositionsWarnSwitch          = "characterSwitch"  // Skopos moved to her other shell: a real jump
	PositionsWarnSecond          = "secondCharacter"  // e.g. Iana's hologram, which is not followed
	PositionsWarnNoYaw           = "noYaw"            // positions, but not the way the player faces
	PositionsWarnDerived         = "derivedCharacter" // matched as the last player and character left
	PositionsWarnDerivedDeath    = "derivedDeath"     // an unknown name's death, matched by health
	PositionsWarnUnknownDeath    = "unknownDeath"     // a death names nobody on the player list
	PositionsWarnGap             = "gap"              // the replay misses a stretch
	PositionsWarnClockStopped    = "clockStopped"     // time passed that the round clock does not show
	PositionsWarnBadPayloads     = "badPayloads"
)

var ErrPositionsDisabled = errors.New("dissect: positions not enabled; call EnablePositions before Read")

// EnablePositions makes Read also read the players' positions. Call it before Read.
func (r *Reader) EnablePositions() { r.positionsEnabled = true }

// EnablePositions applies to every round reader created afterwards.
func (m *MatchReader) EnablePositions() { m.positions = true }

// Positions returns the positions read by Read, or ErrPositionsDisabled. A round whose
// positions cannot be read has no players and a warning that says why.
func (r *Reader) Positions() (*Positions, error) {
	if !r.positionsEnabled || r.positions == nil {
		return nil, ErrPositionsDisabled
	}
	return r.positions, nil
}

func (p *Positions) warn(kind, username, format string, args ...any) {
	p.Warnings = append(p.Warnings, PositionsWarning{Kind: kind, Username: username, Message: fmt.Sprintf(format, args...)})
}

func newPositions() *Positions {
	return &Positions{
		Version:  1,
		SampleHz: PositionsHz,
		Columns:  []string{"elapsedMs", "x", "y", "z", "yaw"},
		Players:  []PlayerTrack{},
		Warnings: []PositionsWarning{},
	}
}

// entityUpdate is one update of an entity, whose payload is not interpreted yet.
type entityUpdate struct {
	tick    uint32
	payload []byte
}

// entityRecords is what the positions need of the EntityChannel and the prelude.
type entityRecords struct {
	spawns  map[wire.Handle]bool // the players' characters
	updates map[wire.Handle][]entityUpdate
	ticks   []uint32 // of the channel's envelopes, in order
	bad     int      // envelopes that do not read
}

func readEntities(b []byte, l wire.Layout, prelude []wire.Envelope) entityRecords {
	out := entityRecords{spawns: map[wire.Handle]bool{}, updates: map[wire.Handle][]entityUpdate{}}
	var groups []wire.Group
	for _, e := range prelude {
		// the other prelude blocks are not entities and do not parse
		if g, ok := wire.ParseGroup(e); ok {
			groups = append(groups, g)
		}
	}
	for _, c := range l.Channels {
		if c.Hash() != wire.EntityChannel {
			continue
		}
		for _, e := range c.Envelopes {
			out.ticks = append(out.ticks, e.Tick)
			g, ok := wire.ParseGroup(e)
			if !ok {
				out.bad++
				continue
			}
			groups = append(groups, g)
		}
	}
	for _, g := range groups {
		for _, rec := range g.Records {
			if rec.Tag[0] == recformat.SpawnTag && recformat.IsPlayerSpawn(rec.Payload) {
				out.spawns[rec.Entity] = true
			}
		}
	}
	for _, g := range groups {
		for _, rec := range g.Records {
			if rec.Tag[0] == recformat.UpdateTag && out.spawns[rec.Entity] {
				out.updates[rec.Entity] = append(out.updates[rec.Entity], entityUpdate{g.Envelope.Tick, rec.Payload})
			}
		}
	}
	return out
}

func buildPositions(r *Reader) *Positions {
	out := newPositions()
	l, err := wire.Walk(r.b)
	if err != nil || len(l.ChannelsOf(wire.PayloadTLV)) == 0 {
		out.warn(PositionsWarnUnreadable, "", "no TLV channels (legacy or unsupported layout)")
		return out
	}
	clock := newMsClock()
	if _, err := wire.DecodeTLV(r.b, l, func(tick uint32, t wire.Token) error {
		clock.observe(tick, t)
		return nil
	}); err != nil || len(clock.samples) == 0 {
		out.warn(PositionsWarnUnreadable, "", "no round clock to put times on the positions")
		return out
	}
	prelude, ok := wire.Prelude(r.b, l)
	if !ok {
		out.warn(PositionsWarnBadPayloads, "", "the state at the start of the recording does not read")
	}
	ents := readEntities(r.b, l, prelude)
	if ents.bad > 0 {
		out.warn(PositionsWarnBadPayloads, "", "%d of %d entity packets do not read", ents.bad, len(ents.ticks))
	}
	var controllers []recformat.Payload
	for _, e := range prelude {
		controllers = append(controllers, recformat.Payload{Tick: e.Tick, Data: e.Payload})
	}
	for _, c := range l.Channels {
		if c.Hash() != wire.ControllerChannel {
			continue
		}
		for _, e := range c.Envelopes {
			controllers = append(controllers, recformat.Payload{Tick: e.Tick, Data: e.Payload})
		}
	}
	byAccount, _ := recformat.PawnsByAccount(controllers, ents.spawns)

	first, last := clock.samples[0], clock.samples[len(clock.samples)-1]
	out.StartMs, out.EndMs = clock.elapsedOf(first), clock.elapsedOf(last)
	pawns := out.assignCharacters(r.Header.Players, byAccount, ents.spawns)
	deaths := out.deaths(r, newTickIndex(l), clock)
	for i := range out.Players {
		p := &out.Players[i]
		if len(pawns[i]) == 0 {
			continue
		}
		p.Entity = pawns[i][0].Pawn.String()
		p.End = &TrackEnd{Tick: last.Tick, ElapsedMs: out.EndMs, Reason: "roundEnd"}
		if d, dead := deaths[p.Username]; dead {
			p.End = &d
		}
		out.warnSwitches(p.Username, pawns[i], clock, p.End.Tick)
		p.Samples = sampleTrack(pawns[i], ents.updates, clock, p.End.Tick)
		if r.Header.Players[i].Operator == Skopos && len(p.Samples) > 0 {
			out.dropYaw(p)
		}
		if len(p.Samples) == 0 {
			p.Status, p.End = "missing", nil
			out.warn(PositionsWarnNoSamples, p.Username, "their character never has a position (attackers get one just before the action phase)")
		}
	}
	out.warnGaps(ents.ticks, clock)
	out.warnClockStops(clock)
	sort.SliceStable(out.Warnings, func(i, j int) bool { return out.Warnings[i].Kind < out.Warnings[j].Kind })
	return out
}

// assignCharacters fills Players in roster order and returns the characters each one was, nil
// when there is none or it is not certain whose it is.
func (p *Positions) assignCharacters(players []Player, byAccount map[uint64][]recformat.PawnChange, spawns map[wire.Handle]bool) [][]recformat.PawnChange {
	pawns := make([][]recformat.PawnChange, len(players))
	owners := map[wire.Handle][]int{}
	var without []int
	for i, pl := range players {
		p.Players = append(p.Players, PlayerTrack{
			Username: pl.Username, ProfileID: pl.ProfileID, TeamIndex: pl.TeamIndex,
			Status: "missing", Samples: []PositionSample{},
		})
		id := pl.accountID
		if len(byAccount[id]) == 0 {
			id = pl.ID // the header's id, when the player's record had none
		}
		if id == 0 || len(byAccount[id]) == 0 {
			without = append(without, i)
			continue
		}
		pawns[i] = byAccount[id]
		for _, c := range pawns[i] {
			if !slices.Contains(owners[c.Pawn], i) {
				owners[c.Pawn] = append(owners[c.Pawn], i)
			}
		}
	}
	var free []wire.Handle
	for h := range spawns {
		if len(owners[h]) == 0 {
			free = append(free, h)
		}
	}
	var missing []int
	for _, i := range without {
		if players[i].noOperatorRecord && players[i].Operator == NoOperator {
			p.warn(PositionsWarnDisconnected, players[i].Username, "disconnected before the round: no character")
			continue
		}
		missing = append(missing, i)
	}
	for _, i := range missing {
		if len(missing) == 1 && len(free) == 1 {
			pawns[i] = []recformat.PawnChange{{Pawn: free[0]}}
			owners[free[0]] = []int{i}
			p.Players[i].Status = "derived"
			p.warn(PositionsWarnDerived, players[i].Username, "matched to the only character left without a player")
			continue
		}
		p.warn(PositionsWarnNoCharacter, players[i].Username, "no character found (%d characters have no player)", len(free))
	}
	for i := range pawns {
		if len(pawns[i]) == 0 {
			continue
		}
		var names []string
		for _, c := range pawns[i] {
			for _, o := range owners[c.Pawn] {
				if name := players[o].Username; o != i && !slices.Contains(names, name) {
					names = append(names, name)
				}
			}
		}
		if len(names) > 0 {
			p.warn(PositionsWarnSharedCharacter, players[i].Username, "their character is also tied to %s: left out", strings.Join(names, ", "))
			pawns[i] = nil
			continue
		}
		if p.Players[i].Status == "missing" {
			p.Players[i].Status = "observed"
		}
		// Skopos really moves between her two shells. Any other second character (Iana's
		// hologram) is something the player steers while their body stays behind.
		if len(pawns[i]) > 1 && players[i].Operator != Skopos {
			p.warn(PositionsWarnSecond, players[i].Username, "also controlled a second character, probably a hologram: only the first one is followed")
			pawns[i] = pawns[i][:1]
		}
	}
	return pawns
}

// dropYaw leaves out the yaw of a Skopos: her shells hardly ever write one, and over the 29 real
// rounds she was in it was always exactly 90 or -90, which is not where she looks.
func (p *Positions) dropYaw(pl *PlayerTrack) {
	for i := range pl.Samples {
		pl.Samples[i].Yaw = nil
	}
	p.warn(PositionsWarnNoYaw, pl.Username, "the way Skopos faces is not in the replay's usual place: left out")
}

// warnSwitches reports each change of character before end, where the track jumps.
func (p *Positions) warnSwitches(username string, pawns []recformat.PawnChange, clock *msClock, end uint32) {
	for _, c := range pawns[1:] {
		if _, _, ms, ok := clock.at(c.Tick); ok && c.Tick <= end {
			p.warn(PositionsWarnSwitch, username, "moved to their other body: the track jumps there")
			p.Warnings[len(p.Warnings)-1].FromMs = &ms
		}
	}
}

// deaths returns when each player died, timed as the timeline times the same event.
func (p *Positions) deaths(r *Reader, idx *tickIndex, clock *msClock) map[string]TrackEnd {
	known := map[string]bool{}
	for _, pl := range r.Header.Players {
		known[pl.Username] = true
	}
	out := map[string]TrackEnd{}
	unknown := map[string]TrackEnd{}
	var names []string // of unknown, in feed order
	for i, u := range r.MatchFeedback {
		who := ""
		switch u.Type {
		case Kill:
			who = u.Target
		case Death:
			who = u.Username
		default:
			continue
		}
		e := buildEvent(i, u, idx.tickAt(u.offset), clock)
		end := TrackEnd{Tick: e.Tick, ElapsedMs: e.ElapsedMs, Reason: "death"}
		if !known[who] {
			if _, dup := unknown[who]; !dup {
				unknown[who] = end
				names = append(names, who)
			}
		} else if _, dup := out[who]; !dup {
			out[who] = end
		}
	}
	for _, who := range names {
		// A player renamed between rounds: the feed has the old name. Their health still says
		// who died.
		end := unknown[who]
		if i := r.diedNear(end.ElapsedMs, out, idx, clock); i >= 0 {
			name := r.Header.Players[i].Username
			out[name] = end
			p.warn(PositionsWarnDerivedDeath, name, "the kill feed calls the player who died here %s; matched by their health", who)
		} else {
			p.warn(PositionsWarnUnknownDeath, who, "died, but is not on the player list by this name: no track ends here")
		}
		p.Warnings[len(p.Warnings)-1].FromMs = &end.ElapsedMs
	}
	return out
}

// deathHealthWindowMs is how far a player's health may show their death from the kill feed.
const deathHealthWindowMs = 1000

// diedNear returns the index of the only player outside dead whose health shows a death at ms,
// or -1.
func (r *Reader) diedNear(ms int64, dead map[string]TrackEnd, idx *tickIndex, clock *msClock) int {
	found := -1
	for _, h := range r.healthTransitions {
		if h.state != healthStateDead || h.player == found {
			continue
		}
		if _, done := dead[r.Header.Players[h.player].Username]; done {
			continue
		}
		if _, _, at, ok := clock.at(idx.tickAt(h.offset)); !ok || at-ms > deathHealthWindowMs || ms-at > deathHealthWindowMs {
			continue
		}
		if found >= 0 {
			return -1
		}
		found = h.player
	}
	return found
}

// sampler thins the states of a track to one per positionsBinMs, the last one in it.
type sampler struct {
	clock   *msClock
	out     []PositionSample
	bin, ms int64
}

func (s *sampler) add(tick uint32, row PositionSample) {
	first := s.clock.elapsedOf(s.clock.samples[0])
	_, _, ms, ok := s.clock.at(tick)
	if !ok {
		ms = first // before the clock starts
	}
	// The clock goes back by up to a second when a plant with 44 to 46 s left resets the timer.
	s.ms = max(s.ms, ms)
	row.ElapsedMs = s.ms
	if bin := (s.ms - first) / positionsBinMs; bin == s.bin {
		s.out[len(s.out)-1] = row
	} else {
		s.out, s.bin = append(s.out, row), bin
	}
}

// sampleTrack follows the characters in pawns, each from its tick to the next one's and the
// last to end, and returns where they were. A character's earlier updates are read too, so that
// a switch to it starts where it stands.
func sampleTrack(pawns []recformat.PawnChange, updates map[wire.Handle][]entityUpdate, clock *msClock, end uint32) []PositionSample {
	s := &sampler{clock: clock, out: []PositionSample{}, bin: -1, ms: math.MinInt64}
	for i, c := range pawns {
		from, to := c.Tick, end
		if i == 0 {
			from = 0
		}
		if i+1 < len(pawns) {
			to = min(to, pawns[i+1].Tick)
		}
		if from > end {
			break
		}
		var row PositionSample
		hasPos, shown := false, i == 0
		for _, up := range updates[c.Pawn] {
			if up.tick > to {
				break
			}
			if up.tick > from && !shown {
				shown = true
				if hasPos {
					s.add(from, row)
				}
			}
			u, ok := recformat.ParsePlayerUpdate(up.payload)
			if !ok {
				continue
			}
			if u.HasPos {
				hasPos = true
				for k, v := range u.Pos {
					row.Pos[k] = roundTo(float64(v), 100)
				}
			}
			if u.HasYaw {
				yaw := roundTo(u.Yaw, 10) // a new variable: earlier samples keep theirs
				row.Yaw = &yaw
			}
			if hasPos && shown {
				s.add(up.tick, row)
			}
		}
		if hasPos && !shown {
			s.add(from, row)
		}
	}
	return s.out
}

func roundTo(v, n float64) float64 { return math.Round(v*n)/n + 0 }

// warnGaps reports the stretches of the round without any entity update.
func (p *Positions) warnGaps(ticks []uint32, clock *msClock) {
	for i := 1; i < len(ticks); i++ {
		_, _, from, ok := clock.at(ticks[i-1])
		_, _, to, _ := clock.at(ticks[i])
		if !ok || to-from <= maxPositionGapMs {
			continue
		}
		p.warn(PositionsWarnGap, "", "the replay misses %.1f s: nobody's position is known in between", float64(to-from)/1000)
		w := &p.Warnings[len(p.Warnings)-1]
		w.FromMs, w.ToMs = &from, &to
	}
}

// minClockStopMs is the shortest standstill of the round clock that is reported.
const minClockStopMs = 1000

// warnClockStops reports where ticks went by but the round clock stood still, as it does at 0:00
// while the last plant finishes. Samples share the clock, so that stretch is one moment in them.
func (p *Positions) warnClockStops(clock *msClock) {
	first, last := clock.samples[0], clock.samples[len(clock.samples)-1]
	if last.Tick == first.Tick {
		return
	}
	msPerTick := float64(p.EndMs-p.StartMs) / float64(last.Tick-first.Tick)
	for i := 1; i < len(clock.samples); i++ {
		a, b := clock.samples[i-1], clock.samples[i]
		at := clock.elapsedOf(b)
		stood := float64(b.Tick-a.Tick)*msPerTick - float64(at-clock.elapsedOf(a))
		if stood < minClockStopMs {
			continue
		}
		p.warn(PositionsWarnClockStopped, "", "the round clock stood still for about %.1f s: samples do not show what happened meanwhile", stood/1000)
		p.Warnings[len(p.Warnings)-1].FromMs = &at
	}
}
