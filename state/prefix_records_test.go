package state

import (
	"context"
	"testing"
)

func TestPrefixRecords(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	root, _, err := s.Apply(ctx, "", []RecordChange{{Key: "a/1", Value: []byte("one")}, {Key: "a/2", Value: []byte("two")}, {Key: "b/1", Value: []byte("other")}})
	if err != nil {
		t.Fatal(err)
	}
	got, _, err := s.PrefixRecords(ctx, root, "a/")
	if err != nil || len(got) != 2 || got[0].Key != "a/1" || got[1].Key != "a/2" {
		t.Fatalf("prefix %v %v", got, err)
	}
	got[0].Value[0] = 'X'
	again, _, err := s.PrefixRecords(ctx, root, "a/")
	if err != nil || string(again[0].Value) != "one" {
		t.Fatal("borrowed values")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err = s.PrefixRecords(cancelled, root, "a/"); err == nil {
		t.Fatal("cancel ignored")
	}
}
