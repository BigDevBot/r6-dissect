package test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/redraskal/r6-dissect/dissect"
)

// Tests on Y11S4 (Y11S4_Alpha05, code version 10050079) rounds from the macro-siege corpus. Those
// replays are real players' data, so they are never committed: set R6_DISSECT_CORPUS to a folder
// holding the named match folders (macro-siege keeps them in its fixtures/). A test skips when
// its match is not there.

// corpusRound opens <R6_DISSECT_CORPUS>/<match>/<match>-R<nn>.rec and reads it.
func corpusRound(t *testing.T, match string, round int) *dissect.Reader {
	t.Helper()
	root := os.Getenv("R6_DISSECT_CORPUS")
	if root == "" {
		t.Skip("R6_DISSECT_CORPUS not set")
	}
	path := filepath.Join(root, match, match+"-R"+twoDigits(round)+".rec")
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		t.Skipf("%s not in the corpus", filepath.Base(path))
	}
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	r, err := dissect.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Read(); !dissect.Ok(err) {
		t.Fatal(err)
	}
	return r
}

func twoDigits(n int) string {
	return string([]byte{byte('0' + n/10), byte('0' + n%10)})
}

// Late in these rounds a player already in the round is sent again as a record with an empty
// username and no operator block. readPlayer used to Seek to EOF on it and leave a warning.
func TestY11S4_ReconnectRecordLeavesNoWarning(t *testing.T) {
	for _, tc := range []struct {
		match string
		round int
	}{
		{"Match-2026-12-11_20-08-43-19900", 5},
		{"Match-2026-12-11_20-08-43-19900", 7},
		{"Match-2026-12-11_21-06-44-38020", 4},
		{"Match-2026-12-12_01-54-26-50592", 4},
		{"Match-2026-12-12_19-36-06-44260", 4},
		{"Match-2026-12-13_15-42-30-22760", 3},
		{"Match-2026-12-13_17-42-31-31128", 3},
		{"Match-2026-12-13_21-26-56-31128", 4},
		{"Match-2026-12-13_21-54-36-31128", 3},
	} {
		t.Run(tc.match+"-R"+twoDigits(tc.round), func(t *testing.T) {
			r := corpusRound(t, tc.match, tc.round)
			if len(r.Warnings) != 0 {
				t.Errorf("warnings: %+v", r.Warnings)
			}
		})
	}
}
