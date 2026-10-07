package state

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
)

// TSURI-007.22 / SC-040: immutable private records, not public postings.
func TestRecordTreePathLocal(t *testing.T) {
	ctx := context.Background()
	for _, size := range []int{1000, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			s := RecordStore{Dir: t.TempDir()}
			changes := make([]RecordChange, size)
			for i := range changes {
				changes[i] = RecordChange{Key: fmt.Sprintf("doc/%08d", i), Value: []byte(fmt.Sprintf("value-%d", i))}
			}
			parent, _, err := s.Apply(ctx, "", changes)
			if err != nil {
				t.Fatal(err)
			}
			if err = s.Audit(ctx, parent); err != nil {
				t.Fatal(err)
			}
			child, cost, err := s.Apply(ctx, parent, []RecordChange{{Key: "doc/00000007", Value: []byte("replacement")}})
			if err != nil {
				t.Fatal(err)
			}
			t.Logf("%d records: single edit read %d nodes, wrote %d nodes", size, cost.NodesRead, cost.NodesWritten)
			if child == parent || cost.NodesRead > 100 || cost.NodesWritten > 100 {
				t.Fatalf("A-SC040-001 changed-key work: root changed=%v cost=%+v", child != parent, cost)
			}
			old, _, err := s.Get(ctx, parent, "doc/00000007")
			if err != nil || string(old) != "value-7" {
				t.Fatalf("parent changed: %q %v", old, err)
			}
			got, _, err := s.Get(ctx, child, "doc/00000007")
			if err != nil || string(got) != "replacement" {
				t.Fatalf("child: %q %v", got, err)
			}
			got[0] = 'X'
			again, _, _ := s.Get(ctx, child, "doc/00000007")
			if string(again) != "replacement" {
				t.Fatal("borrowed result")
			}
			noop, cost, err := s.Apply(ctx, child, []RecordChange{{Key: "doc/00000007", Value: []byte("replacement")}})
			if err != nil || noop != child || cost.NodesWritten != 0 {
				t.Fatalf("no-op: %s %+v %v", noop, cost, err)
			}
			removed, _, err := s.Apply(ctx, child, []RecordChange{{Key: "doc/00000007", Delete: true}})
			if err != nil {
				t.Fatal(err)
			}
			if _, _, err = s.Get(ctx, removed, "doc/00000007"); !errors.Is(err, ErrRecordMissing) {
				t.Fatalf("delete: %v", err)
			}
			if err = s.Audit(ctx, removed); err != nil {
				t.Fatal(err)
			}
			// A full rebuild has the same canonical root, independent of edit order.
			changes[7].Value = []byte("replacement")
			rebuilt, _, err := s.Apply(ctx, "", changes)
			if err != nil || rebuilt != child {
				t.Fatalf("noncanonical: %s != %s (%v)", rebuilt, child, err)
			}
		})
	}
}

func TestRecordTreeAtomicHead(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	a, _, err := s.Apply(ctx, "", []RecordChange{{Key: "a", Value: []byte("old")}})
	if err != nil {
		t.Fatal(err)
	}
	if err = s.CompareAndSwap(ctx, "", a); err != nil {
		t.Fatal(err)
	}
	b, _, err := s.Apply(ctx, a, []RecordChange{{Key: "a", Value: []byte("new")}})
	if err != nil {
		t.Fatal(err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if err = s.CompareAndSwap(cancelled, a, b); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if err = s.CompareAndSwap(ctx, "", b); !errors.Is(err, ErrRecordConflict) {
		t.Fatalf("stale: %v", err)
	}
	head, err := s.Head(ctx)
	if err != nil || head != a {
		t.Fatalf("head altered: %s %v", head, err)
	}
	if err = s.CompareAndSwap(ctx, a, b); err != nil {
		t.Fatal(err)
	}
	reopened := RecordStore{Dir: s.Dir}
	head, err = reopened.Head(ctx)
	if err != nil || head != b {
		t.Fatalf("reopen: %s %v", head, err)
	}
	// Bad content addresses are refused, and a corrupt root cannot move the head.
	path := filepath.Join(s.Dir, "records", b+".json")
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	data = bytes.Replace(data, []byte("bmV3"), []byte("YmFk"), 1) // JSON encodes []byte as base64.
	if recordDigest(data) == b {
		t.Fatal("corruption fixture did not change object")
	}
	if err = os.WriteFile(path, data, 0600); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Get(ctx, b, "a"); err == nil {
		t.Fatal("corrupt record accepted")
	}
	if err = s.CompareAndSwap(ctx, b, b); err == nil {
		t.Fatal("corrupt root admitted")
	}
	persisted, err := os.ReadFile(filepath.Join(s.Dir, "records-head"))
	if err != nil || string(persisted) != b+"\n" {
		t.Fatal("failure changed head")
	}
}

func TestRecordTreeRejectsInvalidAndCancelledChanges(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	for _, changes := range [][]RecordChange{{{Key: ""}}, {{Key: "a"}, {Key: "a"}}, {{Key: "a", Delete: true, Value: []byte("unexpected")}}} {
		if _, _, err := s.Apply(ctx, "", changes); err == nil {
			t.Fatalf("accepted %+v", changes)
		}
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err := s.Apply(cancelled, "", []RecordChange{{Key: "a", Value: []byte("v")}}); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancel: %v", err)
	}
	if _, _, err := s.Get(ctx, "../../outside", "a"); err == nil {
		t.Fatal("invalid root accepted")
	}
}

func TestRecordTreeConcurrentHandoff(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	a, _, err := s.Apply(ctx, "", []RecordChange{{Key: "a", Value: []byte("a")}})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.Apply(ctx, "", []RecordChange{{Key: "b", Value: []byte("b")}})
	if err != nil {
		t.Fatal(err)
	}
	start := make(chan struct{})
	results := make(chan error, 2)
	for _, root := range []string{a, b} {
		go func(r string) { <-start; results <- s.CompareAndSwap(ctx, "", r) }(root)
	}
	close(start)
	first, second := <-results, <-results
	if !((first == nil && errors.Is(second, ErrRecordConflict)) || (second == nil && errors.Is(first, ErrRecordConflict))) {
		t.Fatalf("two winners: %v %v", first, second)
	}
	head, err := s.Head(ctx)
	if err != nil || (head != a && head != b) {
		t.Fatalf("head %q %v", head, err)
	}
}

func TestRecordTreeFullAuditChecksUntouchedClosure(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	root, _, err := s.Apply(ctx, "", []RecordChange{{Key: "a", Value: []byte("a")}, {Key: "b", Value: []byte("b")}, {Key: "c", Value: []byte("c")}})
	if err != nil {
		t.Fatal(err)
	}
	n, err := s.transaction(ctx).load(root)
	if err != nil {
		t.Fatal(err)
	}
	child := n.Left
	if child == "" {
		child = n.Right
	}
	if child == "" {
		t.Fatal("fixture has no child")
	}
	if err = os.Remove(filepath.Join(s.Dir, "records", child+".json")); err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Get(ctx, root, n.Key); err != nil {
		t.Fatalf("path-local lookup read unrelated closure: %v", err)
	}
	if err = s.Audit(ctx, root); err == nil {
		t.Fatal("audit missed missing child")
	}
	if err = s.CompareAndSwap(ctx, "", root); err == nil {
		t.Fatal("admitted incomplete closure")
	}
	if head, err := s.Head(ctx); err != nil || head != "" {
		t.Fatalf("failed admission head: %s %v", head, err)
	}
}

func TestRecordTreeCanonicalEmptyAndInvalidUTF8(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	a, _, err := s.Apply(ctx, "", []RecordChange{{Key: "empty", Value: nil}})
	if err != nil {
		t.Fatal(err)
	}
	b, _, err := s.Apply(ctx, "", []RecordChange{{Key: "empty", Value: []byte{}}})
	if err != nil || a != b {
		t.Fatalf("empty values have distinct roots: %v", err)
	}
	if _, _, err = s.Get(ctx, a, "empty"); err != nil {
		t.Fatalf("empty confused with missing: %v", err)
	}
	if _, _, err = s.Apply(ctx, "", []RecordChange{{Key: string([]byte{0xff})}}); err == nil {
		t.Fatal("invalid UTF-8 key silently rewritten")
	}
}
