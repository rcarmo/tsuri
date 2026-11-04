package querydriver

import (
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func goodFieldSnapshotObservation(mode string) fieldSnapshotObservation {
	mutations := map[string]bool{}
	for _, name := range []string{"config", "quarantine", "retained", "live-roots", "field-keys", "filters", "sorts", "tokens", "anchors", "metadata", "client-bytes", "object-bytes", "counter-maps"} {
		mutations[name] = true
	}
	pointer := state.Pointer{Schema: state.PointerSchema, Revision: 2, Config: state.Config{Metadata: []string{"description"}}, Docs: state.Root{Role: format.RoleDocs}, Keys: state.Root{Role: format.RoleKeys}, URLs: state.Root{Role: format.RoleKeys}, Intervals: state.Root{Role: format.RoleIntervals}, IDs: state.Registry{Next: 2, Quarantine: []state.ReleasedID{{ID: 1, Key: "b", Revision: 2}}}, Retained: []state.Generation{{Revision: 1}, {Revision: 2}}}
	candidate := pointer
	candidate.Revision = 3
	return fieldSnapshotObservation{mode: mode, beforeFiles: map[string][]byte{"private/root.json": []byte("root"), "public/head.json": []byte("head")}, afterFiles: map[string][]byte{"private/root.json": []byte("root"), "public/head.json": []byte("head")}, beforePlan: []byte("plan"), afterPlan: []byte("plan"), encodedPlan: []byte("plan"), restoredPlan: []byte("plan"), pointerBytes: [][]byte{[]byte("published"), []byte("candidate")}, reencodedPointers: [][]byte{[]byte("published"), []byte("candidate")}, mutations: mutations, published: pointer, candidate: candidate}
}

func TestFieldSnapshotReviewedMismatches(t *testing.T) {
	for _, mode := range []string{"ownership", "json"} {
		t.Run(mode, func(t *testing.T) {
			if err := checkFieldSnapshot(goodFieldSnapshotObservation(mode)); err != nil {
				t.Fatalf("valid: %v", err)
			}
			faults := []string{"private-bytes", "public-bytes", "original-plan", "restored-plan", "published-json", "candidate-json", "missing-json", "schema", "revision", "selection", "roles", "quarantine", "retention"}
			if mode == "ownership" {
				for name := range goodFieldSnapshotObservation(mode).mutations {
					faults = append(faults, "mutation/"+name)
				}
			}
			for _, fault := range faults {
				t.Run(fault, func(t *testing.T) {
					o := goodFieldSnapshotObservation(mode)
					switch fault {
					case "private-bytes":
						o.afterFiles["private/root.json"] = []byte("changed")
					case "public-bytes":
						o.afterFiles["public/head.json"] = []byte("changed")
					case "original-plan":
						o.afterPlan = []byte("changed")
					case "restored-plan":
						o.restoredPlan = []byte("changed")
					case "published-json":
						o.reencodedPointers[0] = []byte("changed")
					case "candidate-json":
						o.reencodedPointers[1] = []byte("changed")
					case "missing-json":
						o.pointerBytes = nil
					case "schema":
						o.published.Schema = "bad"
					case "revision":
						o.candidate.Revision = 2
					case "selection":
						o.candidate.Config.Metadata = nil
					case "roles":
						o.candidate.URLs.Role = format.RoleDocs
					case "quarantine":
						o.published.IDs.Quarantine = nil
					case "retention":
						o.published.Retained = nil
					default:
						delete(o.mutations, strings.TrimPrefix(fault, "mutation/"))
					}
					id := "A-SC029-052"
					if mode == "json" {
						id = "A-SC029-053"
					}
					if err := checkFieldSnapshot(o); err == nil || !strings.Contains(err.Error(), id) {
						t.Fatalf("accepted %s/%s: %v", mode, fault, err)
					}
				})
			}
		})
	}
}
