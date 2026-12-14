package dissect

import (
	"bytes"
	"strings"
	"testing"
)

// y11s4Code is the code version of the Y11S4_Alpha05 replays these layouts were seen in.
const y11s4Code = 10050079

var (
	noOperatorDissectID = []byte{0xE4, 0xCD, 0x08, 0xF0}
	noOperatorProfileID = "00000000-0000-4000-8000-000000000001"
)

// noOperatorRecord builds a player record with operator 0, laid out like the Y11S4 records seen in
// real replays: username, operator block with operator 0, then (when withID) the id marker and
// DissectID, then the profile id, and only after that a spawn marker. There is no uiID marker.
// A trailing filler holds a uiID marker so marker detection finds one, outside the record.
func noOperatorRecord(username string, withID bool) []byte {
	var b bytes.Buffer
	b.Write(playerRecordPattern)
	b.WriteByte(byte(len(username)))
	b.WriteString(username)
	b.Write(make([]byte, 20))
	b.Write(opSwapMarker)
	b.Write(make([]byte, 8))
	b.WriteByte(0x00)                       // not 0x9D: not a repeated operator block
	b.WriteByte(0x08)                       // Uint64 size byte
	b.Write(make([]byte, 8))                // operator 0
	b.WriteByte(0x22)                       // valid player
	b.Write(bytes.Repeat([]byte{0x11}, 30)) // no marker bytes
	if withID {
		b.Write(playerMarkersClassic.id)
		b.Write(noOperatorDissectID)
	}
	b.Write(bytes.Repeat([]byte{0x11}, 500))
	b.Write([]byte{0x8A, 0x50, 0x9B, 0xD0}) // profile id
	b.WriteByte(byte(len(noOperatorProfileID)))
	b.WriteString(noOperatorProfileID)
	b.Write([]byte{0x22, 0xC7, 0xA4, 0x35, 0x5B}) // skipped by readPlayer
	b.WriteByte(0x08)
	b.Write([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	b.Write(bytes.Repeat([]byte{0x11}, 600))
	b.Write([]byte{0xAF, 0x98, 0x99, 0xCA, 0x00}) // spawn marker after the profile id, empty
	b.Write(bytes.Repeat([]byte{0x11}, 64))
	if !withID {
		// a join-in-progress record: the nearest id marker is in a later record
		b.Write(playerRecordPattern)
		b.Write([]byte{0x00, 0x11, 0x11})
		b.Write(playerMarkersClassic.id)
		b.Write([]byte{0xAA, 0xBB, 0xCC, 0xDD})
	}
	b.Write(playerMarkersClassic.uiID)
	b.Write(make([]byte, 64))
	return b.Bytes()
}

func readNoOperatorRecord(t *testing.T, b []byte) *Reader {
	t.Helper()
	r := &Reader{
		b:         b,
		offset:    len(playerRecordPattern),
		Header:    Header{CodeVersion: y11s4Code, RecordingProfileID: "00000000-0000-4000-8000-000000000000"},
		inventory: newInventoryState(),
	}
	if err := readPlayer(r); err != nil {
		t.Fatalf("readPlayer: %v", err)
	}
	return r
}

// A player who disconnected and did not come back is sent with operator 0. They are kept, with
// their DissectID and profile id, and no operator.
func TestReadPlayerKeepsDisconnectedPlayerWithoutOperator(t *testing.T) {
	r := readNoOperatorRecord(t, noOperatorRecord("left", true))
	if len(r.Header.Players) != 1 {
		t.Fatalf("got %d players, want 1", len(r.Header.Players))
	}
	p := r.Header.Players[0]
	if p.Username != "left" || p.Operator != NoOperator || !p.noOperatorRecord {
		t.Errorf("got %+v", p)
	}
	if !bytes.Equal(p.DissectID, noOperatorDissectID) {
		t.Errorf("DissectID %x, want %x", p.DissectID, noOperatorDissectID)
	}
	if p.ProfileID != noOperatorProfileID {
		t.Errorf("profile id %q, want %q", p.ProfileID, noOperatorProfileID)
	}
	if p.Spawn != "" || p.uiID != 0 {
		t.Errorf("spawn %q and uiID %d read from outside the record", p.Spawn, p.uiID)
	}
}

// A join-in-progress record with operator 0 has no id marker before its profile id. It stays an
// empty slot: no player, and no DissectID taken from the next record.
func TestReadPlayerSkipsJoinInProgressWithoutOperator(t *testing.T) {
	r := readNoOperatorRecord(t, noOperatorRecord("joining", false))
	if len(r.Header.Players) != 0 {
		t.Fatalf("got players %+v, want none", r.Header.Players)
	}
}

// deriveTeamRoles drops players with operator 0 (invalid header entries, Y8S2) but keeps players
// read from a record without an operator, and does not derive a role from them.
func TestDeriveTeamRolesKeepsNoOperatorRecordPlayers(t *testing.T) {
	r := &Reader{Header: Header{Players: []Player{
		{Username: "gone", Operator: NoOperator, TeamIndex: 0, noOperatorRecord: true},
		{Username: "invalid", Operator: 0, TeamIndex: 0},
		{Username: "atk", Operator: Ash, TeamIndex: 1},
	}}}
	r.deriveTeamRoles()
	var names []string
	for _, p := range r.Header.Players {
		names = append(names, p.Username)
	}
	if got := strings.Join(names, ","); got != "gone,atk" {
		t.Fatalf("players %s, want gone,atk", got)
	}
	if r.Header.Teams[0].Role != Defense || r.Header.Teams[1].Role != Attack {
		t.Errorf("roles %v/%v, want Defense/Attack (from atk's operator)", r.Header.Teams[0].Role, r.Header.Teams[1].Role)
	}
}

func TestNoOperatorName(t *testing.T) {
	if NoOperator.String() != "NoOperator" {
		t.Fatalf("got %q", NoOperator.String())
	}
}

func TestMarkersInRecord(t *testing.T) {
	a, b := []byte{0xA1, 0xA2}, []byte{0xB1, 0xB2}
	join := func(parts ...[]byte) []byte { return bytes.Join(parts, []byte{0x00}) }
	for _, tc := range []struct {
		name string
		buf  []byte
		want bool
	}{
		{"in order", join(a, b), true},
		{"wrong order", join(b, a), false},
		{"second marker only in the next record", join(a, playerRecordPattern, b), false},
		{"missing", join(a), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Reader{b: tc.buf}
			if got := r.markersInRecord(a, b); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
		})
	}
}

// Older seasons also send an operator-0 record for a player already read. It must not wipe the
// player's spawn, uiID or operator (the old reader returned on operator 0 before touching them).
func TestReadPlayerNoOperatorRecordLeavesKnownPlayer(t *testing.T) {
	known := Player{Username: "left", DissectID: bytes.Clone(noOperatorDissectID), Operator: Ash, Spawn: "Park", uiID: 42}
	r := &Reader{
		b:         noOperatorRecord("left", true),
		offset:    len(playerRecordPattern),
		Header:    Header{CodeVersion: y11s4Code, RecordingProfileID: "x", Players: []Player{known}},
		inventory: newInventoryState(),
	}
	if err := readPlayer(r); err != nil {
		t.Fatal(err)
	}
	if len(r.Header.Players) != 1 {
		t.Fatalf("got %d players, want 1", len(r.Header.Players))
	}
	if p := r.Header.Players[0]; p.Operator != Ash || p.Spawn != "Park" || p.uiID != 42 || p.noOperatorRecord {
		t.Errorf("known player changed: %+v", p)
	}
}
