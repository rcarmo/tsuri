package querydriver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func TestFilterReviewedMismatches(t *testing.T) {
	w := &filterWorld{root: filepath.Join("..", "..")}
	if err := w.fixturePages("testdata/fixtures/filters"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if w.tmp != "" {
			if err := os.RemoveAll(w.tmp); err != nil {
				t.Error(err)
			}
		}
	})
	if err := w.buildAll(); err != nil {
		t.Fatal(err)
	}
	if err := w.applyUpdate(); err != nil {
		t.Fatal(err)
	}
	original, err := json.Marshal(w.expected)
	if err != nil {
		t.Fatal(err)
	}
	changed, err := analysis.ExtractText("changed body", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, id string
		change   func(*filterWorld)
		check    func(*filterWorld) error
	}{
		{"fields", "A-SC027-001", func(c *filterWorld) { c.expected.Fields["gull"] = json.RawMessage(`{"filters":{"tag":["fish"]}}`) }, (*filterWorld).fieldsMatch},
		{"URLs", "A-SC027-002", func(c *filterWorld) { c.expected.Requests[0].Results = []string{"/wrong.html"} }, (*filterWorld).requestsMatch},
		{"total", "A-SC027-002", func(c *filterWorld) { c.expected.Requests[0].Results = nil }, (*filterWorld).requestsMatch},
		{"facets", "A-SC027-003", func(c *filterWorld) { c.expected.Requests[5].Facets["tag"]["birds"] = 999 }, (*filterWorld).countsMatch},
		{"whole profile counts", "A-SC027-003", func(c *filterWorld) { c.expected.FilterValues["tag"]["birds"] = 999 }, (*filterWorld).countsMatch},
		{"post update", "A-SC027-005", func(c *filterWorld) { c.expected.After.FilterValues["tag"]["birds"] = 999 }, (*filterWorld).afterMatches},
		{"complete build roots", "A-SC027-006", func(c *filterWorld) { c.pages["gull"] = changed }, (*filterWorld).equalsFullRebuild},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := *w
			c.expected = filterExpected{}
			if err := json.Unmarshal(original, &c.expected); err != nil {
				t.Fatal(err)
			}
			c.pages = map[string]analysis.Extraction{}
			for k, v := range w.pages {
				c.pages[k] = v
			}
			tc.change(&c)
			if err := tc.check(&c); err == nil || !strings.Contains(err.Error(), tc.id) {
				t.Fatalf("reviewed %s mismatch gave %v, want named %s failure", tc.name, err, tc.id)
			}
		})
	}
}
