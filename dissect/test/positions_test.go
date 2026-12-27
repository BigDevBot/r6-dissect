package test

import (
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/redraskal/r6-dissect/dissect"
)

// readWithPositions reads a round with its timeline and positions; it skips when path is missing.
func readWithPositions(t *testing.T, path string) (*dissect.Reader, *dissect.Timeline, *dissect.Positions) {
	t.Helper()
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		t.Skipf("%s not there", filepath.Base(path))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := dissect.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	r.EnableTimeline()
	r.EnablePositions()
	if err := r.Read(); !dissect.Ok(err) {
		t.Fatal(err)
	}
	tl, err := r.Timeline()
	if err != nil {
		t.Fatal(err)
	}
	p, err := r.Positions()
	if err != nil {
		t.Fatal(err)
	}
	return r, tl, p
}

func corpusPositions(t *testing.T, match string, round int) (*dissect.Reader, *dissect.Timeline, *dissect.Positions) {
	t.Helper()
	root := os.Getenv("R6_DISSECT_CORPUS")
	if root == "" {
		t.Skip("R6_DISSECT_CORPUS not set")
	}
	return readWithPositions(t, filepath.Join(root, match, match+"-R"+twoDigits(round)+".rec"))
}

func trackOf(p *dissect.Positions, username string) *dissect.PlayerTrack {
	for i := range p.Players {
		if p.Players[i].Username == username {
			return &p.Players[i]
		}
	}
	return nil
}

// checkTracks checks what must hold in any round: samples in order, on the clock and at most
// PositionsHz a second; a track that ends with its player's death in the timeline; and a player
// who stood still while they planted or disabled the defuser.
func checkTracks(t *testing.T, tl *dissect.Timeline, p *dissect.Positions) {
	t.Helper()
	for _, pl := range p.Players {
		if len(pl.Samples) == 0 {
			continue
		}
		if last := pl.Samples[len(pl.Samples)-1]; pl.Samples[0].ElapsedMs < p.StartMs || last.ElapsedMs > pl.End.ElapsedMs || pl.End.ElapsedMs > p.EndMs {
			t.Errorf("a track runs from %d to %d, its end is %d and the round %d to %d", pl.Samples[0].ElapsedMs, last.ElapsedMs, pl.End.ElapsedMs, p.StartMs, p.EndMs)
		}
		for i := dissect.PositionsHz; i < len(pl.Samples); i++ {
			// PositionsHz+1 samples span more than PositionsHz-1 whole bins
			if d := pl.Samples[i].ElapsedMs - pl.Samples[i-dissect.PositionsHz].ElapsedMs; d <= 800 {
				t.Errorf("%d samples in %d ms at %d", dissect.PositionsHz+1, d, pl.Samples[i].ElapsedMs)
			}
		}
	}
	dead := map[string]bool{}
	for _, e := range tl.Events {
		who := e.Target
		switch e.Type {
		case dissect.Death:
			who = e.Actor
		case dissect.Kill:
		case dissect.DefuserPlantComplete, dissect.DefuserDisableComplete:
			pl := trackOf(p, e.Actor)
			if pl == nil {
				continue
			}
			for i := len(pl.Samples) - 1; i > 0; i-- {
				a, b := pl.Samples[i-1], pl.Samples[i]
				if b.ElapsedMs <= e.ElapsedMs && a.ElapsedMs >= e.ElapsedMs-3000 && math.Hypot(b.Pos[0]-a.Pos[0], b.Pos[1]-a.Pos[1]) > 0.2 {
					t.Errorf("moved from %v to %v while on the defuser, done at %d", a, b, e.ElapsedMs)
				}
			}
			continue
		default:
			continue
		}
		if pl := trackOf(p, who); pl != nil && pl.End != nil && !dead[who] {
			dead[who] = true
			if pl.End.Reason != "death" || pl.End.ElapsedMs != e.ElapsedMs || pl.End.Tick != e.Tick {
				t.Errorf("a track ends at %+v, its player died at %d", *pl.End, e.ElapsedMs)
			}
		}
	}
}

func TestPositions_Fixtures(t *testing.T) {
	for _, name := range []string{
		"Y11S2/custom_early_plant", "Y11S2/custom_solid_snake",
		"Y11S3/custom_clubhouse_short", "Y11S3/custom_fortress_plant", "Y11S3/custom_lair_plant_stop",
	} {
		t.Run(filepath.Base(name), func(t *testing.T) {
			r, tl, p := readWithPositions(t, filepath.Join("data/replays/valid", name+".rec"))
			if len(p.Players) != 10 {
				t.Errorf("%d players", len(p.Players))
			}
			// one round has a Skopos, whose facing cannot be read; nothing else may be amiss
			skopos := 0
			for _, pl := range r.Header.Players {
				if pl.Operator == dissect.Skopos {
					skopos++
				}
			}
			for _, w := range p.Warnings {
				if w.Kind != dissect.PositionsWarnNoYaw {
					t.Errorf("warning %+v", w)
				}
			}
			if len(p.Warnings) != skopos {
				t.Errorf("%d warnings for %d Skopos", len(p.Warnings), skopos)
			}
			for i, pl := range p.Players {
				if pl.Status != "observed" || len(pl.Samples) < 50 {
					t.Errorf("player %d: %s, %d samples", i, pl.Status, len(pl.Samples))
				}
			}
			checkTracks(t, tl, p)
		})
	}
}

// Rounds of the private corpus that need something special. want counts the warnings by kind.
func TestY11S4_Positions(t *testing.T) {
	for _, tc := range []struct {
		why     string
		match   string
		round   int
		tracked int
		want    map[string]int
	}{
		// julio208920's reader gave no positions in the first three
		{"disconnected", "Match-2026-12-11_20-08-43-19900", 5, 9, map[string]int{"disconnected": 1}},
		{"disconnected and hologram", "Match-2026-12-11_20-08-43-19900", 7, 9, map[string]int{"disconnected": 1, "secondCharacter": 1}},
		{"disconnected", "Match-2026-12-13_15-42-30-22760", 3, 9, map[string]int{"disconnected": 1}},
		{"Skopos", "Match-2026-12-12_16-28-04-7760", 5, 10, map[string]int{"characterSwitch": 3, "noYaw": 1}},
		{"renamed", "Match-2026-12-12_01-54-26-50592", 5, 10, map[string]int{"derivedDeath": 1}},
		{"left before spawning", "Match-2026-12-10_22-52-21-26548", 3, 9, map[string]int{"noCharacter": 1}},
		{"clock goes back at the plant", "Match-2026-12-13_20-36-32-31128", 4, 10, nil},
		{"plant after 0:00", "Match-2026-12-12_19-36-06-44260", 3, 10, map[string]int{"clockStopped": 1}},
		{"over in the prep phase", "Match-2026-12-13_21-18-33-31128", 2, 3, map[string]int{"disconnected": 2, "noSamples": 5}},
	} {
		t.Run(tc.match+"-R"+twoDigits(tc.round), func(t *testing.T) {
			_, tl, p := corpusPositions(t, tc.match, tc.round)
			tracked, got := 0, map[string]int{}
			for _, pl := range p.Players {
				if len(pl.Samples) > 0 {
					tracked++
				}
			}
			for _, w := range p.Warnings {
				got[w.Kind]++
			}
			delete(got, dissect.PositionsWarnGap)
			if len(p.Players) != 10 || tracked != tc.tracked {
				t.Errorf("%s: %d of %d players tracked, want %d of 10", tc.why, tracked, len(p.Players), tc.tracked)
			}
			for _, k := range []map[string]int{got, tc.want} {
				for kind := range k {
					if got[kind] != tc.want[kind] {
						t.Errorf("%s: %d %s warnings, want %d", tc.why, got[kind], kind, tc.want[kind])
					}
				}
			}
			checkTracks(t, tl, p)
		})
	}
}
