package recformat

import "github.com/redraskal/r6-dissect/dissect/wire"

// ControllerLayout is the number of one-byte fields that follow an element's flags in the
// ControllerChannel. It is all that differs between the seasons seen: every later field's flag
// moves up by one bit per one-byte field (H-326, H-411).
type ControllerLayout int

const (
	LayoutUnknown ControllerLayout = -1
	LayoutY11S1   ControllerLayout = 4
	LayoutY11S3   ControllerLayout = 5
	LayoutY11S4   ControllerLayout = 3

	// maxLayout is the most one-byte fields whose later fields still fit in the 16 flag bits.
	maxLayout ControllerLayout = 7
)

// ControllerElem says which character an account controls.
type ControllerElem struct {
	AccountID uint64
	Pawn      wire.Handle // null when the element does not say
}

// ParseController reads one ControllerChannel payload; ok is false when it does not read
// exactly to its last byte.
//
//	payload := u8 n, n elements
//	element := u64 account, u16 flags, then the fields whose flag is set, in this order:
//	           flags 3..       one-byte fields, as many as the layout says
//	           then, counting from the bit after them:
//	           +0  u64 observed entity     (first on the wire)
//	           +4  two f32
//	           +2  u64 the account's character
//	           +3  u64 spectated account
//	           +5  u32 count, count x 9 bytes
//	           +1  not seen in any season
func ParseController(b []byte, layout ControllerLayout) ([]ControllerElem, bool) {
	if layout < 0 || layout > maxLayout {
		return nil, false
	}
	c := &cursor{b: b}
	n := c.u8()
	var out []ControllerElem
	for i := 0; i < n && !c.bad; i++ {
		el := ControllerElem{AccountID: c.u64()}
		flags := c.u16()
		rest := flags >> (3 + int(layout))
		if rest&(1<<1) != 0 || rest>>6 != 0 {
			return nil, false
		}
		for k := 0; k < int(layout); k++ {
			if flags&(1<<(3+k)) != 0 {
				c.u8()
			}
		}
		if rest&(1<<0) != 0 {
			c.u64()
		}
		if rest&(1<<4) != 0 {
			c.bytes(8)
		}
		if rest&(1<<2) != 0 {
			copy(el.Pawn[:], c.bytes(8))
		}
		if rest&(1<<3) != 0 {
			c.u64()
		}
		if rest&(1<<5) != 0 {
			count := c.u32()
			if int64(count) > int64(len(b)) {
				return nil, false
			}
			c.bytes(9 * int(count))
		}
		out = append(out, el)
	}
	if c.bad || c.p != len(b) {
		return nil, false
	}
	return out, true
}

// IsPlayerSpawn reports whether the payload of a SpawnTag record creates a player's character:
// its last class is the player's, and it has as many loadout slots as only players have (a few
// deployed objects share the class).
func IsPlayerSpawn(b []byte) bool {
	const (
		classesAt      = 49
		playerClass    = 0x8FC28A7A
		minPlayerSlots = 10
	)
	c := &cursor{b: b}
	c.bytes(classesAt)
	n := c.u32()
	if c.bad || n == 0 || int64(n) > int64(len(b)) {
		return false
	}
	c.bytes(4 * int(n-1))
	last := c.u32()
	c.bytes(12) // asset id, 0
	slots := c.u32()
	return !c.bad && last == playerClass && slots >= minPlayerSlots
}

// Payload is one ControllerChannel payload, or a prelude block, and when it was written.
type Payload struct {
	Tick uint32
	Data []byte
}

// PawnChange is the moment from which an account controls a character.
type PawnChange struct {
	Tick uint32
	Pawn wire.Handle
}

// PawnsByAccount returns the characters each account controls, in time order without repeats,
// and the layout the payloads were read with: the listed one that finds the most accounts with
// a character in spawns, or an unlisted one when none of them finds any. Only characters in
// spawns count, which also keeps out the prelude blocks that hold other data but happen to read.
func PawnsByAccount(payloads []Payload, spawns map[wire.Handle]bool) (map[uint64][]PawnChange, ControllerLayout) {
	best := LayoutUnknown
	bestPawns := map[uint64][]PawnChange{}
	try := func(l ControllerLayout) {
		if pawns := pawnChanges(payloads, spawns, l); len(pawns) > len(bestPawns) {
			best, bestPawns = l, pawns
		}
	}
	for _, l := range []ControllerLayout{LayoutY11S4, LayoutY11S3, LayoutY11S1} {
		try(l)
	}
	for l := ControllerLayout(0); l <= maxLayout && best == LayoutUnknown; l++ {
		try(l)
	}
	return bestPawns, best
}

func pawnChanges(payloads []Payload, spawns map[wire.Handle]bool, l ControllerLayout) map[uint64][]PawnChange {
	out := map[uint64][]PawnChange{}
	for _, p := range payloads {
		els, ok := ParseController(p.Data, l)
		if !ok {
			continue
		}
		for _, el := range els {
			had := out[el.AccountID]
			if el.AccountID == 0 || !spawns[el.Pawn] || len(had) > 0 && had[len(had)-1].Pawn == el.Pawn {
				continue
			}
			out[el.AccountID] = append(had, PawnChange{p.Tick, el.Pawn})
		}
	}
	return out
}
