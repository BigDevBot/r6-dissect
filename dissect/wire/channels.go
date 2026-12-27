package wire

import "encoding/binary"

// Channel hashes, the first four bytes of a channel's id: crc32 of the channel's name. The
// names were found by r6-rec-reverse (MIT, see dissect/recformat).
const (
	ControllerChannel uint32 = 0x35C4A4AC // "ControllerChannel": which entity each account controls
	EntityChannel     uint32 = 0xE3C4A520 // "EntityChannel": entity creation, updates and removal
)

// Hash is the channel's name hash, 0 for the leading channel without a header.
func (c Channel) Hash() uint32 { return binary.LittleEndian.Uint32(c.ID[:]) }

// Prelude returns the blocks before the first channel header: the state of the round when the
// recording starts. Each is [u32 len][u32 0][len bytes]; after the last come a zero u32 and the
// header, whose fifth byte is the number of blocks. The blocks are returned as envelopes with
// tick 0, so ParseGroup reads the one that holds entities. ok is false when the bytes do not
// split exactly.
func Prelude(b []byte, l Layout) (blocks []Envelope, ok bool) {
	first := -1
	for _, c := range l.Channels {
		if c.HasHeader {
			first = c.Start
			break
		}
	}
	if first < 0 || first+channelHeaderLen > len(b) {
		return nil, false
	}
	p := 0
	for i := 0; i < int(b[first+4]); i++ {
		if first-p < 8 || !allZero(b[p+4:p+8]) {
			return nil, false
		}
		n := int(binary.LittleEndian.Uint32(b[p:]))
		if n > first-p-8 {
			return nil, false
		}
		end := p + 8 + n
		blocks = append(blocks, Envelope{Start: p - 4, End: end, Payload: b[p+8 : end : end]})
		p = end
	}
	if p+4 != first || !allZero(b[p:first]) {
		return nil, false
	}
	return blocks, true
}
