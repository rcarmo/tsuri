package querydriver

import "testing"

func TestFieldCandidateNativeExecution(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, tc := range []struct{ id, name string }{
		{"A-SC029-067", "TestFieldClauseTrackingStorage"},
		{"A-SC029-068", "TestFieldSingleUnitDirectStorage"},
		{"A-SC029-073", "TestRankPackedMultiUnitStorage"},
		{"A-SC029-074", "TestFieldMultiUnitDirectStorage"},
		{"A-SC029-075", "TestFieldCandidateRecordStorage"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if err := fieldStorageRun(tc.id, "./search", tc.name); err != nil {
				t.Fatal(err)
			}
		})
	}
}
