package querydriver

import (
	"gitea.local/rcarmo/tsuri/state"
	"strings"
	"testing"
)

func checkpointObservationFixture() fieldCheckpointObservation {
	return fieldCheckpointObservation{saved: []byte("canonical plan"), reopened: []byte("canonical plan"), before: map[string][]byte{"candidate": []byte("stored")}, after: map[string][]byte{"candidate": []byte("stored")}, corruptions: []state.Code{state.CodeCorruptState, state.CodeCorruptState, state.CodeInvalidPlan, state.CodeInvalidPlan, state.CodeInvalidPlan}, stale: state.CodeConflict, noPartial: true}
}
func TestFieldCheckpointReviewedMismatches(t *testing.T) {
	for _, mode := range []string{"changed-plan", "empty-plan", "mutated-store", "missing-corruption", "accepted-missing", "wrong-code", "partial-plan", "stale-admitted"} {
		t.Run(mode, func(t *testing.T) {
			o := checkpointObservationFixture()
			if err := checkFieldCheckpoint(o); err != nil {
				t.Fatal("valid", err)
			}
			switch mode {
			case "changed-plan":
				o.reopened = []byte("different")
			case "empty-plan":
				o.saved = nil
				o.reopened = nil
			case "mutated-store":
				o.after["candidate"] = []byte("changed")
			case "missing-corruption":
				o.corruptions = o.corruptions[:4]
			case "accepted-missing":
				o.corruptions[0] = ""
			case "wrong-code":
				o.corruptions[2] = state.CodeCorruptState
			case "partial-plan":
				o.noPartial = false
			case "stale-admitted":
				o.stale = ""
			}
			if err := checkFieldCheckpoint(o); err == nil || !strings.Contains(err.Error(), "A-SC029-") {
				t.Fatalf("mismatch admitted/unnamed: %v", err)
			}
		})
	}
}
