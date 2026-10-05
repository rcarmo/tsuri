package search

import (
	"context"
	"errors"
	"reflect"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

func TestDataCursorTwoRefreshes(t *testing.T) {
	for _, changed := range []bool{false, true} {
		f, head2 := twoGenerations(t)
		now := time.Unix(0, 0)
		e, err := OpenWith(context.Background(), f, Options{SnapshotLifetime: time.Minute, Now: func() time.Time { return now }})
		if err != nil {
			t.Fatal(err)
		}
		ref := ResultReference{DocID: 1, URL: "/a", Profile: "en", WordCount: 3, Generation: e.head.Manifest.Digest, Positions: []uint32{0, 2}, Weights: []float64{0, 7}}
		f.Requests = nil
		now = now.Add(time.Minute)
		c := newDataCursor(e, dataCombined, ref, Result{})
		heads := 0
		finished := false
		for i := 0; i < 64; i++ {
			s, err := c.next(context.Background())
			if err != nil {
				if !changed || CodeOf(err) != CodeStaleResult || heads != 2 || !reflect.DeepEqual(s, dataStep{}) || len(e.cache) != 0 {
					t.Fatalf("refresh failure: %+v %v", s, err)
				}
				finished = true
				break
			}
			if s.Done {
				if changed || heads != 2 {
					t.Fatal("unexpected refresh completion")
				}
				dataWantResult(t, s.Result, 1, ref.Generation)
				dataWantFragment(t, s.Fragment, 1)
				finished = true
				break
			}
			n := s.Need
			b := dataCursorBytes(t, f, n)
			if n.Metadata != nil && n.Metadata.Path == "head.json" {
				heads++
				if heads == 2 {
					query := false
					for _, v := range e.cache {
						query = query || v.desc.Kind == format.KindQueryValues
					}
					if !query || e.request != nil {
						t.Fatal("second refresh lost independent query commit")
					}
					if changed {
						b = head2
					}
				}
			}
			if n.Record != nil {
				now = time.Unix(0, 0).Add(2 * time.Minute)
				if changed && n.Record.Desc.Kind == format.KindFragment {
					t.Fatal("stale result requested fragment")
				}
			}
			if err := c.supply(context.Background(), n, b, nil); err != nil {
				t.Fatal(err)
			}
		}
		if !finished || len(f.Requests) != 0 {
			t.Fatal("host cursor failed to finish or fetched")
		}
		c.close()
	}
}

func TestDataCursorCancelledSupply(t *testing.T) {
	e, f, ref, _ := dataBaseline(t, true)
	c := newDataCursor(e, dataCombined, ref, Result{})
	n := dataCursorNeed(t, c)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	err := c.supply(ctx, n, dataCursorBytes(t, f, n), nil)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("lost cancellation cause", err)
	}
	boundaryError(t, err, CodeFetch, n.Record.Desc.Path())
	s, again := c.next(context.Background())
	if again != err || !reflect.DeepEqual(s, dataStep{}) || e.pending != nil || e.request != nil || c.slot != nil || c.route != nil || c.snapshot != nil || c.ready != nil {
		t.Fatal("cancel left work")
	}
}

func TestDataCursorNativeCancellationPrecedence(t *testing.T) {
	e, _, ref, _ := dataBaseline(t, true)
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	ref.Generation = "old"
	r, f, err := e.Data(ctx, ref)
	if CodeOf(err) != CodeStaleResult || !reflect.DeepEqual(r, Result{}) || f != nil {
		t.Fatal("native cancellation changed stale precedence", err)
	}
	ref.Generation = e.head.Manifest.Digest
	ref.Weights = nil
	_, _, err = e.Data(ctx, ref)
	var fe *format.Error
	if !errors.As(err, &fe) || fe.Code != format.CodeInvalid || fe.Msg != "invalid result reference" {
		t.Fatal("native invalid-reference contract changed", err)
	}
}
