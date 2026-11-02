package index

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"slices"
	"sort"
	"testing"

	"github.com/fxamacker/cbor/v2"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func priorKeys(doc FieldDocument) []string {
	keys := make([]string, 0, len(doc.Analysis.Terms))
	for _, term := range doc.Analysis.Terms {
		keys = append(keys, term.Key)
	}
	sort.Strings(keys)
	return slices.Compact(keys)
}

func requireTermsDelta(t *testing.T, before tree.Result, after []FieldDocument, got tree.Result) tree.Result {
	t.Helper()
	full, err := BuildTerms(context.Background(), "en", "body", after)
	if err != nil {
		t.Fatal(err)
	}
	if err := got.Root.Validate(); err != nil {
		t.Fatal(err)
	}
	mode, err := cbor.CoreDetEncOptions().EncMode()
	if err != nil {
		t.Fatal(err)
	}
	a, err := mode.Marshal(got.Root)
	if err != nil {
		t.Fatal(err)
	}
	b, err := mode.Marshal(full.Root)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("edited terms root differs from complete rebuild")
	}
	oldObjects, nextObjects := map[format.Digest]tree.Object{}, map[format.Digest]tree.Object{}
	for _, o := range before.Objects {
		oldObjects[o.Descriptor.Digest] = o
	}
	for _, o := range full.Objects {
		nextObjects[o.Descriptor.Digest] = o
	}
	added := map[format.Digest]bool{}
	for _, o := range got.Objects {
		if added[o.Descriptor.Digest] {
			t.Fatal("duplicate emitted object")
		}
		added[o.Descriptor.Digest] = true
		want, exists := nextObjects[o.Descriptor.Digest]
		if !exists || want.Descriptor != o.Descriptor || !bytes.Equal(want.Stored, o.Stored) {
			t.Fatal("unreachable or incorrect emitted object")
		}
		if _, reused := oldObjects[o.Descriptor.Digest]; reused {
			t.Fatal("unchanged object emitted")
		}
	}
	for digest := range nextObjects {
		if _, reused := oldObjects[digest]; !reused && !added[digest] {
			t.Fatal("new closure object missing")
		}
	}
	released := map[format.Digest]bool{}
	for _, d := range got.Replaced {
		if released[d.Digest] {
			t.Fatal("duplicate release")
		}
		released[d.Digest] = true
		want, exists := oldObjects[d.Digest]
		if !exists || want.Descriptor != d {
			t.Fatal("released descriptor absent from parent")
		}
		if _, live := nextObjects[d.Digest]; live {
			t.Fatal("live descriptor released")
		}
	}
	for digest := range oldObjects {
		if _, live := nextObjects[digest]; !live && !released[digest] {
			t.Fatal("released closure descriptor missing")
		}
	}
	combined := tree.Result{Root: got.Root, Objects: append(slices.Clone(before.Objects), got.Objects...)}
	collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body"}}
	if err := tree.Verify(context.Background(), fetchObjects(combined), collection, got.Root); err != nil {
		t.Fatal(err)
	}
	checkTermOracle(t, after, combined)
	return full
}

func TestEditTermsRebuildAndReleases(t *testing.T) {
	ctx := context.Background()
	documents := largeTerms(400)
	before, err := BuildTerms(ctx, "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	// Preserve one common posting, change one to a new key, remove the others.
	a := analysis.Analysis{Version: format.Analyser, Profile: "en", WordCount: 2, Terms: []analysis.Term{
		{Key: "w:new", Surface: "new", Position: 1, Weight: 24, Origin: "body", Kind: analysis.KindWord},
	}}
	changes := []FieldChange{{ID: 0, Before: priorKeys(documents[0]), After: &a}}
	for _, doc := range documents[2:] {
		changes = append(changes, FieldChange{ID: doc.ID, Before: priorKeys(doc)})
	}
	changes = append(changes, FieldChange{ID: 500, After: &a})
	final := []FieldDocument{{ID: 0, Analysis: a}, documents[1], {ID: 500, Analysis: a}}
	got, err := EditTerms(ctx, fetchObjects(before), "en", "body", before.Root, changes)
	if err != nil {
		t.Fatal(err)
	}
	requireTermsDelta(t, before, final, got)
	// Removing all remaining rows releases both terms and posting descendants.
	current, err := BuildTerms(ctx, "en", "body", final)
	if err != nil {
		t.Fatal(err)
	}
	changes = nil
	for _, doc := range final {
		changes = append(changes, FieldChange{ID: doc.ID, Before: priorKeys(doc)})
	}
	got, err = EditTerms(ctx, fetchObjects(current), "en", "body", current.Root, changes)
	if err != nil {
		t.Fatal(err)
	}
	requireTermsDelta(t, current, nil, got)
	// The empty root can be populated without a fetcher.
	got, err = EditTerms(ctx, nil, "en", "body", got.Root, []FieldChange{{ID: 500, After: &a}})
	if err != nil {
		t.Fatal(err)
	}
	requireTermsDelta(t, tree.Result{Root: format.Root{Role: format.RoleTerms}}, []FieldDocument{{ID: 500, Analysis: a}}, got)
}

func TestEditTermsInlineTransitions(t *testing.T) {
	ctx := context.Background()
	documents := largeTerms(215)
	for i := range 7 {
		documents[i].Analysis.WordCount = 24
	}
	before, err := BuildTerms(ctx, "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	if readTerms(t, before)[0].Body.Chunked {
		t.Fatal("boundary fixture is not inline")
	}
	original := documents[7].Analysis
	documents[7].Analysis.WordCount = 24
	grown := documents[7].Analysis
	got, err := EditTerms(ctx, fetchObjects(before), "en", "body", before.Root, []FieldChange{{ID: documents[7].ID, Before: []string{"w:common"}, After: &grown}})
	if err != nil {
		t.Fatal(err)
	}
	chunked := requireTermsDelta(t, before, documents, got)
	if !readTerms(t, chunked)[0].Body.Chunked {
		t.Fatal("4097-byte body stayed inline")
	}
	documents[7].Analysis = original
	got, err = EditTerms(ctx, fetchObjects(chunked), "en", "body", chunked.Root, []FieldChange{{ID: documents[7].ID, Before: []string{"w:common"}, After: &original}})
	if err != nil {
		t.Fatal(err)
	}
	full := requireTermsDelta(t, chunked, documents, got)
	if readTerms(t, full)[0].Body.Chunked {
		t.Fatal("4096-byte body stayed chunked")
	}
}

func TestEditTermsBoundedCommonKey(t *testing.T) {
	ctx := context.Background()
	documents := largeTerms(10000)
	before, err := BuildTerms(ctx, "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	value := analysis.Analysis{Version: format.Analyser, Profile: "en", WordCount: 2, Terms: []analysis.Term{
		{Key: "w:common", Surface: "aaa", Position: 1, Weight: 24, Origin: "body", Kind: analysis.KindWord},
	}}
	documents[9000].Analysis = value
	read := map[format.Digest]bool{}
	fetch := fetchObjects(before)
	counting := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		read[d.Digest] = true
		return fetch(ctx, d)
	}
	got, err := EditTerms(ctx, counting, "en", "body", before.Root, []FieldChange{{ID: documents[9000].ID, Before: []string{"w:common"}, After: &value}})
	if err != nil {
		t.Fatal(err)
	}
	postingReads := 0
	for _, o := range before.Objects {
		if o.Descriptor.Kind == format.KindPostingChunk && read[o.Descriptor.Digest] {
			postingReads++
		}
	}
	t.Logf("common-key delta: posting leaves read=%d, total objects read=%d, emitted=%d", postingReads, len(read), len(got.Objects))
	if postingReads > 3 || len(got.Objects) > 4 {
		t.Fatal("common-key edit scanned or rewrote distant chunks")
	}
	requireTermsDelta(t, before, documents, got)
}

func TestEditTermsIdentityAndValidation(t *testing.T) {
	ctx := context.Background()
	documents := largeTerms(20)
	before, err := BuildTerms(ctx, "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	got, err := EditTerms(ctx, func(context.Context, format.Descriptor) ([]byte, error) {
		t.Fatal("empty edit fetched an object")
		return nil, nil
	}, "en", "body", before.Root, nil)
	if err != nil {
		t.Fatal(err)
	}
	requireTermsDelta(t, before, documents, got)
	value := documents[10].Analysis
	got, err = EditTerms(ctx, fetchObjects(before), "en", "body", before.Root, []FieldChange{{ID: documents[10].ID, Before: []string{"w:common"}, After: &value}})
	if err != nil {
		t.Fatal(err)
	}
	requireTermsDelta(t, before, documents, got)
	bad := value
	bad.Version = "invalid"
	cases := []struct {
		name    string
		changes []FieldChange
	}{
		{"duplicate ID", []FieldChange{{ID: 1}, {ID: 1}}},
		{"unordered prior keys", []FieldChange{{ID: 1, Before: []string{"z", "a"}}}},
		{"duplicate prior key", []FieldChange{{ID: 1, Before: []string{"w:common", "w:common"}}}},
		{"missing prior term", []FieldChange{{ID: 1, Before: []string{"w:absent"}}}},
		{"missing prior ID", []FieldChange{{ID: 99, Before: []string{"w:common"}}}},
		{"unclaimed prior ID", []FieldChange{{ID: documents[10].ID, After: &value}}},
		{"bad analysis", []FieldChange{{ID: 1, After: &bad}}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if _, err := EditTerms(ctx, fetchObjects(before), "en", "body", before.Root, tc.changes); format.CodeOf(err) == "" {
				t.Fatalf("invalid edit accepted: %v", err)
			}
		})
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := EditTerms(cancelled, nil, "en", "body", before.Root, nil); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
	boom := errors.New("read failure")
	if _, err := EditTerms(ctx, func(context.Context, format.Descriptor) ([]byte, error) { return nil, boom }, "en", "body", before.Root, []FieldChange{{ID: 0, Before: []string{"w:common"}}}); !errors.Is(err, boom) {
		t.Fatal(fmt.Sprintf("fetch failure lost: %v", err))
	}
}
