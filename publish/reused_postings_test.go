package publish

import (
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

// A-SC007-007: immutable parent bytes do not prove current logical postings.
func TestPlanRejectsStaleReusedPostings(t *testing.T) {
	st := state.New("reuse", build.Defaults(state.Options{LeafBytes: 4096}))
	first, _ := plan(t, st, "a", "heron tide")
	second, _ := plan(t, first.Candidate, "a", "heron tide")
	if !second.Unchanged {
		t.Fatal("no-op fixture changed")
	}
	// A title-only edit changes fragments/columns but reuses body postings.
	u := build.Upsert{SourceKey: "a", URL: "/a", Title: "new", Extraction: first.Candidate.Docs[0].Extraction}
	sink := &build.MemorySink{}
	changed, err := build.Prepare(t.Context(), first.Candidate, []build.Change{{Upsert: &u}}, sink)
	if err != nil || changed.Unchanged {
		t.Fatalf("title-only fixture: %v", err)
	}
	if err := CheckPlan(changed, sink, first.Candidate.Inventory); err != nil {
		t.Fatal(err)
	}
	for _, d := range changed.Candidate.Docs {
		d.Analysis.Terms[0].Weight++
	}
	if err := CheckPlan(changed, sink, first.Candidate.Inventory); CodeOf(err) != CodeInvalidPlan || !strings.Contains(err.Error(), "leaf does not match the analyses") {
		t.Fatalf("stale reused occurrences did not reach posting gate: %v", err)
	}
}

func TestPlanRejectsMissingReusedPostingInventory(t *testing.T) {
	first, _ := plan(t, state.New("reuse", build.Defaults(state.Options{})), "a", "heron tide")
	sink := &build.MemorySink{}
	changed, err := build.Prepare(t.Context(), first.Candidate, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "new", Extraction: first.Candidate.Docs[0].Extraction}}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	// Find a reused posting leaf from the unaffected lexical tree, not a fragment.
	for _, leaves := range changed.Candidate.Postings {
		for _, e := range leaves {
			path := e.Descriptor().Path()
			uploaded := false
			for _, u := range changed.Uploads {
				uploaded = uploaded || u.Path == path
			}
			if uploaded || e.Kind != format.KindPostings {
				continue
			}
			delete(changed.Candidate.Inventory, path)
			for i, r := range changed.Reused {
				if r == path {
					changed.Reused = append(changed.Reused[:i], changed.Reused[i+1:]...)
					break
				}
			}
			changed.Obsolete = append(changed.Obsolete, path)
			if err := CheckPlan(changed, sink, first.Candidate.Inventory); CodeOf(err) != CodeInvalidPlan {
				t.Fatalf("missing reachable reused posting admitted: %v", err)
			}
			return
		}
	}
	t.Fatal("fixture has no reused posting leaf")
}
