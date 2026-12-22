package search

import (
	"context"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
	"github.com/cucumber/godog"
)

func driveData(t testing.TB, c *DataCursor) (DataStep, error) {
	t.Helper()
	defer c.Close()
	ctx := context.Background()
	for {
		s, e := c.Next(ctx)
		if e != nil {
			return DataStep{}, e
		}
		if s.Done {
			return s, nil
		}
		if s.Need == nil {
			t.Fatal("no data need")
		}
		n := *s.Need
		again, e := c.Next(ctx)
		if e != nil || again.Need == nil || *again.Need != n {
			t.Fatal("unstable data need", e)
		}
		raw, fe := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if e = c.Supply(ctx, n, raw, fe); e != nil {
			return DataStep{}, e
		}
	}
}
func TestDataResolution(t *testing.T) {
	for _, cache := range []int64{-1, 1, 0} {
		f := reviewedQueryFixture(t)
		f.e.options.CacheBytes = cache
		query, err := f.e.Query(context.Background(), Request{Text: "red blue", Profile: "en"})
		if err != nil {
			t.Fatal(err)
		}
		for _, hit := range query.Results {
			ref := hit.Reference()
			f.f.requests = nil
			r, err := f.e.ResolveReference(context.Background(), ref)
			if err != nil || r.DocID != hit.DocID || r.URL == "" || !reflect.DeepEqual(r.Reference(), ref) {
				t.Fatalf("resolution %+v %v", r, err)
			}
			// Cold cache (<0 or 1): ProfileIndex + PageLeaf + Fragment (3); warm cache (0): first hit loads PageLeaf + Fragment (2), subsequent hits in same PageLeaf load only Fragment (1)!
			if cache < 0 || cache == 1 {
				if len(f.f.requests) != 3 {
					t.Fatalf("reference resolution requests (cache=%d): got %v want 3", cache, f.f.requests)
				}
			} else if len(f.f.requests) < 1 || len(f.f.requests) > 2 {
				t.Fatalf("reference resolution requests (cache=%d): got %v want 1..2", cache, f.f.requests)
			}
			step, err := driveData(t, f.e.BeginData(ref))
			if err != nil || step.Fragment == nil || step.Fragment.DocID != hit.DocID || step.Fragment.URL != r.URL || !reflect.DeepEqual(step.Result.Reference(), ref) {
				t.Fatalf("data %+v %v", step, err)
			}
			original := step.Fragment.Text
			step.Fragment.Text = "changed"
			if len(step.Fragment.Spans) > 0 {
				step.Fragment.Spans[0].End = 0
			}
			_, again, err := f.e.Data(context.Background(), ref)
			if err != nil || again == nil || again.Text != original || len(again.Spans) > 0 && again.Spans[0].End == 0 {
				t.Fatal("fragment aliases cache", err)
			}
			last, err := f.e.Fragment(context.Background(), hit)
			if err != nil || last == nil || last.Text != original {
				t.Fatal("native fragment", err)
			}
		}
	}
	f := selectionFixture(t)
	out, err := f.e.Query(context.Background(), Request{Profile: "en", Filters: []Filter{{Field: "tag", All: []string{"red"}}}})
	if err != nil {
		t.Fatal(err)
	}
	r, fragment, err := f.e.Data(context.Background(), out.Results[0].Reference())
	if err != nil || fragment == nil || r.URL == "" || len(r.Locations) != 0 {
		t.Fatal("filter-only data", err)
	}
}
func TestDataReferences(t *testing.T) {
	f := reviewedQueryFixture(t)
	out, err := f.e.Query(context.Background(), Request{Text: "red blue", Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*ResultReference){func(r *ResultReference) { r.Generation = "stale" }, func(r *ResultReference) { r.DocID = 88 }, func(r *ResultReference) { r.Profile = "EN" }, func(r *ResultReference) { r.Locations[0].WordCount++ }, func(r *ResultReference) { r.Locations[0].Field = "unknown" }, func(r *ResultReference) { r.Locations[0].Positions[0] = r.Locations[0].WordCount }, func(r *ResultReference) { r.Locations[0].Weights[0] = -1 }, func(r *ResultReference) { r.Positions = nil }} {
		ref := out.Results[0].Reference()
		mutate(&ref)
		r, fragment, e := f.e.Data(context.Background(), ref)
		if e == nil || r.URL != "" || fragment != nil || f.e.CacheStats().PendingObjects != 0 {
			t.Fatalf("forgery accepted %+v %v", ref, e)
		}
	}
}
func TestDataExpiry(t *testing.T) {
	f := reviewedQueryFixture(t)
	f.e.options.SnapshotLifetime = time.Minute
	out, err := f.e.Query(context.Background(), Request{Text: "red", Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	ref := out.Results[0].Reference()
	old := f.e.Generation()
	f.now = f.now.Add(time.Minute)
	f.f.files["head.json"] = []byte("broken")
	_, _, err = f.e.Data(context.Background(), ref)
	if err == nil || f.e.Generation() != old {
		t.Fatal("failed refresh lost snapshot", err)
	}
	g := f.generation
	g.Manifest.Revision++
	b, d, e := format.Encode(&g.Manifest)
	if e != nil {
		t.Fatal(e)
	}
	f.f.files[d.Path()] = b
	setHead(t, f.f, format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
	_, fragment, err := f.e.Data(context.Background(), ref)
	if err == nil || CodeOf(err) != CodeInconsistent || fragment != nil || f.e.Generation() == old {
		t.Fatal("stale data accepted", err)
	}
}
func TestDataOwnership(t *testing.T) {
	f := reviewedQueryFixture(t)
	ctx := context.Background()
	out, err := f.e.Query(ctx, Request{Text: "red blue", Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	ref := out.Results[0].Reference()
	want := out.Results[0].Reference()
	c := f.e.BeginData(ref)
	step, e := c.Next(ctx)
	if e != nil || step.Need == nil {
		t.Fatal("no data suspension", e)
	}
	ref.Positions[0] = 99
	ref.Locations[0].Positions[0] = 99
	ref.Locations[0].Weights[0] = 99
	done, e := driveData(t, c)
	if e != nil || !reflect.DeepEqual(done.Result.Reference(), want) {
		t.Fatal("uncopied data reference", e)
	}
}
func TestDataScenarios(t *testing.T) {
	suite := godog.TestSuite{Name: "data", Options: &godog.Options{Format: "progress", Paths: []string{"specs/data.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^compact field matches and positive filter-only results$`, func() {})
		s.Step(`^native and suspended data operations resolve their references$`, func() {})
		s.Step(`^exact field lengths and document identity are checked before owned display data is returned$`, func() { TestDataResolution(t); TestDataReferences(t) })
		s.Step(`^reference-only resolution does not fetch a fragment$`, func() { TestDataResolution(t) })
		s.Step(`^a reference pinned to a published snapshot$`, func() {})
		s.Step(`^expired metadata changes or refresh fails$`, func() {})
		s.Step(`^stale coordinates fail and a failed refresh preserves the pinned snapshot$`, func() { TestDataExpiry(t) })
		s.Step(`^a lazy data operation suspended at each dependency kind$`, func() {})
		s.Step(`^input arrays change or work fails, is cancelled or is replaced$`, func() {})
		s.Step(`^copied coordinates survive and failed operations return no partial data or pending admission$`, func() { TestDataOwnership(t); TestDataFailureMatrix(t); TestDataCachedReentrancy(t) })
		s.Step(`^matched body, title and metadata coordinates$`, func() {})
		s.Step(`^owned field displays and weighted excerpts are made$`, func() {})
		s.Step(`^plain text, field lengths, exact weighted windows and Unicode highlights agree$`, func() { TestDataFieldDisplays(t); TestDataExcerpts(t) })
		s.Step(`^heading sections retain local windows and escaped anchor URLs$`, func() { TestDataExcerpts(t) })
	}}
	if suite.Run() != 0 {
		t.Fatal("data scenarios failed")
	}
}
