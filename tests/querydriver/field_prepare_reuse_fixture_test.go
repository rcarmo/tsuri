package querydriver

import "testing"

func TestFieldPreparePostingReuseFixture(t *testing.T) {
	if err := fieldPreparePostingReuse(); err != nil {
		t.Fatal(err)
	}
}
func TestFieldPrepareLexicalReuseFixture(t *testing.T) {
	if err := fieldPrepareLexicalReuse(); err != nil {
		t.Fatal(err)
	}
}
