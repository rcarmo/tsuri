package querydriver

import (
	"bytes"
	"fmt"
	"gitea.local/rcarmo/tsuri/state"
	"reflect"
	"slices"
)

type fieldCheckpointObservation struct {
	saved, reopened []byte
	before, after   map[string][]byte
	corruptions     []state.Code
	stale           state.Code
	noPartial       bool
}

func checkFieldCheckpoint(o fieldCheckpointObservation) error {
	if len(o.saved) == 0 || !bytes.Equal(o.saved, o.reopened) || len(o.before) == 0 || !reflect.DeepEqual(o.before, o.after) {
		return fmt.Errorf("A-SC029-012 reopened checkpoint or stored bytes differ")
	}
	want := []state.Code{state.CodeCorruptState, state.CodeCorruptState, state.CodeInvalidPlan, state.CodeInvalidPlan, state.CodeInvalidPlan}
	if !slices.Equal(o.corruptions, want) || !o.noPartial {
		return fmt.Errorf("A-SC029-013 corruption codes/partial output: %v partial=%v", o.corruptions, !o.noPartial)
	}
	if o.stale != state.CodeConflict {
		return fmt.Errorf("A-SC029-014 stale checkpoint code %s", o.stale)
	}
	return nil
}
