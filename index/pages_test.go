package index

import (
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestEditPages(t *testing.T) {
	_, a, err := format.Encode(format.Fragment{DocID: 0, URL: "/a"})
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := format.Encode(format.Fragment{DocID: 7, URL: "/b"})
	if err != nil {
		t.Fatal(err)
	}
	parent := []format.Page{{ID: 0, Digest: a.Digest, StoredSize: a.StoredSize, DecodedSize: a.DecodedSize}}
	before := append([]format.Page(nil), parent...)
	changes := []PageChange{{ID: 7, Fragment: &b}, {ID: 0}}
	got, err := EditPages(parent, changes)
	if err != nil {
		t.Fatal(err)
	}
	p := format.Profile{Pages: got}
	if d, ok := p.PageOf(7); !ok || d != b {
		t.Fatal("wrong fragment lookup", d, ok)
	}
	if _, ok := p.PageOf(0); ok {
		t.Fatal("removed page remains")
	}
	if !reflect.DeepEqual(parent, before) || changes[0].ID != 7 {
		t.Fatal("input mutated")
	}
	if _, err := EditPages(parent, []PageChange{{ID: 0}, {ID: 0, Fragment: &a}}); format.CodeOf(err) != format.CodeDuplicate {
		t.Fatal("duplicate accepted", err)
	}
	bad := b
	bad.Kind = format.KindTermLeaf
	if _, err := EditPages(parent, []PageChange{{ID: 7, Fragment: &bad}}); format.CodeOf(err) != format.CodeDescriptor {
		t.Fatal("non-fragment accepted", err)
	}
	got, err = EditPages(parent, nil)
	if err != nil || !reflect.DeepEqual(got, parent) {
		t.Fatal("no-op differs", err)
	}
	got[0].ID = 9
	if parent[0].ID != 0 {
		t.Fatal("output aliases parent")
	}
	got, err = EditPages(nil, nil)
	if err != nil || got == nil || len(got) != 0 {
		t.Fatal("empty table is not canonical", err)
	}
}
