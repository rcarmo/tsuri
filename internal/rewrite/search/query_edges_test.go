package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
)

func TestQueryMixedScorePages(t *testing.T) {
	var docs []index.Document
	for i := range 83 {
		docs = append(docs, queryDocument(t, uint32(i*1000000), strings.Repeat("red ", 1+i%5)+strings.Repeat("blue ", i%11), strings.Repeat("red ", i%3), nil))
	}
	f := queryFixtureFor(t, docs, nil)
	ctx := context.Background()
	all, err := f.e.Query(ctx, Request{Text: "red blue", Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range []Page{{Limit: 1}, {Offset: 1, Limit: 1}, {Offset: 15, Limit: 7}, {Offset: 70, Limit: 20}, {Offset: 5, Limit: 1000}} {
		out, err := f.e.Query(ctx, Request{Text: "red blue", Profile: "en", Page: &page})
		if err != nil {
			t.Fatal(err)
		}
		start := min(len(all.Results), page.Offset)
		end := start + min(page.Limit, len(all.Results)-start)
		if out.Total != all.Total || !reflect.DeepEqual(out.Results, all.Results[start:end]) {
			t.Fatalf("mixed-score page %+v differs", page)
		}
	}
}
func TestQueryTitleOnlyAndProfile(t *testing.T) {
	f := reviewedQueryFixture(t)
	pt := queryDocument(t, 42, "vermelho", "azul", nil)
	pt.Extraction.Language = "pt"
	docs := []index.Document{queryDocument(t, 0, "green", "red", nil), pt}
	f = queryFixtureFor(t, docs, nil)
	out, err := f.e.Query(context.Background(), Request{Text: "red", Profile: "en"})
	if err != nil || len(out.Results) != 1 {
		t.Fatalf("title-only query %+v %v", out, err)
	}
	r := out.Results[0]
	reference := r.Reference()
	if r.Positions != nil || r.Weights != nil || len(r.Locations) != 1 || r.Locations[0].Field != "title" || reference.WordCount != 0 || reference.Positions != nil || !reflect.DeepEqual(r.Locations[0].Weights, []float64{48}) {
		t.Fatalf("invented body hit %+v %+v", r, reference)
	}
	other, err := f.e.Search(context.Background(), "azul", "pt")
	if err != nil || len(other) != 1 || other[0].DocID != 42 || other[0].Reference().Profile != "pt" {
		t.Fatalf("profile mismatch %+v %v", other, err)
	}
}
func TestQueryRankRejectsFullDF(t *testing.T) {
	f := reviewedQueryFixture(t)
	q := f.e.beginRequest()
	units := func(ids ...uint32) []matchUnit {
		raw := make([]occurrence, len(ids))
		for i, id := range ids {
			raw[i] = occurrence{doc: id, position: 0, value: 24}
		}
		return []matchUnit{unitViews(raw)}
	}
	c := &QueryCursor{e: f.e, q: q, profile: f.generation.Manifest.Profiles[0], fields: []queryField{{field: f.generation.Manifest.Profiles[0].Fields[0], words: map[uint32]uint32{}}}, matches: []queryClause{{units(0, 7, 99, sparseID, 55)}, {units(100)}}}
	_, err := c.matchingIDs(context.Background())
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != CodeInconsistent {
		t.Fatalf("full DF rejected only after empty intersection: %v", err)
	}
	q.abort()
}
func TestQuerySparseAllocationBound(t *testing.T) {
	f := reviewedQueryFixture(t)
	req := Request{Text: "red blue", Profile: "en", Page: &Page{Limit: 1}}
	if _, err := f.e.Query(context.Background(), req); err != nil {
		t.Fatal(err)
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 20 {
		response, err := f.e.Query(context.Background(), req)
		if err != nil || response.Total != 3 {
			t.Fatal(err)
		}
	}
	runtime.ReadMemStats(&after)
	if perQuery := (after.TotalAlloc - before.TotalAlloc) / 20; perQuery > 512<<10 {
		t.Fatalf("sparse query allocates %d bytes/query; bound512KiB", perQuery)
	}
}

type queryCallbackContext struct {
	context.Context
	call func() error
}

func (c queryCallbackContext) Err() error {
	if c.call != nil {
		return c.call()
	}
	return c.Context.Err()
}
func TestQueryCachedCancellationAndReplacement(t *testing.T) {
	for _, replace := range []bool{false, true} {
		t.Run(fmt.Sprint(replace), func(t *testing.T) {
			f := reviewedQueryFixture(t)
			req := Request{Text: "red blue", Profile: "en"}
			if _, err := f.e.Query(context.Background(), req); err != nil {
				t.Fatal(err)
			}
			cursor := f.e.BeginQuery(req)
			calls := 0
			var newer *QueryCursor
			ctx := queryCallbackContext{Context: context.Background(), call: func() error {
				calls++
				if calls == 50 {
					if replace {
						newer = f.e.BeginQuery(Request{Text: "blue", Profile: "en"})
						return nil
					}
					return context.Canceled
				}
				return nil
			}}
			step, err := cursor.Next(ctx)
			if err == nil || step.Response.Total != 0 || len(step.Response.Results) != 0 || f.e.CacheStats().PendingObjects != 0 {
				t.Fatalf("cached operation accepted interruption %+v %v calls%d", step, err, calls)
			}
			if replace {
				out, e := driveQuery(t, newer)
				if e != nil || out.Total != 4 {
					t.Fatalf("cached successor damaged %+v %v", out, e)
				}
			} else if !errors.Is(err, context.Canceled) {
				t.Fatalf("cached cancellation=%v", err)
			}
		})
	}
}
func FuzzQueryPages(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5}, uint8(1), uint8(2))
	f.Add([]byte{}, uint8(0), uint8(0))
	f.Fuzz(func(t *testing.T, raw []byte, offset, limit uint8) {
		if len(raw) > 40 {
			raw = raw[:40]
		}
		var docs []index.Document
		want := map[uint32]bool{}
		for i, id := range []uint32{0, 9, sparseID} {
			var body, title []string
			for position := range 4 {
				b := byte(0)
				if len(raw) > 0 {
					b = raw[(i*4+position)%len(raw)]
				}
				term := []string{"red", "blue", "green"}[int(b)%3]
				if position%2 == 0 {
					body = append(body, term)
				} else {
					title = append(title, term)
				}
			}
			docs = append(docs, queryDocument(t, id, strings.Join(body, " "), strings.Join(title, " "), nil))
			text := strings.Join(append(append([]string{}, body...), title...), " ")
			if strings.Contains(text, "red") && strings.Contains(text, "blue") {
				want[id] = true
			}
		}
		fixture := queryFixtureFor(t, docs, nil)
		for _, budget := range []int64{-1, 1, 0} {
			fixture.e.options.CacheBytes = budget
			all, err := fixture.e.Query(context.Background(), Request{Text: "red blue", Profile: "en"})
			if err != nil {
				t.Fatal(err)
			}
			if all.Total != len(want) {
				t.Fatal("eligibility differs from raw-word oracle")
			}
			for _, r := range all.Results {
				if !want[r.DocID] {
					t.Fatal("wrong document")
				}
			}
			page := Page{Offset: int(offset) % 6, Limit: 1 + int(limit)%5}
			selected, err := driveQuery(t, fixture.e.BeginQuery(Request{Text: "red blue", Profile: "en", Page: &page}))
			if err != nil {
				t.Fatal(err)
			}
			start := min(page.Offset, len(all.Results))
			end := start + min(page.Limit, len(all.Results)-start)
			if selected.Total != all.Total || (!reflect.DeepEqual(selected.Results, all.Results[start:end]) && len(selected.Results)+end-start != 0) {
				t.Fatal("page differs from relevance order")
			}
		}
	})
}
