package index

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"sort"
	"strconv"
	"testing"

	"github.com/fxamacker/cbor/v2"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

type sortDocument struct {
	id   uint32
	rows []format.DocSort
}

func fullSorts(t testing.TB, docs []sortDocument) SortDelta {
	t.Helper()
	types := map[string]uint8{}
	rows := map[string]map[uint32]string{}
	for _, doc := range docs {
		for _, row := range doc.rows {
			if kind, ok := types[row.Field]; ok && kind != row.Type {
				t.Fatal("mixed sort oracle types")
			}
			types[row.Field] = row.Type
			if rows[row.Field] == nil {
				rows[row.Field] = map[uint32]string{}
			}
			if _, exists := rows[row.Field][doc.id]; exists {
				t.Fatal("duplicate oracle row")
			}
			rows[row.Field][doc.id] = row.Value
		}
	}
	fields := make([]string, 0, len(rows))
	for field := range rows {
		fields = append(fields, field)
	}
	sort.Strings(fields)
	out := SortDelta{Roots: make([]format.SortRoot, 0, len(fields))}
	for _, field := range fields {
		collection := tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: "en", Field: field}, SortType: types[field]}
		ids := make([]uint32, 0, len(rows[field]))
		for id := range rows[field] {
			ids = append(ids, id)
		}
		slices.Sort(ids)
		items := make([]tree.Item, 0, len(ids))
		for _, id := range ids {
			item, err := collection.Item(format.SortRow{DocDelta: id, Value: rows[field][id]})
			if err != nil {
				t.Fatal(err)
			}
			items = append(items, item)
		}
		built, err := tree.Build(context.Background(), collection, items)
		if err != nil {
			t.Fatal(err)
		}
		out.Roots = append(out.Roots, format.SortRoot{Field: field, Type: types[field], Root: built.Root})
		out.Objects = append(out.Objects, built.Objects...)
	}
	return out
}

func requireSortDelta(t *testing.T, before SortDelta, docs []sortDocument, got SortDelta) SortDelta {
	t.Helper()
	full := fullSorts(t, docs)
	mode, err := cbor.CoreDetEncOptions().EncMode()
	if err != nil {
		t.Fatal(err)
	}
	a, err := mode.Marshal(got.Roots)
	if err != nil {
		t.Fatal(err)
	}
	b, err := mode.Marshal(full.Roots)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("edited sort roots differ from complete rebuild")
	}
	empty := format.Root{Role: format.RoleSorts}
	combined := requireCollectionDelta(t, tree.Result{Root: empty, Objects: before.Objects}, tree.Result{Root: empty, Objects: full.Objects}, tree.Result{Root: empty, Objects: got.Objects, Replaced: got.Replaced})
	fetch := fetchObjects(combined)
	expected := map[string]map[uint32]string{}
	for _, doc := range docs {
		for _, row := range doc.rows {
			if expected[row.Field] == nil {
				expected[row.Field] = map[uint32]string{}
			}
			expected[row.Field][doc.id] = row.Value
		}
	}
	for _, root := range got.Roots {
		collection := tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: "en", Field: root.Field}, SortType: root.Type}
		if err := tree.Verify(context.Background(), fetch, collection, root.Root); err != nil {
			t.Fatal(err)
		}
		seen := map[uint32]bool{}
		if err := tree.Walk(context.Background(), fetch, collection, root.Root, nil, func(item tree.Item) (bool, error) {
			value, err := collection.Value(item)
			if err != nil {
				return false, err
			}
			row := value.(format.SortRow)
			want, ok := expected[root.Field][row.DocDelta]
			if !ok || want != row.Value || seen[row.DocDelta] {
				t.Fatal("sort values differ from independent ID/value oracle")
			}
			seen[row.DocDelta] = true
			return true, nil
		}); err != nil {
			t.Fatal(err)
		}
		if len(seen) != len(expected[root.Field]) {
			t.Fatal("sort rows missing")
		}
	}
	return full
}

func sortFixture() []sortDocument {
	return []sortDocument{
		{id: 1, rows: []format.DocSort{{Field: "n", Type: 0, Value: "1"}, {Field: "s", Type: 1, Value: "café"}}},
		{id: 7, rows: []format.DocSort{{Field: "n", Type: 0, Value: "2"}}},
		{id: 9, rows: []format.DocSort{{Field: "s", Type: 1, Value: "z"}}},
	}
}

func TestEditSortsRebuildAndReleases(t *testing.T) {
	ctx := context.Background()
	docs := sortFixture()
	before := fullSorts(t, docs)
	a := []format.DocSort{{Field: "n", Type: 0, Value: "3"}, {Field: "s", Type: 1, Value: "東京"}}
	z := []format.DocSort{{Field: "z", Type: 1, Value: "new"}}
	last := []format.DocSort{{Field: "n", Type: 0, Value: "4"}}
	changes := []SortChange{{ID: 1, Before: docs[0].rows, After: a}, {ID: 7, Before: docs[1].rows}, {ID: 9, Before: docs[2].rows, After: z}, {ID: math.MaxUint32, After: last}}
	final := []sortDocument{{id: 1, rows: a}, {id: 9, rows: z}, {id: math.MaxUint32, rows: last}}
	snapshot, _ := json.Marshal(changes)
	got, err := EditSorts(ctx, fetchObjects(tree.Result{Objects: before.Objects}), "en", before.Roots, changes)
	if err != nil {
		t.Fatal(err)
	}
	current := requireSortDelta(t, before, final, got)
	unchanged, _ := json.Marshal(changes)
	if !bytes.Equal(snapshot, unchanged) {
		t.Fatal("sort editor mutated input rows")
	}
	changes = nil
	for _, doc := range final {
		changes = append(changes, SortChange{ID: doc.id, Before: doc.rows})
	}
	got, err = EditSorts(ctx, fetchObjects(tree.Result{Objects: current.Objects}), "en", current.Roots, changes)
	if err != nil {
		t.Fatal(err)
	}
	requireSortDelta(t, current, nil, got)
	got, err = EditSorts(ctx, nil, "en", got.Roots, []SortChange{{ID: 1, After: a}})
	if err != nil {
		t.Fatal(err)
	}
	requireSortDelta(t, SortDelta{}, []sortDocument{{id: 1, rows: a}}, got)
}

func TestEditSortsTypeChanges(t *testing.T) {
	ctx := context.Background()
	docs := []sortDocument{{id: 0, rows: []format.DocSort{{Field: "n", Type: 0, Value: "0"}}}, {id: 1, rows: []format.DocSort{{Field: "n", Type: 0, Value: "1"}}}, {id: 2, rows: []format.DocSort{{Field: "n", Type: 0, Value: "2"}}}}
	before := fullSorts(t, docs)
	fetch := fetchObjects(tree.Result{Objects: before.Objects})
	replacement := []format.DocSort{{Field: "n", Type: 1, Value: "text"}}
	got, err := EditSorts(ctx, fetch, "en", before.Roots, []SortChange{{ID: 0, Before: docs[0].rows, After: replacement}})
	if !errors.Is(err, ErrSortTypeConflict) || len(got.Objects) != 0 || len(got.Roots) != 0 {
		t.Fatal("unchanged numeric holders accepted string type", err)
	}
	changes := make([]SortChange, 0, len(docs))
	final := make([]sortDocument, 0, len(docs))
	for _, doc := range docs {
		changes = append(changes, SortChange{ID: doc.id, Before: doc.rows, After: replacement})
		final = append(final, sortDocument{id: doc.id, rows: replacement})
	}
	got, err = EditSorts(ctx, fetch, "en", before.Roots, changes)
	if err != nil {
		t.Fatal(err)
	}
	requireSortDelta(t, before, final, got)
	changes = nil
	for _, doc := range docs {
		changes = append(changes, SortChange{ID: doc.id, Before: doc.rows})
	}
	changes = append(changes, SortChange{ID: 99, After: replacement})
	got, err = EditSorts(ctx, fetch, "en", before.Roots, changes)
	if err != nil {
		t.Fatal(err)
	}
	requireSortDelta(t, before, []sortDocument{{id: 99, rows: replacement}}, got)
	changes[1].After = docs[1].rows
	if _, err := EditSorts(ctx, fetch, "en", before.Roots, changes); !errors.Is(err, ErrSortTypeConflict) {
		t.Fatal("mixed replacement types accepted", err)
	}
}

func TestEditSortsBoundedPoint(t *testing.T) {
	docs := make([]sortDocument, 10000)
	for i := range docs {
		docs[i] = sortDocument{id: uint32(i), rows: []format.DocSort{{Field: "n", Type: 0, Value: strconv.Itoa(i)}}}
	}
	before := fullSorts(t, docs)
	fetch := fetchObjects(tree.Result{Objects: before.Objects})
	read := map[format.Digest]bool{}
	counting := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		read[d.Digest] = true
		return fetch(ctx, d)
	}
	after := []format.DocSort{{Field: "n", Type: 0, Value: "-2.5"}}
	got, err := EditSorts(context.Background(), counting, "en", before.Roots, []SortChange{{ID: 9000, Before: docs[9000].rows, After: after}})
	if err != nil {
		t.Fatal(err)
	}
	leaves, total := 0, 0
	for _, o := range before.Objects {
		if o.Descriptor.Kind == format.KindSortLeaf {
			total++
			if read[o.Descriptor.Digest] {
				leaves++
			}
		}
	}
	t.Logf("sort point delta: leaves read=%d/%d, total objects read=%d, emitted=%d", leaves, total, len(read), len(got.Objects))
	if total < 4 || leaves > 3 || len(got.Objects) > 3 {
		t.Fatal("point sort edit fetched or rewrote distant leaves")
	}
	docs[9000].rows = after
	requireSortDelta(t, before, docs, got)
}

func TestEditSortsIdentityValidationAndFailures(t *testing.T) {
	ctx := context.Background()
	docs := sortFixture()
	before := fullSorts(t, docs)
	fetch := fetchObjects(tree.Result{Objects: before.Objects})
	got, err := EditSorts(ctx, func(context.Context, format.Descriptor) ([]byte, error) {
		t.Fatal("identity sort edit fetched an object")
		return nil, nil
	}, "en", before.Roots, nil)
	if err != nil {
		t.Fatal(err)
	}
	requireSortDelta(t, before, docs, got)
	count := before.Roots[0].Root.Entries[0].Count
	got.Roots[0].Root.Entries[0].Count++
	if before.Roots[0].Root.Entries[0].Count != count {
		t.Fatal("returned roots alias caller entries")
	}
	got, err = EditSorts(ctx, fetch, "en", before.Roots, []SortChange{{ID: 1, Before: docs[0].rows, After: docs[0].rows}})
	if err != nil {
		t.Fatal(err)
	}
	requireSortDelta(t, before, docs, got)
	cases := map[string][]SortChange{
		"duplicate ID":           {{ID: 1}, {ID: 1}},
		"unordered fields":       {{ID: 1, After: []format.DocSort{{Field: "z", Type: 1, Value: "x"}, {Field: "a", Type: 1, Value: "y"}}}},
		"duplicate field":        {{ID: 1, After: []format.DocSort{{Field: "x", Type: 1, Value: "a"}, {Field: "x", Type: 1, Value: "b"}}}},
		"empty field":            {{ID: 1, After: []format.DocSort{{Field: "", Type: 1, Value: "x"}}}},
		"bad number":             {{ID: 1, After: []format.DocSort{{Field: "x", Type: 0, Value: "01"}}}},
		"bad type":               {{ID: 1, After: []format.DocSort{{Field: "x", Type: 2, Value: "x"}}}},
		"wrong previous type":    {{ID: 1, Before: []format.DocSort{{Field: "n", Type: 1, Value: "1"}}}},
		"wrong previous value":   {{ID: 1, Before: []format.DocSort{{Field: "n", Type: 0, Value: "9"}}}},
		"missing previous field": {{ID: 1, Before: []format.DocSort{{Field: "x", Type: 0, Value: "1"}}}},
		"missing previous ID":    {{ID: 99, Before: docs[0].rows}},
		"unclaimed previous ID":  {{ID: 1, After: docs[0].rows}},
	}
	for name, changes := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := EditSorts(ctx, fetch, "en", before.Roots, changes); format.CodeOf(err) == "" {
				t.Fatal("invalid sort edit accepted", err)
			}
		})
	}
	for _, profile := range []string{"", "en\x00", string([]byte{255})} {
		if _, err := EditSorts(ctx, nil, profile, nil, nil); format.CodeOf(err) == "" {
			t.Fatal("invalid sort profile", err)
		}
	}
	bad := []format.SortRoot{before.Roots[1], before.Roots[0]}
	if _, err := EditSorts(ctx, nil, "en", bad, nil); format.CodeOf(err) == "" {
		t.Fatal("unordered sort roots accepted", err)
	}
	for name, alter := range map[string]func(*format.SortRoot){
		"type":  func(r *format.SortRoot) { r.Type = 2 },
		"field": func(r *format.SortRoot) { r.Field = "x\x00y" },
		"role":  func(r *format.SortRoot) { r.Root.Role = format.RoleValues },
		"empty": func(r *format.SortRoot) { r.Root = format.Root{Role: format.RoleSorts} },
	} {
		t.Run("parent-"+name, func(t *testing.T) {
			bad := slices.Clone(before.Roots)
			alter(&bad[0])
			if _, err := EditSorts(ctx, nil, "en", bad, nil); format.CodeOf(err) == "" {
				t.Fatal("invalid parent sort root accepted", err)
			}
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := EditSorts(cancelled, nil, "en", before.Roots, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	boom := errors.New("read failure")
	got, err = EditSorts(ctx, func(context.Context, format.Descriptor) ([]byte, error) { return nil, boom }, "en", before.Roots, []SortChange{{ID: 1, Before: docs[0].rows}})
	if !errors.Is(err, boom) || len(got.Objects) != 0 || len(got.Replaced) != 0 {
		t.Fatal(fmt.Sprintf("read failure returned a partial delta: %v", err))
	}
	// An earlier field can produce a candidate delta before a later read fails.
	late := before.Roots[1].Root.Entries[0].Child.Digest
	got, err = EditSorts(ctx, func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if d.Digest == late {
			return nil, boom
		}
		return fetch(ctx, d)
	}, "en", before.Roots, []SortChange{{ID: 1, Before: docs[0].rows, After: []format.DocSort{{Field: "n", Type: 0, Value: "3"}, {Field: "s", Type: 1, Value: "new"}}}})
	if !errors.Is(err, boom) || len(got.Roots) != 0 || len(got.Objects) != 0 || len(got.Replaced) != 0 {
		t.Fatal("late sort failure returned a partial delta", err)
	}
}
