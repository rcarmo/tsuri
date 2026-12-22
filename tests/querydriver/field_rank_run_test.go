package querydriver

import "testing"

// A successful go command without these native tests is not execution evidence.
func TestFieldRankNativeExecution(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, tc := range []struct{ id, name string }{
		{"A-SC029-062", "TestFieldRankSingleClauseBorrowsScratchCost"},
		{"A-SC029-063", "TestRankSparseConjunctionStorage"},
		{"A-SC029-064", "TestFieldSparseCrossClauseStorage"},
	} {
		t.Run(tc.id, func(t *testing.T) {
			if err := fieldStorageRun(tc.id, "./search", tc.name); err != nil {
				t.Fatal(err)
			}
		})
	}
}
