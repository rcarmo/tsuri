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
	if len(contracts) != 34 {
		t.Fatalf("standalone count %d, want 34", len(contracts))
	}
	for _, id := range []string{"SC-001", "SC-003", "SC-004", "SC-006", "SC-016", "SC-022", "SC-028", "SC-082"} {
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
	nativeLayout := map[string]bool{"SC-072": true, "SC-074": true, "SC-075": true, "SC-080": true, "SC-081": true, "SC-083": true}
	for _, c := range contracts {
		if nativeLayout[c.ID] {
			if !c.Native || c.Browser {
				t.Fatalf("layout contract %s: %+v", c.ID, c)
			}
			delete(nativeLayout, c.ID)
		}
		if c.ID == "SC-015" {
			t.Fatal("external profile leaked")
		}
		if c.ID == "SC-029" && (!c.Native || c.Browser) {
			t.Fatalf("plain text tags %+v", c)
		}
	}
	if len(nativeLayout) != 0 {
		t.Fatalf("missing layout scenarios: %v", nativeLayout)
	}
}
