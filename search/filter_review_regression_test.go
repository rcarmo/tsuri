package search

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestFilterReviewNativeWithoutRequest(t *testing.T) {
	for _, state := range []string{"fresh", "ended"} {
		t.Run(state, func(t *testing.T) {
			e := &Engine{}
			if state == "ended" {
				e.begin()
				e.end(nil)
			}
			if e.request != nil {
				t.Fatal("test requires no request")
			}
			key := format.FilterKey("tag", "a")
			f := &filterSets{e: e, ids: map[string]map[uint32]bool{key: {7: true}}}
			ctx := filterNoErrContext{context.Background()}
			got, err := f.docs(ctx, "tag", "a")
			if err != nil || !reflect.DeepEqual(got, map[uint32]bool{7: true}) {
				t.Errorf("cached docs: %v, %v", got, err)
			} else {
				got[9] = true
				if !f.ids[key][9] {
					t.Error("cached map identity lost")
				}
			}
			got, err = f.docs(ctx, "tag", "missing")
			if err != nil || got == nil || len(got) != 0 || f.ids[format.FilterKey("tag", "missing")] == nil {
				t.Errorf("absent root: %v, %v", got, err)
			}
			for _, filters := range [][]Filter{nil, {{Field: "unused"}}, {{Field: "tag", All: []string{"a"}}}} {
				pass, err := f.pass(ctx, filters, 7)
				if err != nil || !pass {
					t.Errorf("native pass %+v: %v, %v", filters, pass, err)
				}
			}
			// Staged hosts still reject request-free engines before cached delivery.
			c := newFilterDocsCursor(f, "tag", "a")
			s, err := c.next(context.Background())
			boundaryError(t, err, CodeInconsistent, "filters")
			if s.Need != nil || s.Done || s.IDs != nil || s.Pass || e.request != nil {
				t.Fatal("host returned data or opened a request")
			}
		})
	}
}
