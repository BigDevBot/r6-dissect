package recformat

import (
	"encoding/binary"
	"math"
)

// UpdateTag is the low byte of the tag of an entity update. 0x61 and 0x62 create an entity and
// 0x63 removes it.
const (
	UpdateTag = 0x60
	SpawnTag  = 0x61
)

// maxCoord is the largest believable coordinate, in metres.
const maxCoord = 10000

// PlayerUpdate is what one update of a player's character says about where it is.
type PlayerUpdate struct {
	HasPos bool
	Pos    [3]float32 // metres, the map's own axes, z up (H-201)
	HasYaw bool
	Yaw    float64 // degrees the character faces: 0 = +x, 90 = +y (H-209)
}

// playerListItemSize is the payload size of each list item type (H-204).
var playerListItemSize = map[int]int{0x00: 36, 0x04: 36, 0x03: 18, 0x07: 18, 0x0B: 22}

// ParsePlayerUpdate reads the payload of an update record (the bytes after its tag):
// [mask u8] + groups 0x80, 0x40, 0x20, 0x10, 0x08. A value is returned only when every group
// before it reads without error; ok is false when there is none.
func ParsePlayerUpdate(b []byte) (u PlayerUpdate, ok bool) {
	c := &cursor{b: b}
	m := c.u8()
	if c.bad || m&0x03 != 0 {
		return u, false
	}
	if m&0x80 != 0 {
		u.Pos, u.HasPos = readTransform(c)
		if c.bad {
			return PlayerUpdate{}, false
		}
	}
	if m&0x08 != 0 {
		if m&0x40 != 0 {
			c.bytes(12)
		}
		if m&0x20 != 0 {
			skipPlayerLists(c)
		}
		if m&0x10 != 0 {
			skipPlayerPacket(c)
		}
		if mask := c.u32(); !c.bad && mask&2 != 0 {
			u.Yaw, u.HasYaw = readYaw(c.bytes(16))
		}
	}
	return u, u.HasPos || u.HasYaw
}

// readTransform reads the transform group (H-201, H-202, H-232) and returns its position.
func readTransform(c *cursor) (pos [3]float32, ok bool) {
	s := c.u8()
	if s&0xE0 != 0 {
		c.bad = true
		return pos, false
	}
	if s&1 != 0 {
		if v := c.bytes(16); v != nil {
			pos, ok = [3]float32{f32(v, 0), f32(v, 4), f32(v, 8)}, true
			for _, x := range pos {
				// written so that NaN fails too
				if !(math.Abs(float64(x)) <= maxCoord) {
					ok = false
				}
			}
		}
	}
	if s&2 != 0 {
		c.bytes(16) // rotation
	}
	if s&4 != 0 {
		c.bytes(1)
	}
	if s&8 != 0 {
		c.bytes(2)
	}
	if s&0x10 != 0 {
		n := c.u8()
		for i := 0; i < n && !c.bad; i++ {
			switch c.u32() {
			case 0:
				c.bytes(32)
				if a, z := c.u8(), c.u8(); a == 1 && z == 0 {
					c.bytes(64)
				}
			case 1:
				c.bytes(80)
			case 2, 3:
			default:
				c.bad = true
			}
		}
	}
	return pos, ok && !c.bad
}

// skipPlayerLists skips the list group (H-203).
func skipPlayerLists(c *cursor) {
	n := c.u8()
	for i := 0; i < n && !c.bad; i++ {
		c.bytes(3)
		k := c.u8()
		for j := 0; j < k && !c.bad; j++ {
			t := c.u8()
			c.u32()
			size, known := playerListItemSize[t]
			if !known {
				c.bad = true
				return
			}
			c.bytes(size)
		}
		c.bytes(2)
	}
}

// skipPlayerPacket skips the P packet (H-206, H-231, H-233).
func skipPlayerPacket(c *cursor) {
	s := c.u8()
	if s&^0x1F != 0 {
		c.bad = true
		return
	}
	if s&1 != 0 {
		c.u8()
	}
	if s&2 != 0 {
		c.bytes(8 * c.u8())
	}
	if s&4 != 0 {
		c.bytes(c.u16())
	}
	if s&8 != 0 {
		c.bytes(12 * c.u8())
	}
	if s&16 != 0 {
		c.bytes(15 * c.u8())
	}
}

func f32(b []byte, off int) float32 {
	return math.Float32frombits(binary.LittleEndian.Uint32(b[off:]))
}

// readYaw returns the heading of rotate((0,1,0), q) for the quaternion in b, ok = false when b
// holds none or it points straight up or down.
func readYaw(b []byte) (yaw float64, ok bool) {
	if len(b) < 16 {
		return 0, false
	}
	x, y, z, w := float64(f32(b, 0)), float64(f32(b, 4)), float64(f32(b, 8)), float64(f32(b, 12))
	m2 := x*x + y*y + z*z + w*w
	if !(m2 >= 0.90 && m2 <= 1.10) {
		return 0, false
	}
	fx, fy := 2*(x*y-w*z)/m2, 1-2*(x*x+z*z)/m2
	if math.Abs(fx)+math.Abs(fy) <= 1e-4 {
		return 0, false
	}
	return math.Atan2(fy, fx) * 180 / math.Pi, true
}
