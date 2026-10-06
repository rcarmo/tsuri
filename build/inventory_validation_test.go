package build

import (
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func TestPrivateHotExactInventoryRejectsOrphan(t *testing.T) {
	st, _ := privateHotState(t)
	st.Options.PostingsLayout = state.HotPostingsLayout
	if _, err := CheckWithColumns(st); err != nil {
		t.Fatal(err)
	}
	st.Inventory["objects/unreachable.cbor.gz"] = 1
	if _, err := CheckWithColumns(st); CodeOf(err) != CodeInvalidState {
		t.Fatalf("private orphan inventory admitted: %v", err)
	}
}

// A-SC026-024: candidate inventory is exactly its live immutable closure.
func TestCheckWithColumnsRejectsExtraInventory(t *testing.T) {
	st := validationCorpus(t, 3)
	_, descriptor, err := format.Encode(&format.PostingsLeaf{Analyser: "orphan", Profile: "en", Terms: []format.TermPostings{{Key: "orphan", Surfaces: []string{"orphan"}, Docs: []format.DocPosting{{DocDelta: 999, WordCount: 1, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}}}})
	if err != nil {
		t.Fatal(err)
	}
	st.Inventory[descriptor.Path()] = descriptor.StoredSize
	v, err := CheckWithColumns(st)
	if CodeOf(err) != CodeInvalidState {
		t.Fatalf("unreachable immutable path admitted: %v", err)
	}
	if v.QueryValues != nil || v.Postings != nil {
		t.Fatal("failed exact validation returned successful roots")
	}
}
