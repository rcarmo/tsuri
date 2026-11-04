package querydriver

import "testing"

func TestFieldReuseFixture(t *testing.T) {
	if err := fieldReuse(); err != nil {
		t.Fatal(err)
	}
}
