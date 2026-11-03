package querydriver

import "testing"

func TestFieldPageFixture(t *testing.T) {
	if err := fieldDeliveryPage(); err != nil {
		t.Fatal(err)
	}
}
func TestFieldHostFixture(t *testing.T) {
	if err := fieldDeliveryHost(); err != nil {
		t.Fatal(err)
	}
}
