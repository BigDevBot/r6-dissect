package dissect

import (
	"bytes"
	"encoding/binary"
	"strings"
	"unicode/utf8"

	"github.com/rs/zerolog/log"
)

// playerRecordPattern starts a player record; readPlayer listens for it.
var playerRecordPattern = []byte{0x22, 0x07, 0x94, 0x9B, 0xDC}

// opSwapMarker follows the username in a full player record (Y7S4+).
var opSwapMarker = []byte{0x40, 0xF2, 0x15, 0x04}

// playerNameProperty precedes a length-prefixed copy of the player's name later in the record.
var playerNameProperty = []byte{0x26, 0xEE, 0xB0, 0xB9, 0xBD, 0x00, 0x00, 0x00, 0x00}

// accountIDProperty comes right before a player's account id (the header's playerid) in the
// player's record, some way after the profile id. Most seasons write a 0x22 in front of it.
// Found by julio208920/r6-dissect (MIT), commits e16104b and b3d8b0b.
var accountIDProperty = []byte{0xEE, 0xD4, 0x45, 0xC8, 0x08}

const accountIDWindow = 512

// accountIDAfter returns the account id in the accountIDWindow bytes from offset, or 0,
// without moving the reader.
func (r *Reader) accountIDAfter(offset int) uint64 {
	rest := r.b[min(offset, len(r.b)):min(offset+accountIDWindow, len(r.b))]
	if next := bytes.Index(rest, playerRecordPattern); next >= 0 {
		rest = rest[:next]
	}
	k := bytes.Index(rest, accountIDProperty)
	if k < 0 || k+len(accountIDProperty)+8 > len(rest) {
		return 0
	}
	return binary.LittleEndian.Uint64(rest[k+len(accountIDProperty):])
}

func readPlayer(r *Reader) error {
	markers := r.playerMarkers()
	idIndicator := markers.id
	spawnIndicator := []byte{0xAF, 0x98, 0x99, 0xCA}
	profileIDIndicator := []byte{0x8A, 0x50, 0x9B, 0xD0}
	//unknownIndicator := []byte{0x22, 0xEE, 0xD4, 0x45, 0xC8, 0x08} // maybe player appearance?
	playerObject := r.playerObjectBefore(r.offset - 5)
	username, err := r.String()
	if err != nil {
		return err
	}
	if username == "" && r.Header.CodeVersion >= Y7S4 && !r.opSwapBeforeNextPlayer() {
		// A record with no username and no operator block. Seen on Y11S4 late in a round,
		// repeating the profile of a player already read: a re-registration (likely a
		// reconnect), not a new player. It is not counted, so team assignment by record
		// order is unchanged. A real player whose username is empty still has the block.
		log.Debug().Int("offset", r.offset).Msg("skipping player record without operator block")
		return nil
	}
	if username == "" {
		// Some Y11S4 records leave the username field empty for a real player. The record
		// still names them in a later property, which in every other record repeats the
		// username. Without it the player was dropped and the kill feed named a stranger.
		username = r.nameInRecord()
	}
	r.playersRead++
	defer func() {
		if r.playersRead == 10 {
			r.deriveTeamRoles()
		}
	}()
	if r.Header.CodeVersion >= Y7S4 {
		if err := r.Seek(opSwapMarker); err != nil {
			return err
		}
		if err = r.Skip(8); err != nil {
			return err
		}
		swap, err := r.Bytes(1)
		if err != nil {
			return err
		}
		// Sometimes, 0x40, 0xF2, 0x15, 0x04 is sent twice.
		// Does not seem to be linked to role swap.
		if swap[0] == 0x9D {
			return nil
		}
	} else {
		if err := r.Seek([]byte{0x22, 0xA9, 0x26, 0x0B, 0xE4}); err != nil {
			return err
		}
	}
	op, err := r.Uint64() // Op before atk role swaps
	if err != nil {
		return err
	}
	// Operator 0 is an empty slot, except on Y11S4 for a player who disconnected and did not come
	// back: their record has a username and the id marker where a full record has it, then the
	// profile id, but no uiID marker, and the spawn marker after the profile id. Read it without
	// the spawn and the uiID, so the profile Seek stays inside this record, and keep the player
	// with operator 0. A join-in-progress record with operator 0 has no id marker before its
	// profile id; it stays an empty slot.
	noOperator := op == 0
	if noOperator && (username == "" || !r.markersInRecord(idIndicator, profileIDIndicator)) {
		log.Debug().Msg("empty player slot?")
		return nil
	}
	validPlayer, err := r.Bytes(1)
	if err != nil {
		return err
	}
	if validPlayer[0] != 0x22 {
		log.Warn().Uint64("op", op).Msg("strange invalid player located")
		return nil
	}
	if err := r.Seek(idIndicator); err != nil {
		return err
	}
	id, err := r.Bytes(4)
	if err != nil {
		return err
	}
	var slotID []byte
	if r.Header.CodeVersion >= Y10S4 {
		slotID = r.peekPlayerSlotID()
	}
	spawn := ""
	if !noOperator {
		if err := r.Seek(spawnIndicator); err != nil {
			return err
		}
		if spawn, err = r.String(); err != nil {
			return err
		}
		if spawn == "" {
			if err = r.Skip(10); err != nil {
				return err
			}
			valid, err := r.Bytes(1)
			if err != nil {
				return err
			}
			if !bytes.Equal(valid, []byte{0x1B}) {
				return nil
			}
		}
	}
	teamIndex := 0
	if r.playersRead > 5 {
		teamIndex = 1
	}
	// Records after the tenth are late joiners, which the record count would put on team 1
	// whatever their side. Their operator, when it is a real one, names the side.
	if r.playersRead > 10 {
		if role := Operator(op).Role(); role == Attack || role == Defense {
			if team := r.getTeamByRole(role); team >= 0 {
				teamIndex = team
			}
		}
	}
	// ui id (y9s3+?)
	// there seems to be more to this, but its a quick fix for atk op swaps for now
	var uiID uint64
	if r.Header.CodeVersion >= Y9S3 && !noOperator {
		if err = r.Seek(markers.uiID); err != nil {
			return err
		}
		if err = r.Skip(13); err != nil {
			return err
		}
		if uiID, err = r.Uint64(); err != nil {
			return err
		}
	}
	// Older versions of siege did not include profile ids
	profileID := ""
	startingRoom := ""
	var unknownId, accountID uint64
	if len(r.Header.RecordingProfileID) > 0 {
		if err = r.Seek(profileIDIndicator); err != nil {
			return err
		}
		profileID, err = r.String()
		if err != nil {
			return err
		}
		startingRoom = r.readStartingRoom(r.offset)
		accountID = r.accountIDAfter(r.offset)
		if err = r.Skip(5); err != nil { // 22eed445c8
			return err
		}
		unknownId, err = r.Uint64()
		if err != nil {
			return err
		}
	} else {
		log.Debug().Str("warn", "profileID not found, skipping").Send()
	}
	p := Player{
		ID:        unknownId,
		ProfileID: profileID,
		Username:  username,
		TeamIndex: teamIndex,
		Operator:  Operator(op),
		Spawn:     spawn,
		DissectID: bytes.Clone(id), // a copy: a slice of r.b would pin the whole round buffer after Read
		uiID:      uiID,
		slotID:    slotID,
		accountID: accountID,

		noOperatorRecord: noOperator,

		StartingRoom: startingRoom,
	}
	if p.Operator != Recruit && p.Operator.Role() == Defense {
		p.Spawn = r.Header.Site // We cannot detect the spawn here on defense
	}
	log.Debug().Str("username", username).
		Int("teamIndex", teamIndex).
		Interface("op", p.Operator).
		Str("profileID", profileID).
		Hex("DissectID", id).
		Uint64("ID", p.ID).
		Uint64("uiID", p.uiID).
		Hex("slotID", p.slotID).
		Str("spawn", spawn).
		Str("startingRoom", startingRoom).Send()
	found := false
	foundIndex := -1
	for i, existing := range r.Header.Players {
		if noOperator && (existing.Username == p.Username || bytes.Equal(existing.DissectID, p.DissectID)) {
			// an operator-0 record of a player already read: it has no spawn or uiID to give
			// (older seasons send these too), so the player is left as they are
			log.Debug().Int("index", i).Msg("operator-0 record of a known player")
			return nil
		}
		if existing.Username == p.Username ||
			(r.Header.CodeVersion < Y8S2 && existing.ID == p.ID && p.ID != 0) ||
			(r.Header.CodeVersion >= Y8S2 && bytes.Equal(existing.DissectID, p.DissectID)) ||
			(r.Header.CodeVersion <= Y7S2 && strings.HasPrefix(p.Username, existing.Username)) {
			r.Header.Players[i].ProfileID = p.ProfileID
			r.Header.Players[i].Username = p.Username
			r.Header.Players[i].Operator = p.Operator
			r.Header.Players[i].Spawn = p.Spawn
			r.Header.Players[i].DissectID = p.DissectID
			r.Header.Players[i].uiID = p.uiID
			if p.accountID != 0 {
				r.Header.Players[i].accountID = p.accountID
			}
			if p.slotID != nil {
				r.Header.Players[i].slotID = p.slotID
			}
			if r.Header.Players[i].StartingRoom == "" {
				r.Header.Players[i].StartingRoom = p.StartingRoom
			}
			found = true
			foundIndex = i
			break
		}
	}
	if !found && len(username) > 0 {
		r.Header.Players = append(r.Header.Players, p)
		foundIndex = len(r.Header.Players) - 1
	}
	if foundIndex >= 0 {
		r.readPlayerOrder = append(r.readPlayerOrder, foundIndex)
		r.trackPlayerObject(playerObject, r.Header.Players[foundIndex])
	}
	return err
}

func readAtkOpSwap(r *Reader) error {
	patternStart := r.offset - 5
	op, err := r.Uint64()
	if err != nil {
		return err
	}
	o := Operator(op)
	// before Y9S3 caster view overhaul
	if r.Header.CodeVersion < Y9S3 {
		if err = r.Skip(5); err != nil {
			return err
		}
		id, err := r.Bytes(4)
		if err != nil {
			return err
		}
		i := r.PlayerIndexByID(id)
		log.Debug().Hex("id", id).Interface("op", op).Msg("atk_op_swap")
		if i > -1 {
			r.Header.Players[i].Operator = o
			u := MatchUpdate{
				Type:          OperatorSwap,
				Username:      r.Header.Players[i].Username,
				Time:          r.timeRaw,
				TimeInSeconds: r.time,
				Operator:      o,
			}
			r.addUpdate(u)
			log.Debug().Interface("match_update", u).Send()
		}
		return nil
	}
	// after Y9S3 caster view overhaul
	// Y11S2: the swap is a property of the player object,
	// 23 <player object> F93911F2 08 <u64> 22 A9260BE4 08 <op>
	objectIndex := r.playerIndexByObject(r.opSwapPlayerObject(patternStart))
	found := false
	if err = r.Skip(402); err == nil {
		// id shows up in player data and in op swaps afaik
		var id uint64
		if id, err = r.Uint64(); err == nil {
			for i, p := range r.Header.Players {
				if p.uiID == id {
					r.swapOperator(i, o)
					found = true
					break
				}
			}
		}
	}
	if !found && objectIndex > -1 {
		// the packet was used through the player object, so a short read of
		// the id after it is not a failure
		r.swapOperator(objectIndex, o)
		return nil
	}
	return err
}

// opSwapBeforeNextPlayer reports whether opSwapMarker occurs between the reader's offset and the
// next player record (or the end of the round), without moving the reader.
func (r *Reader) opSwapBeforeNextPlayer() bool {
	return r.markersInRecord(opSwapMarker)
}

// markersInRecord reports whether the markers occur in this order between the reader's offset
// and the next player record (or the end of the round), without moving the reader.
func (r *Reader) markersInRecord(markers ...[]byte) bool {
	rest := r.recordRest()
	if len(rest) == 0 {
		return false
	}
	for _, m := range markers {
		k := bytes.Index(rest, m)
		if k < 0 {
			return false
		}
		rest = rest[k+len(m):]
	}
	return true
}

// recordRest returns the bytes from the reader's offset to the next player record (or the end).
func (r *Reader) recordRest() []byte {
	if r.offset >= len(r.b) {
		return nil
	}
	rest := r.b[r.offset:]
	if next := bytes.Index(rest, playerRecordPattern); next >= 0 {
		rest = rest[:next]
	}
	return rest
}

// nameInRecord returns the name in the record's playerNameProperty, or "" if there is none,
// without moving the reader.
func (r *Reader) nameInRecord() string {
	rest := r.recordRest()
	k := bytes.Index(rest, playerNameProperty)
	if k < 0 {
		return ""
	}
	s := rest[k+len(playerNameProperty):]
	if len(s) == 0 {
		return ""
	}
	n := int(s[0])
	if n == 0 || 1+n > len(s) || !utf8.Valid(s[1:1+n]) {
		return ""
	}
	return string(s[1 : 1+n])
}

func (r *Reader) swapOperator(i int, o Operator) {
	r.Header.Players[i].Operator = o
	u := MatchUpdate{
		Type:          OperatorSwap,
		Username:      r.Header.Players[i].Username,
		Time:          r.timeRaw,
		TimeInSeconds: r.time,
		Operator:      o,
	}
	r.addUpdate(u)
	log.Debug().Interface("match_update", u).Send()
}

// opSwapPlayerObject returns the player object an operator property
// starting at offset belongs to, or 0.
func (r *Reader) opSwapPlayerObject(offset int) uint64 {
	const prefix = 1 + handleSize + 4 + 1 + 8 // 23 <player object> F93911F2 08 <u64>
	if offset < prefix || offset > len(r.b) {
		return 0
	}
	b := r.b[offset-prefix : offset]
	if b[0] != 0x23 || !bytes.Equal(b[1+handleSize:1+handleSize+5], []byte{0xF9, 0x39, 0x11, 0xF2, 0x08}) {
		return 0
	}
	return readHandle(b[1 : 1+handleSize])
}
