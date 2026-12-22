package index

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestBuildPagesLayout(t *testing.T) {
	ctx := context.Background()
	_, a, err := format.Encode(format.Fragment{DocID: 2, URL: "/z"})
	if err != nil {
		t.Fatal(err)
	}
	_, b, err := format.Encode(format.Fragment{DocID: 7, URL: "/a"})
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"body", "title", "meta:genre"}
	inputs := []PageInput{
		{ID: 7, URL: "/a", Fragment: b, Words: []uint32{5, 2, 1}},
		{ID: 2, URL: "/z", Fragment: a, Words: []uint32{3, 0, 0}},
	}
	layout, err := BuildPagesLayout(ctx, "en", names, inputs, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(layout.DocDeltas, []uint32{2, 5}) || !reflect.DeepEqual(layout.URLRanks, []uint32{1, 0}) || !reflect.DeepEqual(layout.FieldWords, []uint32{3, 0, 0, 5, 2, 1}) {
		t.Fatalf("unexpected layout columns: %+v", layout)
	}
	if len(layout.Objects) != 1 || layout.Root.Level != 1 {
		t.Fatalf("unexpected pages tree: %+v", layout.Root)
	}
	wantFields := []format.Field{
		{Name: "body", Documents: 2, TotalWords: 8},
		{Name: "title", Documents: 2, TotalWords: 2},
		{Name: "meta:genre", Documents: 1, TotalWords: 1},
	}
	if !reflect.DeepEqual(layout.Fields, wantFields) {
		t.Fatalf("fields = %+v, want %+v", layout.Fields, wantFields)
	}
	if _, err := BuildPagesLayout(ctx, "en", names, []PageInput{inputs[0], inputs[0]}, nil, nil); format.CodeOf(err) != format.CodeDuplicate {
		t.Fatal("duplicate accepted", err)
	}
	bad := b
	bad.Kind = format.KindTermLeaf
	if _, err := BuildPagesLayout(ctx, "en", names, []PageInput{{ID: 7, URL: "/a", Fragment: bad, Words: []uint32{1, 1, 0}}}, nil, nil); format.CodeOf(err) != format.CodeDescriptor {
		t.Fatal("non-fragment accepted", err)
	}
	empty, err := BuildPagesLayout(ctx, "en", names, nil, nil, nil)
	if err != nil || len(empty.DocDeltas) != 0 || len(empty.Root.Entries) != 0 || len(empty.Fields) != 3 {
		t.Fatal("empty layout is not canonical", err)
	}
}
