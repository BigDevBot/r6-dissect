package wire_test

import (
	"testing"

	wire "github.com/redraskal/r6-dissect/dissect/wire"
)

// Every Y11 fixture has one entity and one controller channel, and a prelude that splits
// exactly into blocks, one of which holds entities.
func TestChannelsAndPrelude_Fixtures(t *testing.T) {
	for _, path := range fixtureRecs(t, "Y11S2", "Y11S3") {
		b := decompress(t, path)
		l, err := wire.Walk(b)
		if err != nil {
			t.Fatal(err)
		}
		n := map[uint32]int{}
		for _, c := range l.Channels {
			n[c.Hash()]++
		}
		if n[wire.EntityChannel] != 1 || n[wire.ControllerChannel] != 1 {
			t.Errorf("%s: channels %x", path, n)
		}
		blocks, ok := wire.Prelude(b, l)
		if !ok || len(blocks) == 0 {
			t.Fatalf("%s: prelude ok %v, %d blocks", path, ok, len(blocks))
		}
		entities := 0
		for _, e := range blocks {
			if g, ok := wire.ParseGroup(e); ok && len(g.Records) > 0 {
				entities++
			}
		}
		if entities != 1 {
			t.Errorf("%s: %d blocks hold entities, want 1", path, entities)
		}
		// a prelude that does not split exactly is refused, whatever is wrong with it
		for _, at := range []int{0, 4, blocks[0].End} {
			broken := append([]byte(nil), b[:l.Channels[0].End]...)
			broken[at] ^= 0x55
			if _, ok := wire.Prelude(broken, l); ok {
				t.Errorf("%s: read a prelude with byte %d changed", path, at)
			}
		}
	}
}

func TestPrelude_NoHeader(t *testing.T) {
	if _, ok := wire.Prelude(nil, wire.Layout{}); ok {
		t.Error("read a prelude out of nothing")
	}
}
