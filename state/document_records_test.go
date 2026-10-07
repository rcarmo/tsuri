package state

import (
	"context"
	"fmt"
	"reflect"
	"testing"
)

func TestDocumentRecordsRouting(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	en := RecordRoute{Profile: "en", Field: "body", Term: "heron"}
	pt := RecordRoute{Profile: "pt", Field: "title", Term: "garça"}
	delta, report, err := s.PrepareDocuments(ctx, parent, []DocumentChange{{SourceKey: "a", Value: []byte("one"), Routes: []RecordRoute{en}}, {SourceKey: "b", Value: []byte("two"), Routes: []RecordRoute{en}}})
	if err != nil {
		t.Fatal(err)
	}
	if report.DocumentsRead != 0 || report.DocumentsChanged != 2 {
		t.Fatalf("initial report %+v", report)
	}
	first, _, err := s.CommitDelta(ctx, delta)
	if err != nil {
		t.Fatal(err)
	}
	a, _, err := s.Document(ctx, first.Root(), "a")
	if err != nil || a.ID != 0 {
		t.Fatalf("a %+v %v", a, err)
	}
	ids, _, err := s.Members(ctx, first.Root(), en)
	if err != nil || !reflect.DeepEqual(ids, []uint32{0, 1}) {
		t.Fatalf("members %v %v", ids, err)
	}
	move, report, err := s.PrepareDocuments(ctx, first, []DocumentChange{{SourceKey: "a", Value: []byte("moved"), Routes: []RecordRoute{pt}}})
	if err != nil {
		t.Fatal(err)
	}
	if report.DocumentsRead != 1 || report.DocumentsChanged != 1 || len(report.Routes) != 2 {
		t.Fatalf("move report %+v", report)
	}
	second, _, err := s.CommitDelta(ctx, move)
	if err != nil {
		t.Fatal(err)
	}
	ids, _, err = s.Members(ctx, second.Root(), en)
	if err != nil || !reflect.DeepEqual(ids, []uint32{1}) {
		t.Fatalf("old membership %v %v", ids, err)
	}
	ids, _, err = s.Members(ctx, second.Root(), pt)
	if err != nil || !reflect.DeepEqual(ids, []uint32{0}) {
		t.Fatalf("new membership %v %v", ids, err)
	}
	old, _, err := s.Document(ctx, first.Root(), "a")
	if err != nil || string(old.Value) != "one" {
		t.Fatal("parent mutated")
	}
	noop, report, err := s.PrepareDocuments(ctx, second, []DocumentChange{{SourceKey: "a", Value: []byte("moved"), Routes: []RecordRoute{pt, pt}}})
	if err != nil || noop.Root() != second.Root() || report.DocumentsChanged != 0 || report.Cost.NodesWritten != 0 {
		t.Fatalf("noop %+v %v", report, err)
	}
	removal, _, err := s.PrepareDocuments(ctx, second, []DocumentChange{{SourceKey: "a", Delete: true}})
	if err != nil {
		t.Fatal(err)
	}
	third, _, err := s.CommitDelta(ctx, removal)
	if err != nil {
		t.Fatal(err)
	}
	ids, _, err = s.Members(ctx, third.Root(), pt)
	if err != nil || len(ids) != 0 {
		t.Fatalf("removed membership %v %v", ids, err)
	}
	restored, _, err := s.PrepareDocuments(ctx, third, []DocumentChange{{SourceKey: "a", Value: []byte("back"), Routes: []RecordRoute{en}}, {SourceKey: "c", Value: []byte("new"), Routes: []RecordRoute{pt}}})
	if err != nil {
		t.Fatal(err)
	}
	fourth, _, err := s.CommitDelta(ctx, restored)
	if err != nil {
		t.Fatal(err)
	}
	a, _, err = s.Document(ctx, fourth.Root(), "a")
	if err != nil || a.ID != 0 {
		t.Fatalf("restored id %+v %v", a, err)
	}
	c, _, err := s.Document(ctx, fourth.Root(), "c")
	if err != nil || c.ID != 2 {
		t.Fatalf("new id %+v %v", c, err)
	}
	reopened := RecordStore{Dir: s.Dir}
	if _, err = reopened.Verify(ctx, fourth.Root()); err != nil {
		t.Fatal(err)
	}
	ids, _, err = reopened.Members(ctx, fourth.Root(), en)
	if err != nil || !reflect.DeepEqual(ids, []uint32{0, 1}) {
		t.Fatalf("persistent membership %v %v", ids, err)
	}
}

func TestDocumentRecordsInvalid(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	for _, changes := range [][]DocumentChange{{{SourceKey: ""}}, {{SourceKey: "a"}, {SourceKey: "a"}}, {{SourceKey: "a", Routes: []RecordRoute{{Profile: "", Field: "body"}}}}, {{SourceKey: "a", Delete: true, Value: []byte("bad")}}} {
		if _, _, err = s.PrepareDocuments(ctx, parent, changes); err == nil {
			t.Fatalf("accepted %+v", changes)
		}
	}
}

func TestDocumentRecordsScaling(t *testing.T) {
	for _, size := range []int{1000, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			ctx := context.Background()
			s := RecordStore{Dir: t.TempDir()}
			parent, err := s.Verify(ctx, "")
			if err != nil {
				t.Fatal(err)
			}
			changes := make([]DocumentChange, size)
			for i := range changes {
				changes[i] = DocumentChange{SourceKey: fmt.Sprintf("page-%08d", i), Value: []byte("old"), Routes: []RecordRoute{{Profile: "en", Field: "body", Term: fmt.Sprintf("term-%08d", i)}}}
			}
			delta, _, err := s.PrepareDocuments(ctx, parent, changes)
			if err != nil {
				t.Fatal(err)
			}
			parent, _, err = s.CommitDelta(ctx, delta)
			if err != nil {
				t.Fatal(err)
			}
			for _, c := range []DocumentChange{{SourceKey: "page-00000007", Value: []byte("new"), Routes: []RecordRoute{{Profile: "pt", Field: "title", Term: "replacement"}}}, {SourceKey: "page-00000007", Value: []byte("new"), Routes: []RecordRoute{{Profile: "pt", Field: "title", Term: "replacement"}}}, {SourceKey: "page-00000007", Delete: true}} {
				delta, report, err := s.PrepareDocuments(ctx, parent, []DocumentChange{c})
				if err != nil {
					t.Fatal(err)
				}
				next, checked, err := s.CommitDelta(ctx, delta)
				if err != nil {
					t.Fatal(err)
				}
				if report.DocumentsRead != 1 || report.Cost.NodesRead > 500 || report.Cost.NodesWritten > 250 || checked.NodesRead > 500 {
					t.Fatalf("A-SC042-002 broad routing %+v checked %+v", report, checked)
				}
				t.Logf("size=%d delete=%v changed=%d preparation=%+v admission=%+v", size, c.Delete, report.DocumentsChanged, report.Cost, checked)
				ids, cost, err := s.Members(ctx, next.Root(), RecordRoute{Profile: "pt", Field: "title", Term: "replacement"})
				if err != nil || cost.NodesRead > 100 {
					t.Fatalf("broad membership %v %+v %v", ids, cost, err)
				}
				if !c.Delete && !reflect.DeepEqual(ids, []uint32{7}) {
					t.Fatalf("membership %v", ids)
				}
				if c.Delete && len(ids) != 0 {
					t.Fatalf("removed %v", ids)
				}
				parent = next
			}
		})
	}
}

func TestDocumentRecordsMissingMembershipFails(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	route := RecordRoute{Profile: "en", Field: "body", Term: "heron"}
	delta, _, err := s.PrepareDocuments(ctx, parent, []DocumentChange{{SourceKey: "a", Value: []byte("old"), Routes: []RecordRoute{route}}})
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = s.CommitDelta(ctx, delta)
	if err != nil {
		t.Fatal(err)
	}
	// Digest-valid structural tree, semantically incomplete reverse membership.
	broken, _, err := s.PrepareDelta(ctx, parent, []RecordChange{{Key: memberKey(route, 0), Delete: true}})
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = s.CommitDelta(ctx, broken)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PrepareDocuments(ctx, parent, []DocumentChange{{SourceKey: "a", Value: []byte("old"), Routes: []RecordRoute{route}}}); err == nil {
		t.Fatal("no-op hid missing reverse membership")
	}
}

func TestDocumentRecordsMissingCounterFails(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	delta, _, err := s.PrepareDocuments(ctx, parent, []DocumentChange{{SourceKey: "a", Value: []byte("old")}})
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = s.CommitDelta(ctx, delta)
	if err != nil {
		t.Fatal(err)
	}
	broken, _, err := s.PrepareDelta(ctx, parent, []RecordChange{{Key: "meta/next-id", Delete: true}})
	if err != nil {
		t.Fatal(err)
	}
	parent, _, err = s.CommitDelta(ctx, broken)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.PrepareDocuments(ctx, parent, []DocumentChange{{SourceKey: "b", Value: []byte("new")}}); err == nil {
		t.Fatal("missing counter reused live ID")
	}
}
