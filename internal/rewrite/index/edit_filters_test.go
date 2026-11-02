package index

import (
	"context"
	"encoding/json"
	"errors"
	"math"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func requireFiltersDelta(t *testing.T, before tree.Result, after []FilterDocument, got tree.Result) tree.Result {
	t.Helper()
	full, err := BuildFilters(context.Background(), "en", after)
	if err != nil {
		t.Fatal(err)
	}
	combined := requireCollectionDelta(t, before, full, got)
	checkFilterOracle(t, after, combined)
	return full
}

func TestEditFiltersRebuildAndReleases(t *testing.T) {
	ctx := context.Background()
	docs := filterFixture()
	before, err := BuildFilters(ctx, "en", docs)
	if err != nil {
		t.Fatal(err)
	}
	after := map[string][]string{"tag": {"one", "new", "new"}, "café": {"東京"}}
	changes := []FilterChange{
		{ID: docs[0].ID, Before: docs[0].Filters, After: after},
		{ID: docs[1].ID, Before: docs[1].Filters},
		{ID: math.MaxUint32, After: after},
	}
	final := []FilterDocument{{ID: docs[0].ID, Filters: after}, {ID: math.MaxUint32, Filters: after}, docs[2]}
	snapshot, _ := json.Marshal(changes)
	got, err := EditFilters(ctx, fetchObjects(before), "en", before.Root, changes)
	if err != nil {
		t.Fatal(err)
	}
	current := requireFiltersDelta(t, before, final, got)
	unchanged, _ := json.Marshal(changes)
	if string(snapshot) != string(unchanged) {
		t.Fatal("filter edit mutated input sets")
	}
	changes = nil
	for _, doc := range final {
		changes = append(changes, FilterChange{ID: doc.ID, Before: doc.Filters})
	}
	got, err = EditFilters(ctx, fetchObjects(current), "en", current.Root, changes)
	if err != nil {
		t.Fatal(err)
	}
	requireFiltersDelta(t, current, nil, got)
	got, err = EditFilters(ctx, nil, "en", got.Root, []FilterChange{{ID: 7, After: after}})
	if err != nil {
		t.Fatal(err)
	}
	requireFiltersDelta(t, tree.Result{Root: format.Root{Role: format.RoleFilters}}, []FilterDocument{{ID: 7, Filters: after}}, got)

	// A fully removed chunked membership releases every descendant.
	docs = manyFilters(1000)
	for i := range docs {
		docs[i].ID = uint32(i) * 4000000
	}
	before, err = BuildFilters(ctx, "en", docs)
	if err != nil {
		t.Fatal(err)
	}
	if !readFilters(t, before)[0].Body.Chunked {
		t.Fatal("release fixture is not chunked")
	}
	changes = nil
	for _, doc := range docs {
		changes = append(changes, FilterChange{ID: doc.ID, Before: doc.Filters})
	}
	got, err = EditFilters(ctx, fetchObjects(before), "en", before.Root, changes)
	if err != nil {
		t.Fatal(err)
	}
	requireFiltersDelta(t, before, nil, got)
}

func TestEditFiltersInlineTransitions(t *testing.T) {
	ctx := context.Background()
	docs := manyFilters(4091)
	before, err := BuildFilters(ctx, "en", docs)
	if err != nil {
		t.Fatal(err)
	}
	values := map[string][]string{"tag": {"common"}}
	got, err := EditFilters(ctx, fetchObjects(before), "en", before.Root, []FilterChange{{ID: 4091, After: values}})
	if err != nil {
		t.Fatal(err)
	}
	chunked := requireFiltersDelta(t, before, append(slices.Clone(docs), FilterDocument{ID: 4091, Filters: values}), got)
	if !readFilters(t, chunked)[0].Body.Chunked {
		t.Fatal("4097-byte members stayed inline")
	}
	got, err = EditFilters(ctx, fetchObjects(chunked), "en", chunked.Root, []FilterChange{{ID: 4091, Before: values}})
	if err != nil {
		t.Fatal(err)
	}
	full := requireFiltersDelta(t, chunked, docs, got)
	if readFilters(t, full)[0].Body.Chunked {
		t.Fatal("4096-byte members stayed chunked")
	}
}

func TestEditFiltersBoundedCommonSet(t *testing.T) {
	ctx := context.Background()
	docs := manyFilters(65536)
	before, err := BuildFilters(ctx, "en", docs)
	if err != nil {
		t.Fatal(err)
	}
	read := map[format.Digest]bool{}
	fetch := fetchObjects(before)
	counting := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		read[d.Digest] = true
		return fetch(ctx, d)
	}
	got, err := EditFilters(ctx, counting, "en", before.Root, []FilterChange{{ID: docs[62000].ID, Before: docs[62000].Filters}})
	if err != nil {
		t.Fatal(err)
	}
	memberReads, memberTotal := 0, 0
	for _, o := range before.Objects {
		if o.Descriptor.Kind == format.KindMemberChunk {
			memberTotal++
			if read[o.Descriptor.Digest] {
				memberReads++
			}
		}
	}
	t.Logf("common-set delta: member leaves read=%d/%d, total objects read=%d, emitted=%d", memberReads, memberTotal, len(read), len(got.Objects))
	if memberTotal < 4 || memberReads > 3 || len(got.Objects) > 4 {
		t.Fatal("common-set edit scanned or rewrote distant member chunks")
	}
	requireFiltersDelta(t, before, slices.Delete(slices.Clone(docs), 62000, 62001), got)
}

func TestEditFiltersMemberReadFailures(t *testing.T) {
	ctx := context.Background()
	docs := manyFilters(4092)
	before, err := BuildFilters(ctx, "en", docs)
	if err != nil {
		t.Fatal(err)
	}
	boom := errors.New("member read failure")
	fetch := fetchObjects(before)
	changes := []FilterChange{{ID: 4000, Before: docs[4000].Filters}}
	got, err := EditFilters(ctx, func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if d.Kind == format.KindMemberChunk {
			return nil, boom
		}
		return fetch(ctx, d)
	}, "en", before.Root, changes)
	if !errors.Is(err, boom) || len(got.Objects) != 0 || len(got.Replaced) != 0 {
		t.Fatal("member failure returned a partial delta", err)
	}
	cancelled, cancel := context.WithCancel(ctx)
	defer cancel()
	got, err = EditFilters(cancelled, func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if d.Kind == format.KindMemberChunk {
			cancel()
		}
		return fetch(ctx, d)
	}, "en", before.Root, changes)
	if !errors.Is(err, context.Canceled) || len(got.Objects) != 0 || len(got.Replaced) != 0 {
		t.Fatal("cancelled member read returned a partial delta", err)
	}
}

func TestEditFiltersIdentityAndValidation(t *testing.T) {
	ctx := context.Background()
	docs := manyFilters(5)
	before, err := BuildFilters(ctx, "en", docs)
	if err != nil {
		t.Fatal(err)
	}
	got, err := EditFilters(ctx, func(context.Context, format.Descriptor) ([]byte, error) {
		t.Fatal("empty filter edit fetched an object")
		return nil, nil
	}, "en", before.Root, nil)
	if err != nil {
		t.Fatal(err)
	}
	requireFiltersDelta(t, before, docs, got)
	got, err = EditFilters(ctx, fetchObjects(before), "en", before.Root, []FilterChange{{ID: 2, Before: docs[2].Filters, After: map[string][]string{"tag": {"common", "common"}, "empty": {}}}})
	if err != nil {
		t.Fatal(err)
	}
	requireFiltersDelta(t, before, docs, got)
	cases := map[string][]FilterChange{
		"duplicate ID":              {{ID: 1}, {ID: 1}},
		"bad previous field":        {{ID: 1, Before: map[string][]string{"": {"x"}}}},
		"bad previous value":        {{ID: 1, Before: map[string][]string{"tag": {""}}}},
		"bad replacement field":     {{ID: 1, After: map[string][]string{"x\x00y": {}}}},
		"bad replacement value":     {{ID: 1, After: map[string][]string{"tag": {string([]byte{255})}}}},
		"missing previous pair":     {{ID: 1, Before: map[string][]string{"tag": {"absent"}}}},
		"missing previous member":   {{ID: 99, Before: docs[0].Filters}},
		"unclaimed previous member": {{ID: 2, After: docs[2].Filters}},
	}
	for name, changes := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := EditFilters(ctx, fetchObjects(before), "en", before.Root, changes); format.CodeOf(err) == "" {
				t.Fatal("invalid filter edit accepted", err)
			}
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := EditFilters(cancelled, nil, "en", before.Root, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	boom := errors.New("read failure")
	if _, err := EditFilters(ctx, func(context.Context, format.Descriptor) ([]byte, error) { return nil, boom }, "en", before.Root, []FilterChange{{ID: 0, Before: docs[0].Filters}}); !errors.Is(err, boom) {
		t.Fatal(err)
	}
	for _, profile := range []string{"", "en\x00", string([]byte{255})} {
		if _, err := EditFilters(ctx, nil, profile, before.Root, nil); format.CodeOf(err) == "" {
			t.Fatal("invalid profile accepted", err)
		}
	}
}
