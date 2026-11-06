package index

import (
	"context"
	"encoding/json"
	"reflect"
	"sort"
	"testing"
	"unsafe"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

// The oracle assembles independent field/key groups before building the shared
// tree. Production sorts references and emits each term through BuildTermsStream.
func groupedTermsOracle(t *testing.T, fields []FieldDocuments) tree.Result {
	t.Helper()
	ctx := context.Background()
	c := TermsCollection("en")
	var items []tree.Item
	objects := map[format.Digest]tree.Object{}
	for _, f := range fields {
		groups, err := collectFieldTerms(ctx, "en", f.Documents)
		if err != nil {
			t.Fatal(err)
		}
		for _, key := range mapKeys(groups) {
			term, emitted, err := assembleTerm(ctx, "en", f.Field, key, groups[key])
			if err != nil {
				t.Fatal(err)
			}
			item, err := c.Item(term)
			if err != nil {
				t.Fatal(err)
			}
			items = append(items, item)
			for _, o := range emitted {
				objects[o.Descriptor.Digest] = o
			}
		}
	}
	sort.Slice(items, func(i, j int) bool { return format.Compare(items[i].Key(), items[j].Key()) < 0 })
	result, err := finishCollection(ctx, c, items, objects)
	if err != nil {
		t.Fatal(err)
	}
	return result
}

func TestCompactProfileTermsCanonical(t *testing.T) {
	if unsafe.Sizeof(occurrenceRef{}) != 12 {
		t.Fatal("occurrence scratch no longer 12 bytes")
	}
	for _, n := range []int{0, 3, 2000} {
		docs := largeTerms(n)
		for i := range docs {
			docs[i].Analysis.WordCount = 3
			docs[i].Analysis.Terms = append(docs[i].Analysis.Terms, analysis.Term{Key: "w:other", Surface: "other", Position: 2, Weight: 48, Origin: "heading", Kind: analysis.KindWord})
		}
		fields := []FieldDocuments{{Field: "title", Documents: docs}, {Field: "meta:description", Documents: termsFixture()}, {Field: "body", Documents: docs}}
		before, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		want := groupedTermsOracle(t, fields)
		got, err := BuildProfileTerms(context.Background(), "en", fields)
		if err != nil || !reflect.DeepEqual(got, want) {
			t.Fatalf("count %d: compact assembly differs: %v", n, err)
		}
		after, err := json.Marshal(fields)
		if err != nil || string(before) != string(after) {
			t.Fatal("caller analyses changed", err)
		}
	}
}
