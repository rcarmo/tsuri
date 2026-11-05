package search

import (
	"context"
	"math"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestQueryRepeatedClauseLocations(t *testing.T) {
	f := queryFixtureFor(t, []index.Document{queryDocument(t, 1, "green red", "", nil)}, nil)
	ctx := context.Background()
	first, err := f.e.Query(ctx, Request{Text: "red", Profile: "en"})
	if err != nil || len(first.Results) != 1 {
		t.Fatalf("A-SC029-022 initial result: %+v %v", first, err)
	}
	repeated, err := f.e.Query(ctx, Request{Text: "red red", Profile: "en"})
	if err != nil || len(repeated.Results) != 1 {
		t.Fatalf("A-SC029-022 repeated result: %+v %v", repeated, err)
	}
	got := repeated.Results[0]
	want := []FieldLocation{{Field: "body", WordCount: 2, Positions: []uint32{1}, Weights: []float64{24}}}
	if got.DocID != 1 || math.Abs(got.Score-2*math.Log(4.0/3.0)) > 1e-12 || !reflect.DeepEqual(got.Locations, want) || !reflect.DeepEqual(got.Positions, []uint32{1}) || !reflect.DeepEqual(got.Weights, []float64{24}) {
		t.Fatalf("A-SC029-022 repeated clause score or local coordinates: %+v", got)
	}
	again, err := f.e.Query(ctx, Request{Text: "red", Profile: "en"})
	if err != nil || !reflect.DeepEqual(again, first) {
		t.Fatalf("A-SC029-022 repeated clause changed reusable data: %v", err)
	}
}

func TestFieldReferenceValidationAndRetry(t *testing.T) {
	for _, fault := range []string{"length", "position", "unknown", "duplicate", "order", "weights", "missing-fragment"} {
		t.Run(fault, func(t *testing.T) {
			f := queryFixtureFor(t, []index.Document{queryDocument(t, 7, "body only", "heron marsh", nil)}, nil)
			ctx := context.Background()
			out, err := f.e.Query(ctx, Request{Text: `"heron marsh"`, Profile: "en"})
			if err != nil || len(out.Results) != 1 || len(out.Results[0].Locations) != 1 || out.Results[0].Locations[0].Field != "title" || len(out.Results[0].Positions) != 0 {
				t.Fatalf("A-SC029-025 title-only fixture: %+v %v", out, err)
			}
			ref := out.Results[0].Reference()
			bad := out.Results[0].Reference()
			var missing format.Descriptor
			switch fault {
			case "length":
				bad.Locations[0].WordCount++
			case "position":
				bad.Locations[0].Positions[0] = 99
			case "unknown":
				bad.Locations[0].Field = "meta:unknown"
			case "duplicate":
				bad.Locations = append(bad.Locations, bad.Locations[0])
			case "order":
				bad.Locations = append(bad.Locations, FieldLocation{Field: "body"})
			case "weights":
				bad.Locations[0].Weights = nil
			case "missing-fragment":
				page, _ := f.e.manifest.Profiles[0].PageOf(ref.DocID)
				missing = page
				delete(f.f.files, missing.Path())
			}
			r, fragment, err := f.e.Data(ctx, bad)
			if err == nil || r.URL != "" || fragment != nil || f.e.CacheStats().PendingObjects != 0 {
				t.Fatalf("A-SC029-026 admitted %s: %+v %v", fault, r, err)
			}
			if fault == "missing-fragment" {
				for _, object := range f.generation.Objects {
					if object.Descriptor == missing {
						f.f.files[missing.Path()] = object.Stored
					}
				}
			}
			r, fragment, err = f.e.Data(ctx, ref)
			if err != nil || r.URL != "/7" || fragment == nil || len(r.Locations) != 1 || r.Locations[0].Field != "title" || !reflect.DeepEqual(r.Reference(), ref) {
				t.Fatalf("A-SC029-025 repaired title reference: %+v %v", r, err)
			}
		})
	}
}

func TestVerifySparsePunctuationMetadata(t *testing.T) {
	a := queryDocument(t, 0, "heron", "", map[string]string{"description": "!!!"})
	b := queryDocument(t, 7, "marsh", "", nil)
	f := queryFixtureFor(t, []index.Document{a, b}, []string{"description"})
	profile := f.e.manifest.Profiles[0]
	field := profile.Fields[2]
	if field.Name != "meta:description" || field.Documents != 1 || field.TotalWords != 0 {
		t.Fatalf("A-SC029-033 punctuation-only field: %+v", field)
	}
	for _, row := range auditRows(t, f, tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en"}}, profile.Terms) {
		if row.(format.Term).Field == field.Name {
			t.Fatalf("A-SC029-033 punctuation-only field has term %+v", row)
		}
	}
	rows := auditRows(t, f, tree.Collection{Role: format.RoleStats, FieldCount: uint32(len(profile.Fields)), Context: format.Context{Profile: "en"}}, profile.Stats)
	want := []any{format.StatRow{DocDelta: 0, Fields: []format.FieldWords{{Field: 0, Words: 1}, {Field: 1, Words: 0}, {Field: 2, Words: 0}}}, format.StatRow{DocDelta: 7, Fields: []format.FieldWords{{Field: 0, Words: 1}, {Field: 1, Words: 0}}}}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("A-SC029-033 sparse zero-length membership: %+v", rows)
	}
	paths, err := Verify(context.Background(), f.f)
	if err != nil || len(paths) != len(f.generation.Objects)+1 {
		t.Fatalf("A-SC029-033 complete sparse closure: %v", err)
	}
}

func TestQueryPageMaterialisationCost(t *testing.T) {
	c := rankingStorageFixture("dense", true)
	c.request.Page = &Page{Limit: 20}
	paged, err := rankingStorageRun(c)
	if err != nil || paged.Total != 10000 || len(paged.Results) != 20 || c.peakCandidates != 20 || c.materialisedPositions != 40 {
		t.Fatalf("A-SC029-029 selected page: total%d results%d candidates%d positions%d %v", paged.Total, len(paged.Results), c.peakCandidates, c.materialisedPositions, err)
	}
	for i, result := range paged.Results {
		if result.DocID != uint32(i) || len(result.Locations) != 2 || !reflect.DeepEqual(result.Positions, []uint32{0}) {
			t.Fatalf("A-SC029-029 selected coordinates: %+v", result)
		}
	}
	ids, err := c.matchingIDs(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	c.request.Page = nil
	selection, err := candidateStorageRun(c)
	if err != nil {
		t.Fatal(err)
	}
	full, err := c.materialise(context.Background(), ids, selection.selected, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := checkRankingStorage("dense", true, full); err != nil || !reflect.DeepEqual(paged.Results, full.Results[:20]) {
		t.Fatalf("A-SC029-029 eager and selected exact coordinates differ: %v", err)
	}
	measure := func(selected []rankedDocument) testing.BenchmarkResult {
		return testing.Benchmark(func(b *testing.B) {
			for range b.N {
				if _, err := c.materialise(context.Background(), ids, selected, nil); err != nil {
					b.Fatal(err)
				}
			}
		})
	}
	// The eager baseline gives each candidate owned public locations before
	// selection. The canonical path packs locations for the selected page.
	eagerAllocs := testing.AllocsPerRun(3, func() {
		for i := range selection.selected {
			if _, err := c.materialise(context.Background(), ids, selection.selected[i:i+1], nil); err != nil {
				t.Fatal(err)
			}
		}
	})
	pageAllocs := testing.AllocsPerRun(3, func() {
		if _, err := c.materialise(context.Background(), ids, selection.selected[:20], nil); err != nil {
			t.Fatal(err)
		}
	})
	// Canonical packed storage uses five allocations per independently owned
	// result; field and body coordinate segments share capacity-limited backing.
	if pageAllocs > 100 || eagerAllocs-pageAllocs < 5*(10000-20)-100 {
		t.Fatalf("A-SC029-029 selected page saves only %.0f owned-location allocations", eagerAllocs-pageAllocs)
	}
	eager := measure(selection.selected)
	selected := measure(selection.selected[:20])
	if selected.AllocedBytesPerOp() >= eager.AllocedBytesPerOp()/4 {
		t.Fatalf("A-SC029-029 materialisation retains %d bytes/page versus %d for all matches", selected.AllocedBytesPerOp(), eager.AllocedBytesPerOp())
	}
	t.Logf("A-SC029-029 materialisation: eager %.0f allocations, page %.0f; packed all %d bytes, page %d bytes", eagerAllocs, pageAllocs, eager.AllocedBytesPerOp(), selected.AllocedBytesPerOp())
}
