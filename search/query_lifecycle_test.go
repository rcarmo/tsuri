package search

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

func suspendedQuery(t *testing.T, f *queryFixture) *QueryCursor {
	t.Helper()
	old := tree.InlineLimit
	tree.InlineLimit = 1
	fresh := reviewedQueryFixture(t)
	tree.InlineLimit = old
	*f = *fresh
	c := f.e.BeginQuery(Request{Text: "red blue", Profile: "en"})
	ctx := context.Background()
	step, err := c.Next(ctx)
	if err != nil || step.Need == nil {
		t.Fatalf("no query dependency %+v %v", step, err)
	}
	n := *step.Need
	if err = c.Supply(ctx, n, f.f.files[n.Path], nil); err != nil {
		t.Fatal(err)
	}
	step, err = c.Next(ctx)
	if err != nil || step.Need == nil || f.e.CacheStats().PendingObjects == 0 {
		t.Fatalf("no suspended pending query %+v %v", step, err)
	}
	return c
}
func TestQueryLifecycle(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"fetch", "close", "cancel", "replace", "metadata", "wrong", "foreign", "duplicate", "reentrant", "reentrant-error"} {
		t.Run(kind, func(t *testing.T) {
			f := reviewedQueryFixture(t)
			c := suspendedQuery(t, f)
			s, err := c.Next(ctx)
			if err != nil || s.Need == nil {
				t.Fatal(err)
			}
			n := *s.Need
			var newer *QueryCursor
			switch kind {
			case "fetch":
				err = c.Supply(ctx, n, nil, errors.New("dependency unavailable"))
			case "close":
				c.Close()
				_, err = c.Next(ctx)
			case "cancel":
				cancelCtx, cancel := context.WithCancel(ctx)
				cancel()
				_, err = c.Next(cancelCtx)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation=%v", err)
				}
			case "replace":
				newer = f.e.BeginQuery(Request{Text: "blue", Profile: "en"})
				_, err = c.Next(ctx)
			case "metadata":
				meta := f.e.BeginRefresh()
				_, err = c.Next(ctx)
				meta.Close()
			case "wrong":
				n.Token++
				err = c.Supply(ctx, n, f.f.files[n.Path], nil)
			case "foreign":
				other := reviewedQueryFixture(t)
				oc := other.e.BeginQuery(Request{Text: "red blue", Profile: "en"})
				os, e := oc.Next(ctx)
				if e != nil || os.Need == nil {
					t.Fatal(e)
				}
				err = c.Supply(ctx, *os.Need, f.f.files[n.Path], nil)
				oc.Close()
			case "duplicate":
				if err = c.Supply(ctx, n, f.f.files[n.Path], nil); err != nil {
					t.Fatal(err)
				}
				err = c.Supply(ctx, n, f.f.files[n.Path], nil)
			default:
				f.f.callback = func(string) { f.f.callback = nil; newer = f.e.BeginQuery(Request{Text: "blue", Profile: "en"}) }
				raw, fetchErr := f.f.Fetch(ctx, n.Path, n.Limit)
				if kind == "reentrant-error" {
					raw = nil
					fetchErr = errors.New("late failed fetch")
				}
				err = c.Supply(ctx, n, raw, fetchErr)
				var typed *Error
				if !errors.As(err, &typed) || typed.Code != CodeInconsistent {
					t.Fatalf("stale callback=%v", err)
				}
			}
			if err == nil || f.e.CacheStats().PendingObjects != 0 {
				t.Fatalf("failed query retained work: %v", err)
			}
			terminal, e := c.Next(ctx)
			if e == nil || terminal.Response.Total != 0 || len(terminal.Response.Results) != 0 {
				t.Fatalf("partial response %+v %v", terminal, e)
			}
			if newer != nil {
				out, e := driveQuery(t, newer)
				if e != nil || out.Total != 4 {
					t.Fatalf("successor damaged %+v %v", out, e)
				}
			}
		})
	}
}
func TestQuerySnapshotRefresh(t *testing.T) {
	ctx := context.Background()
	f := reviewedQueryFixture(t)
	f.e.options.SnapshotLifetime = time.Second
	f.now = f.now.Add(2 * time.Second)
	old := f.e.Generation()
	g, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "queries", Revision: 2}, []index.Document{queryDocument(t, 31, "red", "", nil)})
	if err != nil {
		t.Fatal(err)
	}
	for _, o := range g.Objects {
		f.f.files[o.Descriptor.Path()] = o.Stored
	}
	setHead(t, f.f, format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: g.ManifestObject.Descriptor.Path(), Digest: g.ManifestObject.Descriptor.Digest, Size: g.ManifestObject.Descriptor.StoredSize}})
	c := f.e.BeginQuery(Request{Text: "red", Profile: "en"})
	first, err := c.Next(ctx)
	if err != nil || first.Need == nil || first.Need.Path != "head.json" {
		t.Fatalf("query did not stage expiry refresh %+v %v", first, err)
	}
	out, err := driveQuery(t, c)
	if err != nil || !reflect.DeepEqual(queryIDs(out), []uint32{31}) || f.e.Generation() == old {
		t.Fatalf("refresh result %+v %v", out, err)
	}
	if out.Results[0].Reference().Generation != string(f.e.Generation()) {
		t.Fatal("result bound to old snapshot")
	}
	// Refresh failure changes neither committed metadata nor its timestamp.
	opened := f.e.opened
	generation := f.e.Generation()
	f.now = f.now.Add(2 * time.Second)
	f.f.files["head.json"] = []byte("bad head")
	failed, err := f.e.Query(ctx, Request{Text: "red", Profile: "en"})
	if err == nil || failed.Total != 0 || len(failed.Results) != 0 || f.e.Generation() != generation || f.e.opened != opened {
		t.Fatalf("failed refresh changed snapshot: %+v %v", failed, err)
	}
}
func TestQueryCopiedPageAndInvalidReplacement(t *testing.T) {
	f := reviewedQueryFixture(t)
	page := &Page{Offset: 1, Limit: 1}
	c := f.e.BeginQuery(Request{Text: "red blue", Profile: "en", Page: page})
	page.Offset = 100
	out, err := driveQuery(t, c)
	if err != nil || out.Total != 3 || len(out.Results) != 1 {
		t.Fatalf("caller page changed query %+v %v", out, err)
	}
	old := f.e.BeginQuery(Request{Text: "blue", Profile: "en"})
	invalid := f.e.BeginQuery(Request{Text: "red", Profile: "en", Page: &Page{Limit: -1}})
	if _, err = invalid.Next(context.Background()); err == nil {
		t.Fatal("invalid replacement accepted")
	}
	response, err := driveQuery(t, old)
	if err != nil || response.Total != 4 {
		t.Fatalf("invalid request replaced active work %+v %v", response, err)
	}
}
func TestQueryReentrantClock(t *testing.T) {
	f := reviewedQueryFixture(t)
	f.e.options.SnapshotLifetime = time.Second
	f.now = f.now.Add(2 * time.Second)
	old := f.e.BeginQuery(Request{Text: "red", Profile: "en"})
	var newer *QueryCursor
	f.e.options.Now = func() time.Time {
		f.e.options.Now = func() time.Time { return f.now }
		newer = f.e.BeginQuery(Request{Text: "blue", Profile: "en"})
		return f.now
	}
	if step, err := old.Next(context.Background()); err == nil || step.Response.Total != 0 {
		t.Fatal("clock replacement committed old query")
	}
	if newer == nil {
		t.Fatal("clock did not replace query")
	}
	out, err := driveQuery(t, newer)
	if err != nil || out.Total != 4 {
		t.Fatalf("clock successor failed %+v %v", out, err)
	}
}
