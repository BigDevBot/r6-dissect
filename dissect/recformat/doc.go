// Package recformat interprets two payloads of Y11 replays: the update of a player's character
// (its position and the way it faces) and the table that ties accounts to characters.
//
// The field layouts and most of the code come from r6-rec-reverse by SorrowXXX and contributors
// (MIT, see LICENSE-r6-rec-reverse in this directory), by way of julio208920's r6-dissect fork
// (MIT; commits e16104b, b3d8b0b and 48f8f6d), which also found that the seasons' account tables
// differ only in their number of one-byte fields. Changed here: the file framing is left out,
// because package wire does it, the three listed seasons share one reader, and pitch is dropped.
//
// Every reader is exact: a payload that does not read as its masks say is rejected, never
// half-read. The H- numbers are findings of r6-rec-reverse.
package recformat

import "encoding/binary"

// cursor is a bounds-checked little-endian reader over b.
type cursor struct {
	b   []byte
	p   int
	bad bool
}

func (c *cursor) bytes(n int) []byte {
	if c.bad || n < 0 || n > len(c.b)-c.p {
		c.bad = true
		return nil
	}
	c.p += n
	return c.b[c.p-n : c.p]
}

func (c *cursor) u8() int {
	if v := c.bytes(1); v != nil {
		return int(v[0])
	}
	return 0
}

func (c *cursor) u16() int {
	if v := c.bytes(2); v != nil {
		return int(binary.LittleEndian.Uint16(v))
	}
	return 0
}

func (c *cursor) u32() uint32 {
	if v := c.bytes(4); v != nil {
		return binary.LittleEndian.Uint32(v)
	}
	return 0
}

func (c *cursor) u64() uint64 {
	if v := c.bytes(8); v != nil {
		return binary.LittleEndian.Uint64(v)
	}
	return 0
}
