package querydriver

import "testing"

func TestFieldMatcherNativeExecution(t *testing.T) {
	for _, tc := range []struct{ id, name string }{
		{"A-SC029-069", "TestMatcherWordCountReservation"},
		{"A-SC029-070", "TestForwardPrefixPackedStorage"},
		{"A-SC029-071", "TestPrefixSurfaceFactorReuse"},
		{"A-SC029-072", "TestPhrasePackedOutputStorage"},
		{"A-SC029-072", "TestPhrasePositionOverflow"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if err := fieldStorageRun(tc.id, "./search", tc.name); err != nil {
				t.Fatal(err)
			}
		})
	}
}
