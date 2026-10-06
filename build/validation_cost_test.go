package build

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func validationCorpus(tb testing.TB, n int) *state.State {
	tb.Helper()
	changes := make([]Change, n)
	for i := range changes {
		key := fmt.Sprintf("page-%04d", i)
		e, err := analysis.ExtractHTML(key, []byte("<html lang=en><body><p>heron marsh reeds stream river boat harbour lighthouse tide gull</p></body></html>"))
		if err != nil {
			tb.Fatal(err)
		}
		changes[i] = Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: key, Extraction: e}}
	}
	p, err := Prepare(context.Background(), state.New("validation-cost", Defaults(state.Options{DocsPerLeaf: 32, Fanout: 4})), changes, MemorySink{})
	if err != nil {
		tb.Fatal(err)
	}
	return p.Candidate
}

// Validation must not serialise the complete state to obtain scratch maps.
func TestValidationNoStateClone(t *testing.T) {
	for _, path := range []string{"build.go", "columns.go"} {
		f, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range f.Decls {
			fn, ok := decl.(*ast.FuncDecl)
			if !ok || (fn.Name.Name != "Check" && fn.Name.Name != "CheckColumns" && fn.Name.Name != "CheckWithColumns" && fn.Name.Name != "checkRoots" && fn.Name.Name != "checkColumns" && fn.Name.Name != "CheckPostings" && fn.Name.Name != "checkFilters" && fn.Name.Name != "validationPreparer" && !validationEncodeMethod(fn)) {
				continue
			}
			ast.Inspect(fn.Body, func(n ast.Node) bool {
				if call, ok := n.(*ast.CallExpr); ok {
					if sel, ok := call.Fun.(*ast.SelectorExpr); ok && sel.Sel.Name == "Clone" {
						t.Errorf("%s: %s clones the full state", path, fn.Name.Name)
					}
				}
				return true
			})
		}
	}
}

// encode is shared with Prepare, which may clone its input before validation.
// Guard only the preparer method used by validation, not unrelated encoders.
func validationEncodeMethod(fn *ast.FuncDecl) bool {
	if fn.Name.Name != "encode" || fn.Recv == nil || len(fn.Recv.List) != 1 {
		return false
	}
	ptr, ok := fn.Recv.List[0].Type.(*ast.StarExpr)
	if !ok {
		return false
	}
	typ, ok := ptr.X.(*ast.Ident)
	return ok && typ.Name == "preparer"
}

func BenchmarkValidationCost(b *testing.B) {
	st := validationCorpus(b, 1000)
	b.Run("Combined", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			v, err := CheckWithColumns(st)
			if err != nil {
				b.Fatal(err)
			}
			b.ReportMetric(float64(v.Counters.CorpusScans), "corpus-scans/op")
			b.ReportMetric(float64(v.Counters.CorpusRecordsRead), "records/op")
			b.ReportMetric(float64(v.Counters.DirectoriesEncoded), "directories/op")
		}
	})
	b.Run("CheckThenColumns", func(b *testing.B) {
		b.ReportAllocs()
		for b.Loop() {
			if _, _, _, err := Check(st); err != nil {
				b.Fatal(err)
			}
			if _, _, _, err := CheckColumns(st); err != nil {
				b.Fatal(err)
			}
		}
	})
}

func TestValidationSharedPass(t *testing.T) {
	st := validationCorpus(t, 65)
	before, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	v, err := CheckWithColumns(st)
	if err != nil {
		t.Fatal(err)
	}
	// One column scan, then profile discovery and per-profile membership scans
	// for postings and filters; the fixture has one profile.
	if v.Counters.CorpusScans != 5 || v.Counters.CorpusRecordsRead != 5*65 {
		t.Fatalf("unexpected full validation scans: %+v", v.Counters)
	}
	// Three occupied buckets: two column directories and one postings directory.
	if v.Counters.DirectoriesEncoded != 4 {
		t.Fatalf("repeated directory encoding: %+v", v.Counters)
	}
	docs, postings, filters, err := Check(st)
	if err != nil {
		t.Fatal(err)
	}
	q, r, sorts, err := CheckColumns(st)
	if err != nil {
		t.Fatal(err)
	}
	if docs != v.Documents || !reflect.DeepEqual(postings, v.Postings) || !reflect.DeepEqual(filters, v.Filters) || !reflect.DeepEqual(q, v.QueryValues) || !reflect.DeepEqual(r, v.FragmentRefs) || !reflect.DeepEqual(sorts, v.SortValues) {
		t.Fatal("combined and standalone roots differ")
	}
	after, err := json.Marshal(st)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, after) {
		t.Fatal("validation mutated state")
	}
}

func TestValidationRecomputesAfterTampering(t *testing.T) {
	st := validationCorpus(t, 5)
	if _, err := CheckWithColumns(st); err != nil {
		t.Fatal(err)
	}
	checks := map[string]func(*state.State) error{
		"combined": func(st *state.State) error { _, err := CheckWithColumns(st); return err },
		"check":    func(st *state.State) error { _, _, _, err := Check(st); return err },
		"columns":  func(st *state.State) error { _, _, _, err := CheckColumns(st); return err },
	}
	for name, check := range checks {
		t.Run(name, func(t *testing.T) {
			t.Run("forged-leaf-and-inventory", func(t *testing.T) {
				c := st.Clone()
				for pr, leaves := range c.QueryValues {
					for b, e := range leaves {
						e.Digest = fmt.Sprintf("%064d", 1)
						c.QueryValues[pr][b] = e
						c.Inventory[e.Descriptor().Path()] = e.StoredSize
						break
					}
					break
				}
				if err := check(c); CodeOf(err) != CodeInvalidState {
					t.Fatalf("forged leaf accepted: %v", err)
				}
			})
			t.Run("missing-directory", func(t *testing.T) {
				c := st.Clone()
				v, err := CheckWithColumns(c)
				if err != nil {
					t.Fatal(err)
				}
				for _, root := range v.QueryValues {
					delete(c.Inventory, root.Path())
					break
				}
				if err := check(c); CodeOf(err) != CodeInvalidState {
					t.Fatalf("missing directory accepted: %v", err)
				}
			})
			t.Run("forged-fragment-and-inventory", func(t *testing.T) {
				c := st.Clone()
				for _, doc := range c.Docs {
					doc.Fragment.Digest = fmt.Sprintf("%064d", 1)
					c.Inventory[doc.Fragment.Path()] = doc.Fragment.StoredSize
					break
				}
				if err := check(c); CodeOf(err) != CodeInvalidState {
					t.Fatalf("forged fragment accepted: %v", err)
				}
			})
		})
	}
}

// Rich records expose clone costs for nested fields and sparse column trees.
// The initial ID gap allocates no rows (TSURI-006.4).
func validationPostingsCorpus(tb testing.TB, n int) *state.State {
	tb.Helper()
	st := state.New("validation-postings-cost", Defaults(state.Options{DocsPerLeaf: 2, Fanout: 4}))
	st.NextID = 4096
	changes := make([]Change, n)
	for i := range changes {
		key := fmt.Sprintf("rich-%04d", i)
		lang, text := "en", "heron marsh reeds stream river boat harbour lighthouse tide gull"
		if i%2 != 0 {
			lang, text = "pt", "garça rio barco mar praia ponte floresta farol"
		}
		e, err := analysis.ExtractHTML(key, []byte(fmt.Sprintf("<html lang=%q><body><h2 id=water>Water</h2><p>%s</p></body></html>", lang, text)))
		if err != nil {
			tb.Fatal(err)
		}
		e.Fields = &analysis.Fields{
			Meta:    map[string]string{"author": "Synthetic", "section": "water"},
			Filters: map[string][]string{"tag": {"river", "wildlife"}},
			Sorts: map[string]analysis.SortValue{
				"rank": {Type: analysis.SortNumber, Value: "3"},
				"name": {Type: analysis.SortString, Value: key},
			},
		}
		changes[i] = Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: key, Extraction: e}}
	}
	p, err := Prepare(context.Background(), st, changes, MemorySink{})
	if err != nil {
		tb.Fatal(err)
	}
	return p.Candidate
}

func BenchmarkCheckPostingsCost(b *testing.B) {
	st := validationPostingsCorpus(b, 1000)
	if len(st.Docs) != 1000 || len(st.Postings) != 2 || len(st.Filters) != 2 {
		b.Fatal("incomplete postings benchmark fixture")
	}
	leaves := 0
	for _, tree := range st.Postings {
		leaves += len(tree)
	}
	for _, tree := range st.Filters {
		leaves += len(tree)
	}
	for _, tc := range []struct {
		name    string
		rebuilt bool
	}{{"Rebuilt", true}, {"Reused", false}} {
		b.Run(tc.name, func(b *testing.B) {
			calls := 0
			rebuilt := func(string) bool { calls++; return tc.rebuilt }
			b.ReportAllocs()
			for b.Loop() {
				calls = 0
				if err := CheckPostings(st, rebuilt); err != nil {
					b.Fatal(err)
				}
				if calls != leaves {
					b.Fatalf("checked %d leaves, want %d", calls, leaves)
				}
			}
			b.ReportMetric(float64(leaves), "leaves/op")
		})
	}
}

func TestCheckPostingsImmutableInput(t *testing.T) {
	st := validationPostingsCorpus(t, 3)
	// Hand expectations: IDs 4096 and 4098 are English; 4097 is Portuguese.
	// Both tag values hold both English IDs and the single Portuguese ID.
	if !reflect.DeepEqual(filterMembers(st, "en"), map[string][]uint32{
		format.FilterKey("tag", "river"):    {4096, 4098},
		format.FilterKey("tag", "wildlife"): {4096, 4098},
	}) || !reflect.DeepEqual(filterMembers(st, "pt"), map[string][]uint32{
		format.FilterKey("tag", "river"):    {4097},
		format.FilterKey("tag", "wildlife"): {4097},
	}) {
		t.Fatal("filter memberships differ from the hand fixture")
	}
	if len(st.Docs) != 3 || len(st.QueryValues["en"]) != 2 || len(st.QueryValues["pt"]) != 1 || len(st.SortValues["en"]) != 2 || len(st.SortValues["pt"]) != 2 {
		t.Fatal("missing sparse profiles or typed sort columns")
	}
	for _, d := range st.Docs {
		if len(d.Analysis.Terms) == 0 || len(d.Extraction.Tokens) == 0 || len(d.Extraction.Anchors) == 0 || d.Fragment == (format.Descriptor{}) {
			t.Fatal("missing nested analysis, extraction or fragment")
		}
	}
	if _, err := CheckWithColumns(st); err != nil {
		t.Fatalf("fixture columns and fragments: %v", err)
	}
	cases := []struct {
		name    string
		mutate  func(*state.State)
		rebuilt bool
		invalid bool
	}{
		{name: "success-rebuilt", rebuilt: true},
		{name: "success-reused"},
		{name: "postings-descriptor-rebuilt", rebuilt: true, invalid: true, mutate: func(s *state.State) {
			e := s.Postings["en"][""]
			e.StoredSize++
			s.Postings["en"][""] = e
		}},
		// Reuse never exempts sized inventory identity or range occupancy.
		{name: "postings-descriptor-reused", invalid: true, mutate: func(s *state.State) {
			e := s.Postings["en"][""]
			e.StoredSize++
			s.Postings["en"][""] = e
		}},
		{name: "analysis-weight-rebuilt", rebuilt: true, invalid: true, mutate: func(s *state.State) {
			s.Docs[4096].Analysis.Terms[0].Weight++
		}},
		{name: "filter-membership-rebuilt", rebuilt: true, invalid: true, mutate: func(s *state.State) {
			s.Docs[4096].Extraction.Fields.Filters["tag"] = []string{"river"}
		}},
		{name: "filter-descriptor-rebuilt", rebuilt: true, invalid: true, mutate: func(s *state.State) {
			e := s.Filters["pt"][""]
			e.StoredSize++
			s.Filters["pt"][""] = e
		}},
		{name: "missing-postings-range-reused", invalid: true, mutate: func(s *state.State) {
			delete(s.Postings["en"], "")
		}},
		{name: "missing-postings-bounds-reused", invalid: true, mutate: func(s *state.State) {
			delete(s.Bounds, "en")
		}},
		{name: "missing-filter-range-reused", invalid: true, mutate: func(s *state.State) {
			delete(s.Filters["pt"], "")
		}},
		{name: "missing-filter-bounds-reused", invalid: true, mutate: func(s *state.State) {
			delete(s.FilterBounds, "pt")
		}},
		{name: "filter-tree-without-memberships-reused", invalid: true, mutate: func(s *state.State) {
			s.Docs[4097].Extraction.Fields.Filters = nil
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			// Full clones are allowed for test snapshots, outside measured loops.
			c := st.Clone()
			if tc.mutate != nil {
				tc.mutate(c)
			}
			before, err := json.Marshal(c)
			if err != nil {
				t.Fatal(err)
			}
			err = CheckPostings(c, func(string) bool { return tc.rebuilt })
			// Compare even on failure, before reporting the expected error.
			after, marshalErr := json.Marshal(c)
			if marshalErr != nil {
				t.Fatal(marshalErr)
			}
			if !bytes.Equal(before, after) {
				t.Error("CheckPostings mutated its input")
			}
			if tc.invalid {
				if CodeOf(err) != CodeInvalidState {
					t.Fatalf("want invalid_state, got %v", err)
				}
			} else if err != nil {
				t.Fatal(err)
			}
		})
	}
}
