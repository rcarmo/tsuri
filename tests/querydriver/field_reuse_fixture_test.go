package querydriver

import "testing"

func TestFieldReuseFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	if err := fieldReuse(); err != nil {
		t.Fatal(err)
	}
}
