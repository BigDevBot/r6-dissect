package recformat

// The update tests are adapted from r6-rec-reverse format/movement_test.go and the layout tests
// from julio208920/r6-dissect (both MIT, see doc.go).

import (
	"encoding/binary"
	"math"
	"reflect"
	"testing"

	"github.com/redraskal/r6-dissect/dissect/wire"
)

func le32(b []byte, v ...uint32) []byte {
	for _, x := range v {
		b = binary.LittleEndian.AppendUint32(b, x)
	}
	return b
}

func leF32(b []byte, v ...float32) []byte {
	for _, x := range v {
		b = le32(b, math.Float32bits(x))
	}
	return b
}

func le64(b []byte, v uint64) []byte { return binary.LittleEndian.AppendUint64(b, v) }

func posUpdate(x, y, z float32) []byte { return le32(leF32([]byte{0x80, 0x01}, x, y, z), 0) }

func TestParsePlayerUpdate(t *testing.T) {
	s45, c45 := float32(math.Sin(math.Pi/8)), float32(math.Cos(math.Pi/8))

	// every group before the rotation: a position with two attachments without a payload, one
	// list with one item, a P packet
	full := le32(leF32([]byte{0xB8, 0x11}, 1, 2, 3), 0)
	full = le32(append(full, 2), 2, 3)
	full = le32(append(full, 1, 0, 0, 0, 1, 0x03), 0x1234)
	full = append(full, make([]byte, 18+2)...)
	full = append(full, 0x05, 9, 2, 0, 0xAA, 0xBB)
	full = leF32(le32(full, 2), s45, 0, 0, c45) // looking 45° up along +y

	badItem := append(posUpdate(4, 5, 6), 1, 0, 0, 0, 1, 0x55) // a list item of an unknown type
	badItem[0] = 0xA8
	badItem = append(badItem, make([]byte, 64)...) // must not be read as a rotation

	rot := func(q ...float32) []byte { return leF32(le32([]byte{0x08}, 2), q...) }
	nan := float32(math.NaN())
	for name, tc := range map[string]struct {
		b    []byte
		want PlayerUpdate
		ok   bool
	}{
		"position":           {posUpdate(-1.5, 0, 9), PlayerUpdate{HasPos: true, Pos: [3]float32{-1.5, 0, 9}}, true},
		"origin":             {posUpdate(0, 0, 0), PlayerUpdate{HasPos: true}, true},
		"every group":        {full, PlayerUpdate{HasPos: true, Pos: [3]float32{1, 2, 3}, HasYaw: true, Yaw: 90}, true},
		"unknown list item":  {badItem, PlayerUpdate{HasPos: true, Pos: [3]float32{4, 5, 6}}, true},
		"identity faces +y":  {rot(0, 0, 0, 1), PlayerUpdate{HasYaw: true, Yaw: 90}, true},
		"quarter turn":       {rot(0, 0, -2*s45*c45, 2*c45*c45-1), PlayerUpdate{HasYaw: true, Yaw: 0}, true},
		"not a rotation":     {rot(3, 3, 3, 3), PlayerUpdate{}, false},
		"straight up":        {rot(float32(math.Sqrt2/2), 0, 0, float32(math.Sqrt2/2)), PlayerUpdate{}, false},
		"not a number":       {posUpdate(nan, 0, 0), PlayerUpdate{}, false},
		"far off the map":    {posUpdate(0, 1e6, 0), PlayerUpdate{}, false},
		"shorter than it is": {[]byte{0x80, 0x01, 0, 0}, PlayerUpdate{}, false},
		"unknown mask bits":  {[]byte{0x81, 0x00}, PlayerUpdate{}, false},
		"empty":              {nil, PlayerUpdate{}, false},
	} {
		got, ok := ParsePlayerUpdate(tc.b)
		if math.Abs(got.Yaw-tc.want.Yaw) < 0.01 {
			got.Yaw = tc.want.Yaw
		}
		if name == "not a number" || name == "far off the map" {
			got.Pos = [3]float32{} // not a position: HasPos says so
		}
		if ok != tc.ok || got != tc.want {
			t.Errorf("%s: got %+v %v, want %+v %v", name, got, ok, tc.want, tc.ok)
		}
	}
}

// elem is one element that names a character, as a season with l one-byte fields writes it.
func elem(l ControllerLayout, account uint64, pawn wire.Handle) []byte {
	flags := uint16(1)<<(3+l) | 1<<(3+l+2) | 1<<(3+l+3) | 1<<(3+l+4) | 1<<(3+l+5)
	if l > 0 {
		flags |= 1 << 3
	}
	b := binary.LittleEndian.AppendUint16(le64(nil, account), flags)
	if l > 0 {
		b = append(b, 0xFF)
	}
	b = le64(b, 0xF0000001)                       // observed entity
	b = leF32(b, 1, 2)                            // two floats
	b = append(b, pawn[:]...)                     // character
	b = le64(b, 77)                               // spectated account
	return append(le32(b, 1), make([]byte, 9)...) // a list of one
}

func payload(tick uint32, elems ...[]byte) Payload {
	b := []byte{byte(len(elems))}
	for _, e := range elems {
		b = append(b, e...)
	}
	return Payload{tick, b}
}

// Each season's layout is found by itself, also one that only changes the number of fields.
func TestPawnsByAccount_Layouts(t *testing.T) {
	pawn := wire.HandleOf(0xF0000010)
	for l := ControllerLayout(0); l <= maxLayout; l++ {
		got, layout := PawnsByAccount([]Payload{payload(5, elem(l, 1001, pawn))}, map[wire.Handle]bool{pawn: true})
		if want := (map[uint64][]PawnChange{1001: {{5, pawn}}}); layout != l || !reflect.DeepEqual(got, want) {
			t.Errorf("%d one-byte fields: layout %d, %v", l, layout, got)
		}
	}
}

func TestPawnsByAccount_Changes(t *testing.T) {
	a, b, drone := wire.HandleOf(0xF0000010), wire.HandleOf(0xF0000020), wire.HandleOf(0xF0000030)
	s := LayoutY11S4
	got, _ := PawnsByAccount([]Payload{
		{0, []byte("some other prelude block")},
		payload(0, elem(s, 1, a), elem(s, 2, drone)),
		payload(10, elem(s, 1, a)), // no change
		payload(20, elem(s, 1, b)),
		payload(30, elem(s, 1, a), elem(s, 0, b)), // back; account 0 is nobody
	}, map[wire.Handle]bool{a: true, b: true})
	if want := (map[uint64][]PawnChange{1: {{0, a}, {20, b}, {30, a}}}); !reflect.DeepEqual(got, want) {
		t.Errorf("got %v", got)
	}
	if got, l := PawnsByAccount(nil, nil); l != LayoutUnknown || len(got) != 0 {
		t.Errorf("found %v in nothing, layout %d", got, l)
	}
}

func TestParseController_Exact(t *testing.T) {
	good := payload(0, elem(LayoutY11S4, 1, wire.HandleOf(9))).Data
	if _, ok := ParseController(good, LayoutY11S4); !ok {
		t.Fatal("the good payload does not read")
	}
	for n := range good {
		if _, ok := ParseController(good[:n], LayoutY11S4); ok {
			t.Errorf("read a payload cut to %d bytes", n)
		}
	}
	if _, ok := ParseController(append(good, 0), LayoutY11S4); ok {
		t.Error("read a payload with a byte left over")
	}
}

func spawn(class, slots uint32) []byte { return le32(make([]byte, 49), 2, 7, class, 0, 0, 0, slots) }

func TestIsPlayerSpawn(t *testing.T) {
	if !IsPlayerSpawn(spawn(0x8FC28A7A, 24)) {
		t.Error("a player is not seen as one")
	}
	if IsPlayerSpawn(spawn(0x8FC28A7A, 3)) {
		t.Error("a deployed object of the player class is seen as a player")
	}
	if IsPlayerSpawn(spawn(0x12345678, 24)) || IsPlayerSpawn(nil) {
		t.Error("something else is seen as a player")
	}
}

// Replays come from other people: whatever their bytes, reading them must not panic.
func FuzzPayloads(f *testing.F) {
	f.Add(posUpdate(1, 2, 3), 3)
	f.Add(payload(0, elem(6, 1001, wire.HandleOf(9))).Data, 6)
	f.Add(spawn(0x8FC28A7A, 24), 0)
	f.Add([]byte{}, -1)
	f.Fuzz(func(t *testing.T, b []byte, l int) {
		ParsePlayerUpdate(b)
		ParseController(b, ControllerLayout(l))
		IsPlayerSpawn(b)
		PawnsByAccount([]Payload{{0, b}}, map[wire.Handle]bool{wire.HandleOf(9): true})
	})
}
