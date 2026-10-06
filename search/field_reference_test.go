package search

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"
)

func TestFieldReferenceLazyValidation(t *testing.T) {
	e, _ := fieldQueryFixture(t)
	response, err := e.Query(context.Background(), Request{Text: `"heron marsh"`, Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	var result Result
	for _, r := range response.Results {
		if r.DocID == 2 {
			result = r
		}
	}
	if len(result.Locations) != 1 || result.Locations[0].Field != "title" {
		t.Fatalf("fixture title-only: %+v", result)
	}
	resolved, fragment, err := e.Data(context.Background(), result.Reference())
	if err != nil || resolved.URL != "/c" || fragment == nil || len(resolved.Locations) != 1 {
		t.Fatalf("A-SC029-025 title lazy reference: %+v %v", resolved, err)
	}
	if _, again, err := e.Data(context.Background(), resolved.Reference()); err != nil || again == nil {
		t.Fatalf("resolved title reference roundtrip: %v", err)
	}
	for _, mode := range []string{"length", "position", "unknown", "duplicate", "order", "weights"} {
		t.Run(mode, func(t *testing.T) {
			ref := result.Reference()
			switch mode {
			case "length":
				ref.Locations[0].WordCount++
			case "position":
				ref.Locations[0].Positions[0] = 99
			case "unknown":
				ref.Locations[0].Field = "meta:unknown"
			case "duplicate":
				ref.Locations = append(ref.Locations, ref.Locations[0])
			case "order":
				ref.Locations = append(ref.Locations, FieldLocation{Field: "body"})
			case "weights":
				ref.Locations[0].Weights = nil
			}
			r, f, err := e.Data(context.Background(), ref)
			if err == nil || f != nil || r.URL != "" {
				t.Fatalf("A-SC029-026 admitted %s: %+v %v", mode, r, err)
			}
		})
	}
}

func TestFieldReferenceBodyAndMetadataStatsFailure(t *testing.T) {
	e, f := fieldQueryFixture(t)
	response, err := e.Query(context.Background(), Request{Text: "heron marsh", Profile: "en", Sort: &Sort{Field: "rank"}})
	if err != nil {
		t.Fatal(err)
	}
	ref := response.Results[0].Reference()
	r, fragment, err := e.Data(context.Background(), ref)
	if err != nil || fragment == nil || r.URL != "/a" {
		t.Fatal("body reference", err)
	}
	ref.Positions[0] = 99
	if _, fragment, err := e.Data(context.Background(), ref); err == nil || fragment != nil {
		t.Fatal("forged body legacy positions accepted")
	}
	// A fresh engine must load URL-free title stats before resolving page values.
	e, f = fieldQueryFixture(t)
	response, err = e.Query(context.Background(), Request{Text: `"heron marsh"`, Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	for _, hit := range response.Results {
		if hit.DocID == 2 {
			ref = hit.Reference()
		}
	}
	stats := e.manifest.Languages[0].Fields[1].QueryStats
	b := f.Files[stats.Path()]
	delete(f.Files, stats.Path())
	if r, fragment, err := e.Data(context.Background(), ref); err == nil || fragment != nil || r.URL != "" {
		t.Fatal("missing stats accepted", err)
	}
	f.Files[stats.Path()] = b
	if _, fragment, err := e.Data(context.Background(), ref); err != nil || fragment == nil {
		t.Fatal("stats failure poisoned data", err)
	}
}

func TestFieldReferenceOwnedAndBorrowed(t *testing.T) {
	r := Result{DocID: 7, profile: "en", generation: "generation", Locations: []FieldLocation{{Field: "title", WordCount: 2, Positions: []uint32{1}, Weights: []float64{48}}}}
	owned := r.Reference()
	borrowed := r.BorrowedReference()
	if !reflect.DeepEqual(owned.Locations, r.Locations) || !reflect.DeepEqual(borrowed.Locations, r.Locations) {
		t.Fatal("field locations lost")
	}
	owned.Locations[0].Positions[0] = 9
	if r.Locations[0].Positions[0] != 1 {
		t.Fatal("owned field reference aliases result")
	}
	r.Locations[0].Weights[0] = 24
	if borrowed.Locations[0].Weights[0] != 24 || owned.Locations[0].Weights[0] != 48 {
		t.Fatal("field borrowing/copy semantics")
	}
	b, err := json.Marshal(r.Reference())
	if err != nil {
		t.Fatal(err)
	}
	var decoded ResultReference
	if err := json.Unmarshal(b, &decoded); err != nil || !reflect.DeepEqual(decoded.Locations, r.Locations) {
		t.Fatalf("field wire roundtrip: %s %v", b, err)
	}
}
