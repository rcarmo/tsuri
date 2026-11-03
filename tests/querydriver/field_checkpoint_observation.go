package querydriver

import (
	"fmt"
	"gitea.local/rcarmo/tsuri/state"
)

type fieldCheckpointObservation struct {
	saved, reopened []byte
	before, after   map[string][]byte
	corruptions     []state.Code
	stale           state.Code
	noPartial       bool
}

func checkFieldCheckpoint(o fieldCheckpointObservation) error { return nil }

var _ = fmt.Errorf
