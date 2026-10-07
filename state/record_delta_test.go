package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

func TestRecordDeltaAdmission(t *testing.T) {
	for _, size := range []int{1000, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) { testRecordDeltaAdmission(t, size) })
	}
}

func testRecordDeltaAdmission(t *testing.T, size int) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	changes := make([]RecordChange, size)
	for i := range changes {
		changes[i] = RecordChange{Key: fmt.Sprintf("doc/%08d", i), Value: []byte("old")}
	}
	root, _, err := s.Apply(ctx, "", changes)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CompareAndSwap(ctx, "", root); err != nil {
		t.Fatal(err)
	}
	parent, err := s.Verify(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	for _, change := range []RecordChange{{Key: "doc/00000007", Value: []byte("new")}, {Key: "doc/00000007", Delete: true}, {Key: "doc/00020000", Value: []byte("insert")}, {Key: "doc/00020000", Value: []byte("insert")}} {
		candidate, cost, err := s.PrepareDelta(ctx, parent, []RecordChange{change})
		if err != nil {
			t.Fatal(err)
		}
		next, checked, err := s.CommitDelta(ctx, candidate)
		if err != nil {
			t.Fatal(err)
		}
		if cost.NodesRead > 100 || checked.NodesRead > 100 {
			t.Fatalf("A-SC041-001 broad work prepare %+v commit %+v", cost, checked)
		}
		t.Logf("%s delete=%v prepare=%+v admission=%+v", change.Key, change.Delete, cost, checked)
		if err = s.Audit(ctx, next.Root()); err != nil {
			t.Fatal(err)
		}
		parent = next
	}
	if _, _, err = s.PrepareDelta(ctx, VerifiedRecords{}, nil); err == nil {
		t.Fatal("forged trust accepted")
	}
	foreign := RecordStore{Dir: t.TempDir()}
	if _, _, err = foreign.PrepareDelta(ctx, parent, nil); err == nil {
		t.Fatal("foreign trust accepted")
	}
	if _, _, err = s.CommitDelta(ctx, RecordDelta{}); err == nil {
		t.Fatal("forged delta accepted")
	}
}

func TestRecordDeltaFailures(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	root, _, err := s.Apply(ctx, "", []RecordChange{{Key: "a", Value: []byte("old")}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CompareAndSwap(ctx, "", root); err != nil {
		t.Fatal(err)
	}
	parent, err := s.Verify(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	first, _, err := s.PrepareDelta(ctx, parent, []RecordChange{{Key: "a", Value: []byte("one")}})
	if err != nil {
		t.Fatal(err)
	}
	second, _, err := s.PrepareDelta(ctx, parent, []RecordChange{{Key: "a", Value: []byte("two")}})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err = s.CommitDelta(cancelled, first); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel %v", err)
	}
	next, _, err := s.CommitDelta(ctx, first)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.CommitDelta(ctx, second); !errors.Is(err, ErrRecordConflict) {
		t.Fatalf("stale %v", err)
	}
	broken, _, err := s.PrepareDelta(ctx, next, []RecordChange{{Key: "a", Value: []byte("three")}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.Dir, "records", broken.Root()+".json"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.CommitDelta(ctx, broken); err == nil {
		t.Fatal("corrupt candidate admitted")
	}
	head, err := s.Head(ctx)
	if err != nil || head != next.Root() {
		t.Fatal("failure changed head")
	}
	if err = os.WriteFile(filepath.Join(s.Dir, "records", next.Root()+".json"), []byte("broken"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PrepareDelta(ctx, next, nil); err == nil {
		t.Fatal("corrupt touched parent accepted")
	}
	if _, err = s.Verify(ctx, next.Root()); err == nil {
		t.Fatal("audit accepted corrupt root")
	}
}

func TestRecordDeltaTouchedParentCorruption(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	root, _, err := s.Apply(ctx, "", []RecordChange{{Key: "a", Value: []byte("old")}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CompareAndSwap(ctx, "", root); err != nil {
		t.Fatal(err)
	}
	parent, err := s.Verify(ctx, root)
	if err != nil {
		t.Fatal(err)
	}
	delta, _, err := s.PrepareDelta(ctx, parent, []RecordChange{{Key: "a", Value: []byte("new")}})
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(filepath.Join(s.Dir, "records", root+".json"), []byte("corrupt parent"), 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.CommitDelta(ctx, delta); err == nil {
		t.Fatal("touched parent not rechecked")
	}
	if head, err := s.Head(ctx); err != nil || head != root {
		t.Fatal("corrupt parent failure switched head")
	}
}

func TestRecordDeltaConcurrentCommit(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := s.PrepareDelta(ctx, parent, []RecordChange{{Key: "a", Value: []byte("a")}})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.PrepareDelta(ctx, parent, []RecordChange{{Key: "b", Value: []byte("b")}})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, delta := range []RecordDelta{a, b} {
		go func(d RecordDelta) { <-start; _, _, err := s.CommitDelta(ctx, d); results <- err }(delta)
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, ErrRecordConflict)) || (second == nil && errors.Is(first, ErrRecordConflict))) {
		t.Fatalf("two winners %v %v", first, second)
	}
}
