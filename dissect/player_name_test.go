package dissect

import (
	"bytes"
	"encoding/binary"
	"testing"
)

// fullRecordWithName builds a full player record (operator block with a real operator, id,
// spawn, uiID, profile id) whose username field is username, and which names name in its
// playerNameProperty, like Y11S4 records do.
func fullRecordWithName(username, name string) []byte {
	var b bytes.Buffer
	b.Write(playerRecordPattern)
	b.WriteByte(byte(len(username)))
	b.WriteString(username)
	b.Write(bytes.Repeat([]byte{0x11}, 20))
	b.Write(opSwapMarker)
	b.Write(make([]byte, 8))
	b.WriteByte(0x00)
	b.WriteByte(0x08)
	b.Write(binary.LittleEndian.AppendUint64(nil, uint64(Ash)))
	b.WriteByte(0x22)
	b.Write(bytes.Repeat([]byte{0x11}, 30))
	b.Write(playerMarkersClassic.id)
	b.Write([]byte{0x01, 0x02, 0x03, 0x04})
	b.Write(bytes.Repeat([]byte{0x11}, 200))
	b.Write([]byte{0xAF, 0x98, 0x99, 0xCA, 0x04})
	b.WriteString("Park")
	b.Write(bytes.Repeat([]byte{0x11}, 100))
	b.Write(playerMarkersClassic.uiID)
	b.Write(make([]byte, 13))
	b.WriteByte(0x08)
	b.Write([]byte{9, 9, 9, 9, 0, 0, 0, 0})
	b.Write(bytes.Repeat([]byte{0x11}, 300))
	b.Write([]byte{0x8A, 0x50, 0x9B, 0xD0})
	b.WriteByte(byte(len(noOperatorProfileID)))
	b.WriteString(noOperatorProfileID)
	b.Write([]byte{0x22, 0xC7, 0xA4, 0x35, 0x5B})
	b.WriteByte(0x08)
	b.Write([]byte{1, 2, 3, 4, 5, 6, 7, 8})
	b.Write(bytes.Repeat([]byte{0x11}, 300))
	b.Write(playerNameProperty)
	b.WriteByte(byte(len(name)))
	b.WriteString(name)
	b.Write(make([]byte, 64))
	return b.Bytes()
}

// A real player whose username field is empty is named from the record's name property, and read.
func TestReadPlayerNamesEmptyUsernameFromRecord(t *testing.T) {
	r := readNoOperatorRecord(t, fullRecordWithName("", "nameless"))
	if len(r.Header.Players) != 1 {
		t.Fatalf("got %d players, want 1", len(r.Header.Players))
	}
	if p := r.Header.Players[0]; p.Username != "nameless" || p.Operator != Ash || p.Spawn != "Park" {
		t.Errorf("got %+v", p)
	}
}

// The username field wins when it is set.
func TestReadPlayerKeepsUsernameField(t *testing.T) {
	r := readNoOperatorRecord(t, fullRecordWithName("field", "property"))
	if len(r.Header.Players) != 1 || r.Header.Players[0].Username != "field" {
		t.Fatalf("got %+v", r.Header.Players)
	}
}

func TestNameInRecord(t *testing.T) {
	prop := func(n byte, s string) []byte {
		return append(append(bytes.Clone(playerNameProperty), n), s...)
	}
	for _, tc := range []struct {
		name string
		buf  []byte
		want string
	}{
		{"property", append([]byte{0x11}, prop(4, "abcd")...), "abcd"},
		{"no property", []byte{0x11, 0x22}, ""},
		{"property only in the next record", append(bytes.Clone(playerRecordPattern), prop(4, "abcd")...), ""},
		{"empty name", prop(0, ""), ""},
		{"length past the end", prop(9, "abc"), ""},
		{"not UTF-8", prop(2, "\xff\xfe"), ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := &Reader{b: tc.buf}
			if got := r.nameInRecord(); got != tc.want {
				t.Fatalf("got %q, want %q", got, tc.want)
			}
			if r.offset != 0 {
				t.Fatalf("offset moved to %d", r.offset)
			}
		})
	}
}
