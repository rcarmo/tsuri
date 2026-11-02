package search

import (
	"context"
	"math"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
)

func TestDataNestedOwnership(t *testing.T) {
	f := selectionFixture(t)
	r, err := f.e.Query(context.Background(), Request{Profile: "en", Filters: []Filter{{Field: "tag", All: []string{"red"}}}})
	if err != nil {
		t.Fatal(err)
	}
	ref := r.Results[0].Reference()
	_, first, err := f.e.Data(context.Background(), ref)
	if err != nil {
		t.Fatal(err)
	}
	want := cloneFragment(first)
	first.Filters[0].Values[0] = "changed"
	first.Filters[0].Field = "changed"
	_, again, err := f.e.Data(context.Background(), ref)
	if err != nil || !reflect.DeepEqual(again, want) {
		t.Fatal("nested filters alias cached data", err)
	}
}
func TestDataMaximumID(t *testing.T) {
	f := queryFixtureFor(t, []index.Document{queryDocument(t, ^uint32(0), "red blue", "red", nil)}, nil)
	ref := dataReference(t, f)
	r, frag, err := f.e.Data(context.Background(), ref)
	if err != nil || r.DocID != ^uint32(0) || frag == nil || frag.DocID != r.DocID {
		t.Fatal("maximum ID data failed", err)
	}
}
func TestDataForeignAndCompletedSupplies(t *testing.T) {
	a, b := reviewedQueryFixture(t), reviewedQueryFixture(t)
	ar, br := dataReference(t, a), dataReference(t, b)
	ac, bc := a.e.BeginData(ar), b.e.BeginData(br)
	ctx := context.Background()
	as, e := ac.Next(ctx)
	if e != nil {
		t.Fatal(e)
	}
	bs, e := bc.Next(ctx)
	if e != nil {
		t.Fatal(e)
	}
	if as.Need == nil || bs.Need == nil {
		t.Fatal("no dependency")
	}
	raw, _ := b.f.Fetch(ctx, bs.Need.Path, bs.Need.Limit)
	if e = ac.Supply(ctx, *bs.Need, raw, nil); e == nil {
		t.Fatal("foreign need accepted")
	}
	if _, e = driveData(t, bc); e != nil {
		t.Fatal("foreign failure damaged other engine", e)
	}
	c := a.e.BeginData(ar)
	done, e := driveData(t, c)
	if e != nil || done.Fragment == nil {
		t.Fatal(e)
	}
	if e = c.Supply(ctx, *as.Need, nil, nil); e == nil {
		t.Fatal("completed supply accepted")
	}
	next := a.e.BeginData(ar)
	c.Close()
	if _, e = driveData(t, next); e != nil {
		t.Fatal("closing completed cursor damaged successor", e)
	}
}
func TestDataReentrantClock(t *testing.T) {
	f := reviewedQueryFixture(t)
	ref := dataReference(t, f)
	f.e.options.SnapshotLifetime = time.Minute
	c := f.e.BeginData(ref)
	old := f.e.options.Now
	fired := false
	var successor *QueryCursor
	f.e.options.Now = func() time.Time {
		if !fired {
			fired = true
			successor = f.e.BeginQuery(Request{Text: "red", Profile: "en"})
		}
		return old()
	}
	step, err := c.Next(context.Background())
	f.e.options.Now = old
	if !fired || err == nil || step.Fragment != nil {
		t.Fatal("reentrant clock accepted data", err)
	}
	if out, e := driveQuery(t, successor); e != nil || out.Total != 3 {
		t.Fatal("clock successor lost", e)
	}
}
func TestDataSameSnapshotExpiry(t *testing.T) {
	f := reviewedQueryFixture(t)
	ref := dataReference(t, f)
	f.e.options.SnapshotLifetime = time.Minute
	old := f.e.Generation()
	f.now = f.now.Add(time.Minute)
	f.f.requests = nil
	r, frag, err := f.e.Data(context.Background(), ref)
	if err != nil || frag == nil || r.DocID != ref.DocID || f.e.Generation() != old {
		t.Fatal("same generation refresh rejected", err)
	}
	if len(f.f.requests) == 0 || f.f.requests[0].Path != "head.json" {
		t.Fatal("expired data did not refresh")
	}
}
func FuzzDataReferenceValidation(f *testing.F) {
	f.Add(uint8(0), uint32(0), float64(24))
	f.Add(uint8(4), uint32(99), math.Inf(1))
	f.Fuzz(func(t *testing.T, mode uint8, position uint32, weight float64) {
		fixture := reviewedQueryFixture(t)
		ref := dataReference(t, fixture)
		// Distinct invalid mutations must never resolve to partial output, even
		// when some dependency objects are already resident.
		switch mode % 7 {
		case 0:
			ref.Locations[0].Positions[0] = ref.Locations[0].WordCount + position%100 + 1
		case 1:
			ref.Locations[0].Field = "absent"
		case 2:
			ref.Locations[0].WordCount++
		case 3:
			ref.Generation = "wrong"
		case 4:
			ref.Locations[0].Weights[0] = -math.Abs(weight) - 1
			if math.IsNaN(weight) {
				ref.Locations[0].Weights[0] = weight
			}
		case 5:
			ref.DocID = 88
		case 6:
			ref.Locations = nil
			ref.Positions = []uint32{0}
			ref.Weights = []float64{1}
			ref.WordCount = 1
		}
		r, frag, err := fixture.e.Data(context.Background(), ref)
		if err == nil || r.URL != "" || frag != nil || fixture.e.CacheStats().PendingObjects != 0 {
			t.Fatal("invalid reference admitted data", ref, err)
		}
		if CodeOf(err) == "" {
			t.Fatal("untyped data failure", err)
		}
	})
}
