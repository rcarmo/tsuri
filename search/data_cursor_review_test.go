package search

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

type callbackContext struct {
	context.Context
	remaining int
	callback  func()
}

func (c *callbackContext) Err() error {
	if c.remaining > 0 {
		c.remaining--
		if c.remaining == 0 {
			fn := c.callback
			c.callback = nil
			fn()
		}
	}
	return c.Context.Err()
}

func reviewContext(check int, fn func()) *callbackContext {
	return &callbackContext{Context: context.Background(), remaining: check, callback: fn}
}

func TestDataReviewBorrowedMetadata(t *testing.T) {
	for _, mode := range []string{"data-head", "data-manifest", "snapshot-head", "snapshot-manifest"} {
		for _, action := range []string{"close", "stale-supply"} {
			t.Run(mode+"/"+action, func(t *testing.T) {
				e, f, ref, _ := dataBaseline(t, true)
				old := newDataCursor(e, dataCombined, ref, Result{})
				n := dataCursorNeed(t, old)
				r := e.request
				if r == nil || old.owned != r || n.Record == nil {
					t.Fatal("old cursor does not own a record request")
				}
				now := e.opened.Add(time.Minute)
				e.opt.SnapshotLifetime = time.Minute
				e.opt.Now = func() time.Time { return now }
				replacementData := newDataCursor(e, dataCombined, ref, Result{})
				defer replacementData.close()
				var newer *dataCursor
				var s *snapshotCursor
				var dn *dataNeed
				var mn metadataNeed
				bytes := f.Files["head.json"]
				changed := mode == "data-manifest"
				if mode == "data-head" || changed {
					newer = replacementData
					dn = dataCursorNeed(t, newer)
					s = newer.snapshot
					if dn.Metadata == nil || dn.Metadata.Path != "head.json" {
						t.Fatal("newer cursor did not wait for head")
					}
					if changed {
						h, b := snapshotFixture(t, 99, nil)
						if err := newer.supply(context.Background(), dn, snapshotJSON(t, h), nil); err != nil {
							t.Fatal(err)
						}
						dn = dataCursorNeed(t, newer)
						if dn.Metadata == nil || dn.Metadata.Path != h.Manifest.Path {
							t.Fatal("missing manifest need")
						}
						bytes = b
					}
					mn = *dn.Metadata
				} else {
					if mode == "snapshot-manifest" {
						s = newSnapshotCursor(e, snapshotManifest, e.head.Manifest)
						mn = cursorNeed(t, s, e.head.Manifest.Path, format.MaxManifestSize)
						bytes = f.Files[mn.Path]
					} else {
						s = newSnapshotCursor(e, snapshotRefresh, format.FileRef{})
						mn = cursorNeed(t, s, "head.json", format.MaxHeadSize)
					}
					defer s.close()
				}
				if s.baseRequest != r || e.request != r {
					t.Fatal("metadata did not borrow R")
				}
				if action == "close" {
					old.close()
				} else if err := old.supply(context.Background(), n, dataCursorBytes(t, f, n), nil); CodeOf(err) != CodeInconsistent {
					t.Fatalf("stale supply = %v", err)
				}
				var err error
				if newer != nil {
					err = newer.supply(context.Background(), dn, bytes, nil)
				} else {
					err = s.supply(context.Background(), mn, bytes, nil)
				}
				if err != nil {
					t.Fatalf("old cleanup invalidated borrowed metadata: %v", err)
				}
				if newer != nil {
					step, err := newer.next(context.Background())
					if changed {
						if CodeOf(err) != CodeStaleResult {
							t.Fatalf("refresh should commit then reject old generation: %+v, %v", step, err)
						}
					} else {
						if err != nil || step.Need == nil || step.Need.Record == nil {
							t.Fatalf("newer data did not resume: %+v, %v", step, err)
						}
						if err := newer.supply(context.Background(), step.Need, dataCursorBytes(t, f, step.Need), nil); err != nil {
							t.Fatal(err)
						}
						dataWantFragment(t, dataCursorDrive(t, newer, f).Fragment, ref.DocID)
					}
				} else {
					step, err := s.next(context.Background())
					if err != nil || !step.Done {
						t.Fatalf("standalone metadata did not commit: %+v, %v", step, err)
					}
				}
			})
		}
	}
}

func TestDataReviewBeforeBeginNilABA(t *testing.T) {
	e, _, ref, _ := dataBaseline(t, true)
	c := newDataCursor(e, dataCombined, ref, Result{})
	defer c.close()
	ctx := reviewContext(1, func() { e.begin(); e.end(nil) })
	step, err := c.next(ctx)
	if ctx.remaining != 0 {
		t.Fatal("callback not reached")
	}
	if CodeOf(err) != CodeInconsistent || !reflect.DeepEqual(step, dataStep{}) || e.request != nil {
		t.Fatalf("old cursor adopted nil ABA: %+v, %v", step, err)
	}
}

func TestDataReviewReadyFragmentReplacement(t *testing.T) {
	e, f, ref, _ := dataBaseline(t, true)
	c := newDataCursor(e, dataCombined, ref, Result{})
	defer c.close()
	for i := 0; i < 64 && c.ready == nil; i++ {
		n := dataCursorNeed(t, c)
		if err := c.supply(context.Background(), n, dataCursorBytes(t, f, n), nil); err != nil {
			t.Fatal(err)
		}
	}
	if c.ready == nil || c.owned != e.request {
		t.Fatal("fragment not staged")
	}
	var replacement *requestState
	var marker *engineTransition
	ctx := reviewContext(1, func() { e.begin(); replacement, marker = e.request, e.transition })
	step, err := c.next(ctx)
	if ctx.remaining != 0 {
		t.Fatal("callback not reached")
	}
	if CodeOf(err) != CodeInconsistent || !reflect.DeepEqual(step, dataStep{}) || e.request != replacement || e.transition != marker {
		t.Fatalf("old ready fragment committed replacement: %+v, %v", step, err)
	}
	if len(e.pending) != 0 {
		t.Fatal("replacement retained old records")
	}
}

func TestDataReviewRecordAcceptSecondErr(t *testing.T) {
	e, f, _, d := dataBaseline(t, true)
	e.begin()
	_, slot, err := e.lookupRecord(context.Background(), d, nil)
	if err != nil || slot == nil {
		t.Fatalf("lookup: %v", err)
	}
	var replacement *requestState
	ctx := reviewContext(2, func() { e.begin(); replacement = e.request })
	r, err := slot.accept(ctx, f.Files[d.Path()], nil)
	if ctx.remaining != 0 {
		t.Fatal("second cancellation check not reached")
	}
	if CodeOf(err) != CodeInconsistent || r != nil || e.request != replacement || len(e.pending) != 0 || len(e.cache) != 0 {
		t.Fatalf("old acceptance admitted into replacement: %T, %v, pending=%d", r, err, len(e.pending))
	}
}

func TestDataReviewSnapshotFinalErr(t *testing.T) {
	e, f, _, _ := dataBaseline(t, true)
	now := e.opened.Add(time.Minute)
	e.opt.SnapshotLifetime = time.Minute
	e.opt.Now = func() time.Time { return now }
	s := newSnapshotCursor(e, snapshotRefresh, format.FileRef{})
	defer s.close()
	n := cursorNeed(t, s, "head.json", format.MaxHeadSize)
	if err := s.supply(context.Background(), n, f.Files[n.Path], nil); err != nil {
		t.Fatal(err)
	}
	head, manifest, opened := e.head, e.manifest, e.opened
	var marker *engineTransition
	ctx := reviewContext(2, func() { e.begin(); e.end(nil); marker = e.transition })
	step, err := s.next(ctx)
	if ctx.remaining != 0 {
		t.Fatal("final cancellation check not reached")
	}
	if CodeOf(err) != CodeInconsistent || !reflect.DeepEqual(step, snapshotStep{}) || e.head != head || e.manifest != manifest || e.opened != opened || e.transition != marker {
		t.Fatalf("replaced same-generation snapshot committed: %+v, %v", step, err)
	}
}

func TestDataReviewWaitingRouteCancellationRoot(t *testing.T) {
	e, f, ref, _ := dataBaseline(t, true)
	root, _, err := e.queryRoute(ref.Profile)
	if err != nil {
		t.Fatal(err)
	}
	key := index.DocKey(ref.DocID)
	parent := stagedDir(t, f.Files, stagedEntry(root, key, key))
	for i := range e.manifest.Languages {
		if e.manifest.Languages[i].Profile == ref.Profile {
			e.manifest.Languages[i].QueryValues = &parent
		}
	}
	c := newDataCursor(e, dataCombined, ref, Result{})
	defer c.close()
	n := dataCursorNeed(t, c)
	if n.Record == nil || n.Record.Desc != parent {
		t.Fatal("missing route root need")
	}
	if err := c.supply(context.Background(), n, dataCursorBytes(t, f, n), nil); err != nil {
		t.Fatal(err)
	}
	n = dataCursorNeed(t, c)
	if n.Record == nil || n.Record.Desc.Path() == parent.Path() {
		t.Fatal("route did not descend")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	step, err := c.next(ctx)
	if !errors.Is(err, context.Canceled) || !reflect.DeepEqual(step, dataStep{}) {
		t.Fatalf("cancellation: %+v, %v", step, err)
	}
	boundaryError(t, err, CodeFetch, parent.Path())
}
