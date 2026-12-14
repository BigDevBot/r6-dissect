package dissect

import (
	"bytes"
	"os"
	"testing"
)

const reconnectFixture = "test/data/replays/valid/Y11S3/custom_clubhouse_short.rec"

// reconnectStub is a player record as Y11S4 replays send it late in a round for a player who is
// already in it: an empty username and no operator block (no 40 F2 15 04 before the next record
// or the end). The 40 bytes after the username are copied from one of those records.
var reconnectStub = append(append(bytes.Clone(playerRecordPattern), 0x00),
	0x22, 0xB6, 0xB7, 0x1D, 0xD2, 0x04, 0x03, 0x00, 0x00, 0x00, 0x1A, 0x5E, 0xF7, 0xD9, 0x9D, 0xE6,
	0x97, 0x15, 0xF0, 0x00, 0x00, 0x00, 0x00, 0x33, 0xD8, 0x3D, 0x4F, 0x23, 0xE6, 0x97, 0x15, 0xF0,
	0x00, 0x00, 0x00, 0x00, 0x4A, 0xCD, 0x2D, 0x00,
)

func readRound(t *testing.T, path string, appended []byte) *Reader {
	t.Helper()
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if appended != nil {
		r.b = append(append(r.b, appended...), make([]byte, 64)...)
	}
	if err := r.Read(); !Ok(err) {
		t.Fatal(err)
	}
	return r
}

// A reconnect stub must not fail readPlayer (it used to Seek for the operator block to EOF and
// leave a listener warning) and must not be counted as another player.
func TestReadPlayerSkipsReconnectStub(t *testing.T) {
	base := readRound(t, reconnectFixture, nil)
	r := readRound(t, reconnectFixture, reconnectStub)
	if len(r.Warnings) != len(base.Warnings) {
		t.Fatalf("warnings: got %+v, want %+v", r.Warnings, base.Warnings)
	}
	if r.playersRead != base.playersRead {
		t.Errorf("players read: got %d, want %d", r.playersRead, base.playersRead)
	}
	if len(r.Header.Players) != len(base.Header.Players) {
		t.Errorf("players: got %d, want %d", len(r.Header.Players), len(base.Header.Players))
	}
}

func TestOpSwapBeforeNextPlayer(t *testing.T) {
	stubThenEnd := []byte{0x22, 0x01, 0x02, 0x03}
	stubThenPlayer := append(bytes.Clone(stubThenEnd), append(bytes.Clone(playerRecordPattern), 0x00, 0x40, 0xF2, 0x15, 0x04)...)
	full := append([]byte{0x22, 0x01}, append(bytes.Clone(opSwapMarker), 0x00, 0x00)...)
	for _, tc := range []struct {
		name string
		b    []byte
		want bool
	}{
		{"no marker before the end", stubThenEnd, false},
		{"marker only in the next player's record", stubThenPlayer, false},
		{"marker in this record (empty username, real player)", full, true},
		{"at the end of the round", nil, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Reader{b: tc.b}
			if got := r.opSwapBeforeNextPlayer(); got != tc.want {
				t.Fatalf("got %v, want %v", got, tc.want)
			}
			if r.offset != 0 {
				t.Fatalf("offset moved to %d", r.offset)
			}
		})
	}
}
