package search

import (
	"context"
	"encoding/json"
	"math"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func referenceEngine(t *testing.T, columns bool) *Engine {
	t.Helper()
	if !columns {
		f, _ := twoGenerations(t)
		e, err := Open(context.Background(), f)
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	ext, err := analysis.ExtractHTML("/a", []byte("<html lang=en><body><h2 id=fish>Salmon</h2><p>Salmon swim upstream river</p></body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	files := build.MemorySink{}
	p, err := build.Prepare(context.Background(), state.New("references", state.Options{}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Extraction: ext}}}, files)
	if err != nil {
		t.Fatal(err)
	}
	files["head.json"] = p.Head
	e, err := Open(context.Background(), &MapFetcher{Files: files})
	if err != nil {
		t.Fatal(err)
	}
	return e
}

func TestResultReferenceRoundTrip(t *testing.T) {
	for _, columns := range []bool{false, true} {
		t.Run(map[bool]string{false: "v1", true: "v2"}[columns], func(t *testing.T) {
			ctx := context.Background()
			e := referenceEngine(t, columns)
			e.opt.CacheBytes = -1
			e.resetCache()
			var originals []Result
			var refs []ResultReference
			for _, q := range []string{"salmon", "river", "upstream", "swim"} {
				rs, err := e.Search(ctx, q, "en")
				if err != nil || len(rs) == 0 {
					t.Fatalf("%s: %v %v", q, rs, err)
				}
				for _, r := range rs {
					b, err := json.Marshal(r.Reference())
					if err != nil {
						t.Fatal(err)
					}
					var ref ResultReference
					if err := json.Unmarshal(b, &ref); err != nil {
						t.Fatal(err)
					}
					originals = append(originals, r)
					refs = append(refs, ref)
				}
			}
			for range 128 {
				if _, err := e.Search(ctx, "salmon", "en"); err != nil {
					t.Fatal(err)
				}
			}
			for i, ref := range refs {
				r, err := e.ResolveReference(ctx, ref)
				if err != nil {
					t.Fatal(err)
				}
				f, err := e.Fragment(ctx, r)
				if err != nil {
					t.Fatal(err)
				}
				original := originals[i]
				if !reflect.DeepEqual(r.Excerpt(f, 3), original.Excerpt(f, 3)) || !reflect.DeepEqual(WeightedSubResults(f, r.Positions, r.Weights, 3), WeightedSubResults(f, original.Positions, original.Weights, 3)) {
					t.Fatalf("reference %d changed excerpt", i)
				}
				ref.Positions[0]++
				ref.Weights[0]++
				if reflect.DeepEqual(ref.Positions, r.Positions) || reflect.DeepEqual(ref.Weights, r.Weights) {
					t.Fatal("resolved result aliases reference")
				}
			}
			ref := originals[0].Reference()
			ref.Positions[0]++
			ref.Weights[0]++
			if reflect.DeepEqual(ref.Positions, originals[0].Positions) || reflect.DeepEqual(ref.Weights, originals[0].Weights) {
				t.Fatal("reference aliases original")
			}
		})
	}
}

func TestResultReferenceRejectsInvalid(t *testing.T) {
	for _, columns := range []bool{false, true} {
		t.Run(map[bool]string{false: "v1", true: "v2"}[columns], func(t *testing.T) {
			ctx := context.Background()
			e := referenceEngine(t, columns)
			rs, err := e.Search(ctx, "salmon", "en")
			if err != nil {
				t.Fatal(err)
			}
			cases := map[string]func(*ResultReference){
				"id":              func(r *ResultReference) { r.DocID = math.MaxUint32 },
				"url":             func(r *ResultReference) { r.URL = "/forged" },
				"profile":         func(r *ResultReference) { r.Profile = "pt" },
				"length":          func(r *ResultReference) { r.WordCount++ },
				"range":           func(r *ResultReference) { r.Positions = []uint32{r.WordCount}; r.Weights = []float64{1} },
				"duplicate":       func(r *ResultReference) { r.Positions = []uint32{0, 0}; r.Weights = []float64{1, 1} },
				"unsorted":        func(r *ResultReference) { r.Positions = []uint32{1, 0}; r.Weights = []float64{1, 1} },
				"alignment":       func(r *ResultReference) { r.Weights = append(r.Weights, 1) },
				"missing weights": func(r *ResultReference) { r.Weights = nil },
				"negative":        func(r *ResultReference) { r.Weights[0] = -1 },
				"nan":             func(r *ResultReference) { r.Weights[0] = math.NaN() },
				"infinity":        func(r *ResultReference) { r.Weights[0] = math.Inf(1) },
			}
			for name, forge := range cases {
				t.Run(name, func(t *testing.T) {
					ref := rs[0].Reference()
					forge(&ref)
					got, err := e.ResolveReference(ctx, ref)
					if err == nil || !reflect.DeepEqual(got, Result{}) {
						t.Fatalf("accepted invalid reference: %+v %v", got, err)
					}
					for _, c := range e.cache {
						if c.desc.Kind == format.KindFragment {
							t.Fatal("invalid reference fetched fragment")
						}
					}
				})
			}
			ref := rs[0].Reference()
			ref.Generation = "forged"
			if _, err := e.ResolveReference(ctx, ref); CodeOf(err) != CodeStaleResult {
				t.Fatalf("generation: %v", err)
			}
		})
	}
}

func TestResultReferenceSnapshotExpiry(t *testing.T) {
	ctx := context.Background()
	f, head2 := twoGenerations(t)
	now := time.Unix(0, 0)
	e, err := OpenWith(ctx, f, Options{SnapshotLifetime: time.Minute, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	rs, err := e.Search(ctx, "upstream", "en")
	if err != nil {
		t.Fatal(err)
	}
	ref := rs[0].Reference()
	f.Files["head.json"] = head2
	if _, err := e.ResolveReference(ctx, ref); err != nil {
		t.Fatal(err)
	}
	now = now.Add(time.Minute)
	if got, err := e.ResolveReference(ctx, ref); CodeOf(err) != CodeStaleResult || !reflect.DeepEqual(got, Result{}) {
		t.Fatalf("expired: %+v %v", got, err)
	}
}

func TestResultReferenceEmptyAndZeroWeights(t *testing.T) {
	for _, columns := range []bool{false, true} {
		t.Run(map[bool]string{false: "v1", true: "v2"}[columns], func(t *testing.T) {
			ctx := context.Background()
			e := referenceEngine(t, columns)
			rs, err := e.Search(ctx, "salmon", "en")
			if err != nil {
				t.Fatal(err)
			}
			for _, empty := range []bool{false, true} {
				ref := rs[0].Reference()
				if empty {
					ref.Positions, ref.Weights = nil, nil
				} else {
					for i := range ref.Weights {
						ref.Weights[i] = 0
					}
				}
				r, err := e.ResolveReference(ctx, ref)
				if err != nil {
					t.Fatal(err)
				}
				f, err := e.Fragment(ctx, r)
				if err != nil {
					t.Fatal(err)
				}
				if r.Excerpt(f, 3).Text == "" {
					t.Fatal("valid reference gave an empty excerpt")
				}
			}
		})
	}
}
