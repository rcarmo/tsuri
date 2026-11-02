package index

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func filterFixture() []FilterDocument {
	return []FilterDocument{
		{ID: 9, Filters: map[string][]string{"tag": {"two", "one", "one"}, "section": {"notes"}}},
		{ID: 2, Filters: map[string][]string{"tag": {"one"}, "section": {"work"}, "empty": {}}},
		{ID: 5},
	}
}
func readFilters(t testing.TB, result tree.Result) []format.Membership {
	t.Helper()
	collection := tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: "en"}}
	fetch := fetchObjects(result)
	if err := tree.Verify(context.Background(), fetch, collection, result.Root); err != nil {
		t.Fatal(err)
	}
	rows := []format.Membership{}
	if err := tree.Walk(context.Background(), fetch, collection, result.Root, nil, func(item tree.Item) (bool, error) {
		value, err := collection.Value(item)
		if err == nil {
			rows = append(rows, value.(format.Membership))
		}
		return true, err
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}
func memberIDs(t testing.TB, result tree.Result, row format.Membership) []uint32 {
	t.Helper()
	ids := []uint32{}
	if !row.Body.Chunked {
		var id uint32
		for _, delta := range row.Body.Docs {
			id += delta
			ids = append(ids, id)
		}
		return ids
	}
	collection := tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: "en", Field: row.Field, Value: row.Value}}
	fetch := fetchObjects(result)
	if err := tree.Verify(context.Background(), fetch, collection, row.Body.Root); err != nil {
		t.Fatal(err)
	}
	if err := tree.Walk(context.Background(), fetch, collection, row.Body.Root, nil, func(item tree.Item) (bool, error) {
		value, err := collection.Value(item)
		if err == nil {
			ids = append(ids, value.(uint32))
		}
		return true, err
	}); err != nil {
		t.Fatal(err)
	}
	return ids
}
func TestBuildFiltersCanonical(t *testing.T) {
	input := filterFixture()
	result, err := BuildFilters(context.Background(), "en", input)
	if err != nil {
		t.Fatal(err)
	}
	rows := readFilters(t, result)
	want := []format.Membership{
		{Field: "section", Value: "notes", Count: 1, Body: format.MemberBody{Docs: []uint32{9}}},
		{Field: "section", Value: "work", Count: 1, Body: format.MemberBody{Docs: []uint32{2}}},
		{Field: "tag", Value: "one", Count: 2, Body: format.MemberBody{Docs: []uint32{2, 7}}},
		{Field: "tag", Value: "two", Count: 1, Body: format.MemberBody{Docs: []uint32{9}}},
	}
	if !reflect.DeepEqual(rows, want) {
		t.Fatalf("memberships %+v, want %+v", rows, want)
	}
	if !reflect.DeepEqual(input, filterFixture()) {
		t.Fatal("filter assembly mutated input")
	}
	reordered := filterFixture()
	slices.Reverse(reordered)
	for _, doc := range reordered {
		for _, values := range doc.Filters {
			slices.Reverse(values)
		}
	}
	again, err := BuildFilters(context.Background(), "en", reordered)
	if err != nil || !reflect.DeepEqual(result, again) {
		t.Fatal("filter ordering changed bytes", err)
	}
	for i, object := range result.Objects {
		if i > 0 && result.Objects[i-1].Descriptor.Digest >= object.Descriptor.Digest {
			t.Fatal("duplicate or unordered objects")
		}
	}
}
func manyFilters(n int) []FilterDocument {
	docs := make([]FilterDocument, n)
	for i := range docs {
		docs[i] = FilterDocument{ID: uint32(i), Filters: map[string][]string{"tag": {"common", "common"}}}
	}
	return docs
}
func TestBuildFiltersInlineBoundary(t *testing.T) {
	for _, count := range []int{4091, 4092} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			documents := manyFilters(count)
			result, err := BuildFilters(context.Background(), "en", documents)
			if err != nil {
				t.Fatal(err)
			}
			rows := readFilters(t, result)
			if len(rows) != 1 || rows[0].Count != uint32(count) || rows[0].Body.Chunked != (count == 4092) {
				t.Fatal("wrong inline decision or member count")
			}
			if count == 4091 {
				raw, err := rows[0].Body.MarshalCBOR()
				if err != nil || len(raw) != tree.InlineLimit {
					t.Fatal("fixture not exactly inline limit", len(raw), err)
				}
			}
			ids := memberIDs(t, result, rows[0])
			if len(ids) != count {
				t.Fatal("incomplete members closure")
			}
			for i, id := range ids {
				if id != uint32(i) {
					t.Fatal("wrong member", i, id)
				}
			}
			checkFilterOracle(t, documents, result)
			if !reflect.DeepEqual(documents, manyFilters(count)) {
				t.Fatal("member chunking mutated input")
			}
		})
	}
}
func TestBuildFiltersValidation(t *testing.T) {
	result, err := BuildFilters(context.Background(), "en", nil)
	if err != nil || result.Root.Role != format.RoleFilters || len(result.Root.Entries) != 0 || len(result.Objects) != 0 {
		t.Fatal("bad empty collection", err)
	}
	cases := map[string][]FilterDocument{
		"duplicate-id": {{ID: 1}, {ID: 1}}, "empty-field": {{Filters: map[string][]string{"": {"x"}}}}, "nul-field": {{Filters: map[string][]string{"x\x00y": {"z"}}}}, "utf8-field": {{Filters: map[string][]string{string([]byte{255}): {"z"}}}}, "empty-value": {{Filters: map[string][]string{"x": {""}}}}, "nul-value": {{Filters: map[string][]string{"x": {"y\x00z"}}}}, "utf8-value": {{Filters: map[string][]string{"x": {string([]byte{255})}}}},
	}
	for name, docs := range cases {
		t.Run(name, func(t *testing.T) {
			result, err := BuildFilters(context.Background(), "en", docs)
			if format.CodeOf(err) == "" || len(result.Objects) != 0 || len(result.Root.Entries) != 0 {
				t.Fatal("invalid input returned closure", err)
			}
		})
	}
	for _, profile := range []string{"", "en\x00", string([]byte{255})} {
		if _, err := BuildFilters(context.Background(), profile, nil); format.CodeOf(err) == "" {
			t.Fatal("bad empty context accepted", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result, err := BuildFilters(ctx, "en", filterFixture()); !errors.Is(err, context.Canceled) || len(result.Objects) != 0 {
		t.Fatal("cancelled assembly returned results", err)
	}
	docs := []FilterDocument{{ID: ^uint32(0), Filters: map[string][]string{"café": {"東京"}}}}
	result, err = BuildFilters(context.Background(), "en", docs)
	if err != nil {
		t.Fatal(err)
	}
	rows := readFilters(t, result)
	if len(rows) != 1 || !reflect.DeepEqual(memberIDs(t, result, rows[0]), []uint32{^uint32(0)}) {
		t.Fatal("lost Unicode/maximum-ID membership")
	}
}
func TestBuildTermsRejectsNULContext(t *testing.T) {
	for _, names := range [][2]string{{"en\x00", "body"}, {"en", "body\x00"}} {
		if _, err := BuildTerms(context.Background(), names[0], names[1], nil); format.CodeOf(err) == "" {
			t.Fatal("NUL context accepted for empty terms", err)
		}
	}
}
