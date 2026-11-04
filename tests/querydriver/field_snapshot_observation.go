package querydriver

import "gitea.local/rcarmo/tsuri/state"

type fieldSnapshotObservation struct {
	mode                                             string
	beforeFiles, afterFiles                          map[string][]byte
	beforePlan, afterPlan, encodedPlan, restoredPlan []byte
	pointerBytes, reencodedPointers                  [][]byte
	mutations                                        map[string]bool
	published, candidate                             state.Pointer
}

func checkFieldSnapshot(o fieldSnapshotObservation) error { return nil }
