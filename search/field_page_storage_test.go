package search

import (
	"context"
	"reflect"
	"testing"
)

func TestFieldPageDefersOwnedLocations(t *testing.T) {
	e, f := fieldQueryFixture(t)
	ctx := context.Background()
	c := newQueryCursor(e, Request{Text: "heron marsh", Profile: "en", Sort: &Sort{Field: "rank"}, Page: &Page{Offset: 1, Limit: 1}, Facets: true}, false)
	defer c.close()
	checked := false
	for i := 0; i < 200; i++ {
		step, err := c.advance(ctx, false)
		if err != nil {
			t.Fatal(err)
		}
		if c.phase == 9 && !checked {
			checked = true
			if len(c.ranked) != 3 {
				t.Fatalf("missing all-match ranking: %d", len(c.ranked))
			}
			for id, score := range c.ranked {
				if len(score.locations) != 0 || len(score.positions) != 0 {
					t.Fatalf("A-SC029-028 doc %d materialised field/body locations before page selection: fields=%d body=%d", id, len(score.locations), len(score.positions))
				}
			}
		}
		if step.Done {
			r := step.Response
			if !checked || r.Total != 3 || len(r.Results) != 1 || r.Results[0].DocID != 1 || r.Facets["tag"]["bird"] != 3 {
				t.Fatalf("page: %+v checked=%v", r, checked)
			}
			hit := r.Results[0]
			if len(hit.Locations) != 2 || !reflect.DeepEqual(hit.Positions, []uint32{0}) || !reflect.DeepEqual(hit.Weights, []float64{24}) {
				t.Fatalf("selected locations: %+v", hit)
			}
			hit.Positions[0] = 99
			if hit.Locations[0].Positions[0] != 0 {
				t.Fatal("body aliases field locations")
			}
			if c.ranked != nil || c.fieldClauses != nil {
				t.Fatal("completed page retains ranking scratch")
			}
			return
		}
		if step.Need == nil {
			t.Fatal("no progress")
		}
		path, limit := "", int64(0)
		if n := step.Need.Metadata; n != nil {
			path, limit = n.Path, n.Limit
		} else {
			n := step.Need.Record
			path, limit = n.Desc.Path(), int64(n.Desc.StoredSize)
		}
		bytes, fetchErr := f.Fetch(ctx, path, limit)
		if err := c.accept(ctx, step.Need, bytes, fetchErr, false); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("field page did not finish")
}
