package querydriver

import "testing"

func TestFieldCheckpointFixture(t *testing.T) {
	w := &fieldCheckpointWorld{}
	if err := w.checkpoint(); err != nil {
		t.Fatal(err)
	}
}
func TestFieldSelectionFixture(t *testing.T) {
	w := &fieldCheckpointWorld{}
	if err := w.selection(); err != nil {
		t.Fatal(err)
	}
}
