package search

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

func dataReference(t testing.TB, f *queryFixture) ResultReference {
	t.Helper()
	r, e := f.e.Query(context.Background(), Request{Text: "red blue", Profile: "en"})
	if e != nil {
		t.Fatal(e)
	}
	return r.Results[0].Reference()
}
func TestDataFailureMatrix(t *testing.T) {
	for _, kind := range []string{"metadata", "fragment"} {
		for _, action := range []string{"transport", "foreign", "duplicate", "cancel", "close", "query", "data", "refresh"} {
			t.Run(kind+"/"+action, func(t *testing.T) {
				f := reviewedQueryFixture(t)
				ref := dataReference(t, f)
				f.e.options.CacheBytes = -1
				if kind == "metadata" {
					f.e.options.SnapshotLifetime = time.Minute
					f.now = f.now.Add(time.Minute)
				}
				ctx, cancel := context.WithCancel(context.Background())
				defer cancel()
				c := f.e.BeginData(ref)
				for {
					step, err := c.Next(ctx)
					if err != nil || step.Done {
						t.Fatal("no suspension", err)
					}
					n := *step.Need
					match := kind == "metadata" && n.Path == "head.json" || kind == "fragment" && c.record != nil
					if !match {
						raw, fe := f.f.Fetch(ctx, n.Path, n.Limit)
						if err = c.Supply(ctx, n, raw, fe); err != nil {
							t.Fatal(err)
						}
						continue
					}
					var failureErr error
					var nextQuery *QueryCursor
					var nextData *DataCursor
					var nextRefresh *SnapshotCursor
					switch action {
					case "transport":
						failureErr = c.Supply(ctx, n, nil, errors.New("offline"))
					case "foreign":
						n.Token++
						failureErr = c.Supply(ctx, n, nil, nil)
					case "duplicate":
						raw, fe := f.f.Fetch(ctx, n.Path, n.Limit)
						if err = c.Supply(ctx, n, raw, fe); err != nil {
							t.Fatal(err)
						}
						failureErr = c.Supply(ctx, n, raw, fe)
					case "cancel":
						cancel()
						_, failureErr = c.Next(ctx)
					case "close":
						c.Close()
						_, failureErr = c.Next(ctx)
					case "query":
						nextQuery = f.e.BeginQuery(Request{Text: "red", Profile: "en"})
						failureErr = c.Supply(ctx, n, nil, errors.New("late"))
					case "data":
						nextData = f.e.BeginData(ref)
						failureErr = c.Supply(ctx, n, nil, errors.New("late"))
					case "refresh":
						nextRefresh = f.e.BeginRefresh()
						failureErr = c.Supply(ctx, n, nil, errors.New("late"))
					}
					if failureErr == nil || f.e.CacheStats().PendingObjects != 0 {
						t.Fatal("failure admitted work", failureErr, f.e.CacheStats())
					}
					if nextQuery != nil {
						if out, e := driveQuery(t, nextQuery); e != nil || out.Total != 3 {
							t.Fatal("query successor damaged", e)
						}
					}
					if nextData != nil {
						if out, e := driveData(t, nextData); e != nil || out.Fragment == nil {
							t.Fatal("data successor damaged", e)
						}
					}
					if nextRefresh != nil {
						if e := nextRefresh.run(context.Background()); e != nil {
							t.Fatal("refresh successor damaged", e)
						}
					}
					break
				}
			})
		}
	}
}
func TestDataCachedReentrancy(t *testing.T) {
	for _, phase := range []int{0} {
		for _, replace := range []bool{false, true} {
			f := reviewedQueryFixture(t)
			ref := dataReference(t, f)
			if _, _, err := f.e.Data(context.Background(), ref); err != nil {
				t.Fatal(err)
			}
			c := f.e.BeginData(ref)
			fired := false
			var successor *QueryCursor
			ctx := queryCallbackContext{Context: context.Background(), call: func() error {
				if !fired && c.q != nil {
					fired = true
					if replace {
						successor = f.e.BeginQuery(Request{Text: "blue", Profile: "en"})
						return nil
					}
					return context.Canceled
				}
				return nil
			}}
			step, err := c.Next(ctx)
			if !fired || err == nil || step.Fragment != nil || step.Result.URL != "" || f.e.CacheStats().PendingObjects != 0 {
				t.Fatal("cached interruption failed", phase, err)
			}
			if successor != nil {
				if out, e := driveQuery(t, successor); e != nil || out.Total != 4 {
					t.Fatal("successor lost", e)
				}
			}
		}
	}
}
func TestDataInvalidPreservesWork(t *testing.T) {
	f := reviewedQueryFixture(t)
	ref := dataReference(t, f)
	c := f.e.BeginData(ref)
	if s, e := c.Next(context.Background()); e != nil || s.Need == nil {
		t.Fatal(e)
	}
	for _, mutate := range []func(*ResultReference){func(r *ResultReference) { r.Positions = nil }, func(r *ResultReference) { r.Locations[0].Weights[0] = math.NaN() }, func(r *ResultReference) { r.Locations = append(r.Locations, r.Locations[0]) }} {
		bad := cloneReference(ref)
		mutate(&bad)
		if _, err := f.e.BeginData(bad).Next(context.Background()); err == nil {
			t.Fatal("bad shape accepted")
		}
	}
	if out, err := driveData(t, c); err != nil || out.Fragment == nil {
		t.Fatal("invalid data replaced work", err)
	}
}
func TestDataMissingRowsAndFragment(t *testing.T) {
	for _, kind := range []string{"page", "fragment", "identity", "length", "field-display"} {
		f := reviewedQueryFixture(t)
		ref := dataReference(t, f)
		switch kind {
		case "page":
			mutateProfileIndex(t, f, 0, func(pi *format.ProfileIndex) {
				pageRows := auditRows(t, f, index.PagesCollection(pi.Name), pi.Pages)
				fc := len(pi.Fields)
				var keptRows []any
				var deltas, ranks, fwords []uint32
				var prev uint32
				var rnk uint32
				for i, rowAny := range pageRows {
					pr := rowAny.(format.PageRow)
					if pr.DocDelta == ref.DocID {
						continue
					}
					keptRows = append(keptRows, pr)
					d := pr.DocDelta
					if len(deltas) > 0 {
						d -= prev
					}
					prev = pr.DocDelta
					deltas = append(deltas, d)
					ranks = append(ranks, rnk)
					rnk++
					fwords = append(fwords, pi.FieldWords[i*fc:(i+1)*fc]...)
				}
				pi.Pages = selectionTree(t, f, index.PagesCollection(pi.Name), keptRows).Root
				pi.Documents = uint32(len(deltas))
				pi.DocDeltas = deltas
				pi.URLRanks = ranks
				pi.FieldWords = fwords
				for fi := range pi.Fields {
					pi.Fields[fi].Documents = 0
					pi.Fields[fi].TotalWords = 0
				}
				for i := 0; i < len(deltas); i++ {
					for fi := 0; fi < fc; fi++ {
						w := fwords[i*fc+fi]
						if fi < 2 || w > 0 {
							pi.Fields[fi].Documents++
						}
						pi.Fields[fi].TotalWords += uint64(w)
					}
				}
			})
			ref.Generation = string(f.e.Generation())
		default:
			for _, o := range f.generation.Objects {
				if o.Descriptor.Kind != format.KindFragment {
					continue
				}
				rec, e := format.DecodeRecord(o.Stored, o.Descriptor, format.Context{})
				if e != nil {
					t.Fatal(e)
				}
				frag := rec.(*format.Fragment)
				if frag.DocID != ref.DocID {
					continue
				}
				if kind == "fragment" {
					delete(f.f.files, o.Descriptor.Path())
					break
				}
				switch kind {
				case "identity":
					frag.DocID++
				case "length":
					frag.Spans = frag.Spans[:1]
				case "field-display":
					frag.Title = "longer title text"
				}
				raw, d, e := format.Encode(frag)
				if e != nil {
					t.Fatal(e)
				}
				f.f.files[d.Path()] = raw
				mutateProfileIndex(t, f, 0, func(pi *format.ProfileIndex) {
					rows := auditRows(t, f, index.PagesCollection(pi.Name), pi.Pages)
					for i := range rows {
						pr := rows[i].(format.PageRow)
						if pr.DocDelta == ref.DocID {
							pr.Digest, pr.StoredSize, pr.DecodedSize = d.Digest, d.StoredSize, d.DecodedSize
							rows[i] = pr
						}
					}
					pi.Pages = selectionTree(t, f, index.PagesCollection(pi.Name), rows).Root
				})
				ref.Generation = string(f.e.Generation())
				break
			}
		}
		r, frag, err := f.e.Data(context.Background(), ref)
		if err == nil || r.URL != "" || frag != nil || f.e.CacheStats().PendingObjects != 0 {
			t.Fatalf("%s accepted %+v %v", kind, r, err)
		}
	}
}
func TestDataTitleOnlyAndOwnership(t *testing.T) {
	f := queryFixtureFor(t, []index.Document{queryDocument(t, 9, "body words", "<b> literal 😀", map[string]string{"description": "plain <tag> text"})}, []string{"description"})
	out, err := f.e.Query(context.Background(), Request{Text: "literal", Profile: "en"})
	if err != nil || len(out.Results) != 1 {
		t.Fatal(err)
	}
	ref := out.Results[0].Reference()
	if ref.WordCount != 0 {
		t.Fatal("title claimed body words")
	}
	r, frag, err := f.e.Data(context.Background(), ref)
	if err != nil || len(r.Positions) != 0 || frag == nil {
		t.Fatal("title-only data", err)
	}
	displays, err := FieldDisplays(frag, r.Locations, "en")
	if err != nil || displays[0].Text != "<b> literal 😀" {
		t.Fatal("plain field text", displays, err)
	}
	r.Locations[0].Positions[0] = 99
	again, _, err := f.e.Data(context.Background(), ref)
	if err != nil || !reflect.DeepEqual(again.Reference(), ref) {
		t.Fatal("result aliases reference/cache", err)
	}
}
