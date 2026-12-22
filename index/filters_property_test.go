package index

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/tree"
)

type expectedMembership struct {
	field, value string
	id           uint32
}

func checkFilterOracle(t testing.TB, docs []FilterDocument, result tree.Result) {
	t.Helper()
	expected := make(map[expectedMembership]bool)
	for _, doc := range docs {
		for field, values := range doc.Filters {
			for _, value := range values {
				expected[expectedMembership{field, value, doc.ID}] = true
			}
		}
	}
	actual := make(map[expectedMembership]bool)
	for _, row := range readFilters(t, result) {
		ids := memberIDs(t, result, row)
		if row.Count != uint32(len(ids)) {
			t.Fatal("count differs from member set")
		}
		for _, id := range ids {
			key := expectedMembership{row.Field, row.Value, id}
			if actual[key] {
				t.Fatal("duplicate emitted member")
			}
			actual[key] = true
		}
	}
	if !reflect.DeepEqual(expected, actual) {
		t.Fatalf("membership oracle differs: expected %d, actual %d", len(expected), len(actual))
	}
}
func TestBuildFiltersConcurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	docs := filterFixture()
	expected, err := BuildFilters(context.Background(), "en", docs)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 8)
	for range 8 {
		go func() {
			for range 10 {
				got, err := BuildFilters(context.Background(), "en", docs)
				if err != nil || !reflect.DeepEqual(got, expected) {
					results <- fmt.Errorf("concurrent filters changed: %v", err)
					return
				}
			}
			results <- nil
		}()
	}
	for range 8 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if !reflect.DeepEqual(docs, filterFixture()) {
		t.Fatal("concurrent filters mutated input")
	}
}
func FuzzBuildFilters(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte("overlapping field/value memberships"))
	f.Add([]byte{0, 1, 2, 0, 1, 2, 255})
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 512 {
			t.Skip()
		}
		docs := make([]FilterDocument, 32)
		for i := range docs {
			docs[i] = FilterDocument{ID: uint32(i * 257), Filters: make(map[string][]string)}
		}
		for i, b := range input {
			index := i % len(docs)
			field := fmt.Sprintf("f:%d", b%3)
			value := fmt.Sprintf("v:%d", (b/3)%5)
			docs[index].Filters[field] = append(docs[index].Filters[field], value)
		}
		result, err := BuildFilters(context.Background(), "en", docs)
		if err != nil {
			t.Fatal(err)
		}
		checkFilterOracle(t, docs, result)
		slices.Reverse(docs)
		for _, doc := range docs {
			for _, values := range doc.Filters {
				slices.Reverse(values)
			}
		}
		again, err := BuildFilters(context.Background(), "en", docs)
		if err != nil || !reflect.DeepEqual(result, again) {
			t.Fatal("permutation changed filters", err)
		}
	})
}
