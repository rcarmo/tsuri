package querydriver

import "testing"

func TestFieldPreparePostingReuseFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	if err := fieldPreparePostingReuse(); err != nil {
		t.Fatal(err)
	}
}
func TestFieldPrepareLexicalReuseFixture(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	if err := fieldPrepareLexicalReuse(); err != nil {
		t.Fatal(err)
	}
}
