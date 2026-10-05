package search

import (
	"context"
	"errors"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

func cursorNeed(t *testing.T, c *snapshotCursor, path string, limit int64) metadataNeed {
	t.Helper()
	step, err := c.next(context.Background())
	if err != nil || step.Done || step.Need == nil {
		t.Fatalf("next = %+v, %v; want metadata need", step, err)
	}
	if step.Need.Path != path || step.Need.Limit != limit || step.Need.Token == 0 {
		t.Fatalf("need = %+v", step.Need)
	}
	return *step.Need
}

func cursorSticky(t *testing.T, c *snapshotCursor, err error, n metadataNeed) {
	t.Helper()
	if err == nil {
		t.Fatal("expected terminal error")
	}
	step, again := c.next(context.Background())
	if again != err || step.Need != nil || step.Done {
		t.Fatalf("terminal next = %+v, %v; want %v", step, again, err)
	}
	if again := c.supply(context.Background(), n, nil, nil); again != err {
		t.Fatalf("terminal supply = %v; want %v", again, err)
	}
}

func TestSnapshotCursorStagedOpen(t *testing.T) {
	ctx := context.Background()
	h, b := snapshotFixture(t, 1, nil)
	f := snapshotFetcher(t, h, b)
	e := &Engine{fetcher: f, nextToken: 73}
	c := newSnapshotCursor(e, snapshotOpen, format.FileRef{})
	n := cursorNeed(t, c, "head.json", format.MaxHeadSize)
	step, err := c.next(ctx)
	if err != nil || step.Need == nil || *step.Need != n {
		t.Fatalf("waiting next = %+v, %v", step, err)
	}
	step.Need.Path = "mutated-copy"
	if got := cursorNeed(t, c, "head.json", format.MaxHeadSize); got != n {
		t.Fatal("caller mutation changed pending need")
	}
	if err := c.supply(ctx, n, snapshotJSON(t, h), nil); err != nil {
		t.Fatal(err)
	}
	m := cursorNeed(t, c, h.Manifest.Path, format.MaxManifestSize)
	if m.Token <= n.Token {
		t.Fatal("metadata tokens did not advance")
	}
	if err := c.supply(ctx, m, b, nil); err != nil {
		t.Fatal(err)
	}
	if e.head != (format.Head{}) || e.manifest != nil || e.cache != nil || e.request != nil || !e.opened.IsZero() || e.nextToken != 73 {
		t.Fatal("staging mutated engine snapshot/cache/request")
	}
	snapshotCalls(t, f)
	step, err = c.next(ctx)
	if err != nil || !step.Done || step.Need != nil || e.head != h || e.manifest == nil || e.manifest.Revision != 1 || e.cache == nil {
		t.Fatalf("commit = %+v, %v", step, err)
	}
	if e.activeSnapshot != nil || c.owner.live || !c.done || c.waiting || c.need != (metadataNeed{}) || c.head != (format.Head{}) || c.manifest != nil || c.baseManifest != nil || c.baseRequest != nil || c.baseHead != (format.Head{}) {
		t.Fatal("commit retained staged state")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	step, err = c.next(cancelled)
	if err != nil || !step.Done || step.Need != nil {
		t.Fatalf("completed next = %+v, %v", step, err)
	}
	snapshotCalls(t, f)
}

func TestSnapshotCursorRejectedSupplySticky(t *testing.T) {
	for _, kind := range []string{"wrong", "path", "limit", "duplicate", "superseded", "cross-engine"} {
		t.Run(kind, func(t *testing.T) {
			h, b := snapshotFixture(t, 1, nil)
			e := &Engine{fetcher: snapshotFetcher(t, h, b)}
			c := newSnapshotCursor(e, snapshotOpen, format.FileRef{})
			n := cursorNeed(t, c, "head.json", format.MaxHeadSize)
			supplied := n
			switch kind {
			case "wrong":
				supplied.Token++
			case "path":
				supplied.Path = "other.json"
			case "limit":
				supplied.Limit++
			case "duplicate":
				if err := c.supply(context.Background(), n, snapshotJSON(t, h), nil); err != nil {
					t.Fatal(err)
				}
				cursorNeed(t, c, h.Manifest.Path, format.MaxManifestSize)
			case "superseded":
				newSnapshotCursor(e, snapshotOpen, format.FileRef{})
			case "cross-engine":
				other := newSnapshotCursor(&Engine{}, snapshotOpen, format.FileRef{})
				supplied = cursorNeed(t, other, "head.json", format.MaxHeadSize)
				if supplied.Token != n.Token {
					t.Fatal("cross-engine fixture should share numeric token")
				}
			}
			err := c.supply(context.Background(), supplied, snapshotJSON(t, h), nil)
			path := "head.json"
			if kind == "duplicate" {
				path = h.Manifest.Path
			}
			boundaryError(t, err, CodeInconsistent, path)
			cursorSticky(t, c, err, n)
			if e.manifest != nil || e.head != (format.Head{}) {
				t.Fatal("rejected supply changed snapshot")
			}
		})
	}
}

func TestSnapshotCursorRequestInvalidation(t *testing.T) {
	for _, kind := range []string{"begin-end-nil-ABA", "end-nil", "reset"} {
		t.Run(kind, func(t *testing.T) {
			e := &Engine{}
			c := newSnapshotCursor(e, snapshotOpen, format.FileRef{})
			n := cursorNeed(t, c, "head.json", format.MaxHeadSize)
			switch kind {
			case "begin-end-nil-ABA":
				e.begin()
				e.end(nil)
			case "end-nil":
				e.end(nil)
			case "reset":
				e.resetCache()
			}
			if e.request != nil || e.activeSnapshot != nil {
				t.Fatal("invalidation did not restore nil request/release owner")
			}
			_, err := c.next(context.Background())
			boundaryError(t, err, CodeInconsistent, "head.json")
			cursorSticky(t, c, err, n)
		})
	}
}

func TestSnapshotCursorCancelledRefreshCommit(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	h1, b1 := snapshotFixture(t, 1, nil)
	h2, b2 := snapshotFixture(t, 2, nil)
	f := snapshotFetcher(t, h1, b1)
	now := time.Date(2026, 1, 1, 0, 0, 0, 0, time.UTC)
	e, err := OpenWith(ctx, f, Options{SnapshotLifetime: time.Minute, Now: func() time.Time { return now }})
	if err != nil {
		t.Fatal(err)
	}
	snapshotSeed(e)
	unchanged := snapshotUnchanged(t, e)
	f.calls = nil
	now = now.Add(time.Minute)
	c := newSnapshotCursor(e, snapshotRefresh, format.FileRef{})
	n := cursorNeed(t, c, "head.json", format.MaxHeadSize)
	if err := c.supply(ctx, n, snapshotJSON(t, h2), nil); err != nil {
		t.Fatal(err)
	}
	n = cursorNeed(t, c, h2.Manifest.Path, format.MaxManifestSize)
	if err := c.supply(ctx, n, b2, nil); err != nil {
		t.Fatal(err)
	}
	unchanged()
	cancel()
	_, err = c.next(ctx)
	boundaryError(t, err, CodeFetch, h2.Manifest.Path)
	if !errors.Is(err, context.Canceled) {
		t.Fatalf("commit error = %v", err)
	}
	cursorSticky(t, c, err, n)
	unchanged()
	snapshotCalls(t, f)
}

func TestSnapshotCursorMetadataTokenLifetime(t *testing.T) {
	h, b := snapshotFixture(t, 1, nil)
	e := &Engine{fetcher: snapshotFetcher(t, h, b), nextMetadataToken: ^uint64(0) - 1, nextToken: 73}
	old := newSnapshotCursor(e, snapshotManifest, h.Manifest)
	n := cursorNeed(t, old, h.Manifest.Path, format.MaxManifestSize)
	if n.Token != ^uint64(0) {
		t.Fatal("maximum metadata token was not issued")
	}
	if err := old.supply(context.Background(), n, b, nil); err != nil {
		t.Fatal(err)
	}
	step, err := old.next(context.Background())
	if err != nil || !step.Done || e.head != h || e.manifest == nil {
		t.Fatalf("maximum-token manifest commit = %+v, %v", step, err)
	}
	manifest := e.manifest
	old.close()
	e.resetCache()
	if e.nextMetadataToken != n.Token || e.nextToken != 73 {
		t.Fatal("reset changed token counters")
	}
	fresh := newSnapshotCursor(e, snapshotOpen, format.FileRef{})
	owner := e.activeSnapshot
	old.close()
	if e.activeSnapshot != owner || !owner.live {
		t.Fatal("old close invalidated new cursor")
	}
	_, err = fresh.next(context.Background())
	boundaryError(t, err, CodeInconsistent, "head.json")
	cursorSticky(t, fresh, err, n)
	if e.nextMetadataToken != n.Token || e.manifest != manifest || e.head != h {
		t.Fatal("exhaustion wrapped token or committed metadata")
	}
}
