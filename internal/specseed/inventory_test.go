package specseed

import (
	"path/filepath"
	"testing"
)

func TestInventoryUsesRuntimeTags(t *testing.T) {
	contracts, err := Inventory(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(contracts) != 29 {
		t.Fatalf("standalone count %d", len(contracts))
	}
	for _, id := range []string{"SC-001", "SC-003", "SC-004", "SC-006", "SC-016", "SC-022", "SC-028"} {
		found := false
		for _, c := range contracts {
			if c.ID == id {
				found = true
				if !c.Browser {
					t.Fatalf("%s missing browser requirement", id)
				}
			}
		}
		if !found {
			t.Fatalf("missing %s", id)
		}
	}
	for _, c := range contracts {
		if c.ID == "SC-015" {
			t.Fatal("external profile leaked")
		}
		if c.ID == "SC-029" && (!c.Native || c.Browser) {
			t.Fatalf("plain text tags %+v", c)
		}
	}
}
