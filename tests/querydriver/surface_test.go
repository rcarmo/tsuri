package querydriver

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/search"
)

func TestSurfaceReviewedMismatches(t *testing.T) {
	w := &queryWorld{root: filepath.Join("..", "..")}
	for _, setup := range []func() error{w.reviewedFixtures, w.variantsAndCompounds, w.runQueries, w.documentsMatch, w.rankingAndHighlights} {
		if err := setup(); err != nil {
			t.Fatal(err)
		}
	}
	expected, err := json.Marshal(w.expected)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, id string
		change   func(*queryWorld)
		check    func(*queryWorld) error
	}{
		{"URLs", "A-SC021-001", func(c *queryWorld) { c.expected.Queries[0].Results = []string{"/wrong.html"} }, (*queryWorld).documentsMatch},
		{"missing empty response", "A-SC021-001", func(c *queryWorld) { delete(c.got, "Q10") }, (*queryWorld).documentsMatch},
		{"total", "A-SC021-001", func(c *queryWorld) { c.totals["Q01"] = 99 }, (*queryWorld).documentsMatch},
		{"ranking", "A-SC021-002", func(c *queryWorld) { c.expected.Queries[2].Results = []string{"/runner.html", "/run.html"} }, (*queryWorld).rankingAndHighlights},
		{"surface spans", "A-SC021-002", func(c *queryWorld) { c.expected.Queries[0].Highlights["/run.html"] = []string{"wrong"} }, (*queryWorld).rankingAndHighlights},
		{"missing highlighted result", "A-SC021-002", func(c *queryWorld) { c.got["Q01"] = nil }, (*queryWorld).rankingAndHighlights},
		{"missing ranking response", "A-SC021-002", func(c *queryWorld) { delete(c.got, "Q01") }, (*queryWorld).rankingAndHighlights},
	} {
		t.Run(tc.name, func(t *testing.T) {
			c := *w
			c.expected.Queries = nil
			if err := json.Unmarshal(expected, &c.expected); err != nil {
				t.Fatal(err)
			}
			c.got = map[string][]search.Result{}
			for k, v := range w.got {
				c.got[k] = v
			}
			c.totals = map[string]int{}
			for k, v := range w.totals {
				c.totals[k] = v
			}
			tc.change(&c)
			if err := tc.check(&c); err == nil || !strings.Contains(err.Error(), tc.id) {
				t.Fatalf("reviewed %s mismatch gave %v, want named %s failure", tc.name, err, tc.id)
			}
		})
	}
}
