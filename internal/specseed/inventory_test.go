package specseed

import (
	"path/filepath"
	"reflect"
	"testing"
)

func TestInventoryRequiresIndependentAssertions(t *testing.T) {
	valid := `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC001-001","A-SC001-002"]}]}`
	for _, tc := range []struct{ name, data string }{
		{"valid", valid},
		{"missing", ""},
		{"schema", `{"schema":"planning-only","scenarios":[]}`},
		{"empty", `{"schema":"tsuri-release-assertions-v1","scenarios":[]}`},
		{"no assertions", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":[]}]}`},
		{"duplicate", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC001-001","A-SC001-001"]}]}`},
		{"foreign assertion", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC002-001"]}]}`},
		{"bad assertion", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC001-x"]}]}`},
		{"extra scenario", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC001-001"]},{"id":"SC-002","assertions":["A-SC002-001"]}]}`},
		{"duplicate scenario", `{"schema":"tsuri-release-assertions-v1","scenarios":[{"id":"SC-001","assertions":["A-SC001-001"]},{"id":"SC-001","assertions":["A-SC001-001"]}]}`},
		{"unknown field", `{"schema":"tsuri-release-assertions-v1","scenarios":[],"accepted":true}`},
		{"trailing data", valid + `{}`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root, doc := fixture(t)
			save(t, root, doc)
			if tc.data != "" {
				write(t, root, "specs/tsuri-release-assertions.json", tc.data)
			}
			got, err := Inventory(root)
			if tc.name != "valid" {
				if err == nil {
					t.Fatal("accepted invalid independent assertion inventory")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			if len(got) != 1 || !reflect.DeepEqual(got[0].Assertions, []string{"A-SC001-001", "A-SC001-002"}) {
				t.Fatalf("independent assertions not loaded: %+v", got)
			}
		})
	}
}

func TestInventoryUsesRuntimeTags(t *testing.T) {
	contracts, err := Inventory(filepath.Join("..", ".."))
	if err != nil {
		t.Fatal(err)
	}
	if len(contracts) != 35 {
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
	counts := map[string]int{"SC-070": 4, "SC-071": 5, "SC-072": 5, "SC-073": 5, "SC-074": 5, "SC-075": 4}
	for _, c := range contracts {
		if want, ok := counts[c.ID]; ok {
			if !c.Native || c.Browser || len(c.Assertions) != want {
				t.Fatalf("layout contract %s: %+v", c.ID, c)
			}
			delete(counts, c.ID)
		}
		if c.ID == "SC-015" {
			t.Fatal("external profile leaked")
		}
		if c.ID == "SC-029" && (!c.Native || c.Browser) {
			t.Fatalf("plain text tags %+v", c)
		}
	}
	if len(counts) != 0 {
		t.Fatalf("missing layout scenarios: %v", counts)
	}
}
