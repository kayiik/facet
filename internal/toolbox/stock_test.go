package toolbox

import (
	"strings"
	"testing"
)

// The Wikimedia pick is the candidate whose title best matches the query,
// not the first one the search happened to return (C3-11): an unrelated
// first result used to be downloaded as if it were the match.
func TestChooseStockCandidate(t *testing.T) {
	cands := []stockCandidate{
		{ClipID: "wiki_1", Title: "Desert dunes at noon"},
		{ClipID: "wiki_2", Title: "Ocean waves crashing on rocks"},
		{ClipID: "wiki_3", Title: "Ocean sunset over the bay"},
	}
	chosen, err := chooseStockCandidate("ocean waves", cands)
	if err != nil {
		t.Fatal(err)
	}
	if chosen.ClipID != "wiki_2" || chosen.Title != "Ocean waves crashing on rocks" {
		t.Fatalf("chose %+v, want the ocean-waves clip", chosen)
	}
	// The same choice whatever order the search returned them in.
	chosen, err = chooseStockCandidate("ocean waves", []stockCandidate{cands[1], cands[0], cands[2]})
	if err != nil || chosen.ClipID != "wiki_2" {
		t.Fatalf("reordered chose %+v (%v), want wiki_2", chosen, err)
	}
	// A tie breaks on title, so the pick is deterministic.
	tied := []stockCandidate{
		{ClipID: "wiki_9", Title: "Ocean breeze"},
		{ClipID: "wiki_8", Title: "Ocean air"},
	}
	chosen, err = chooseStockCandidate("ocean", tied)
	if err != nil || chosen.ClipID != "wiki_8" {
		t.Fatalf("tied chose %+v (%v), want wiki_8 (title order)", chosen, err)
	}
	// Below the floor — fewer than half the query tokens in any title —
	// the search fails instead of returning an unrelated clip.
	if _, err := chooseStockCandidate("quantum entanglement", cands); err == nil {
		t.Fatal("an unrelated best title was accepted")
	} else if !strings.Contains(err.Error(), "Desert dunes at noon") && !strings.Contains(err.Error(), "Ocean") {
		t.Fatalf("failure does not name the best title: %v", err)
	}
}
