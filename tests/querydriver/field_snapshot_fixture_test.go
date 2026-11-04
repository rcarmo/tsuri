package querydriver

import "testing"

func TestFieldSnapshotOwnershipFixture(t *testing.T) {
	if err := fieldSnapshotOwnership(); err != nil {
		t.Fatal(err)
	}
}
func TestFieldSnapshotJSONFixture(t *testing.T) {
	if err := fieldSnapshotJSON(); err != nil {
		t.Fatal(err)
	}
}
