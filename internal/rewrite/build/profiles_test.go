package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

type assignedDocument struct {
	id  uint32
	doc Document
}

func completeGeneration(t testing.TB, config state.Config, docs []assignedDocument) index.GenerationResult {
	t.Helper()
	assigned := make([]index.Document, 0, len(docs))
	for _, doc := range docs {
		assigned = append(assigned, index.Document{ID: doc.id, URL: doc.doc.URL, Title: doc.doc.Title, Extraction: doc.doc.Extraction})
	}
	g, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "profiles", Revision: 1, Metadata: config.Metadata}, assigned)
	if err != nil {
		t.Fatal(err)
	}
	return g
}
func publicObjects(g index.GenerationResult) map[format.Digest]tree.Object {
	objects := make(map[format.Digest]tree.Object)
	for _, o := range g.Objects {
		if o.Descriptor.Kind != format.KindManifest {
			objects[o.Descriptor.Digest] = o
		}
	}
	return objects
}
func generationFetch(g index.GenerationResult) tree.Fetch {
	objects := publicObjects(g)
	return func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		o, ok := objects[d.Digest]
		if !ok || o.Descriptor != d {
			return nil, fmt.Errorf("missing oracle object %s", d.Digest)
		}
		return slices.Clone(o.Stored), nil
	}
}
func contributionRecords(t testing.TB, config state.Config, g index.GenerationResult, docs []assignedDocument) map[uint32]format.DocRecord {
	t.Helper()
	byID := make(map[uint32]assignedDocument)
	for _, doc := range docs {
		byID[doc.id] = doc
	}
	rows := make(map[uint32]format.DocRecord)
	for _, c := range g.Contributions {
		doc := byID[c.DocID]
		fp, err := Fingerprint(config, doc.doc)
		if err != nil {
			t.Fatal(err)
		}
		rows[c.DocID] = format.DocRecord{DocID: c.DocID, SourceKey: doc.doc.SourceKey, Fingerprint: fp, Profile: analysis.ProfileFor(doc.doc.Extraction.Language).Name, URL: doc.doc.URL, FieldKeys: c.FieldKeys, Filters: c.Filters, Sorts: c.Sorts, Fragment: c.Fragment}
	}
	return rows
}
func assignedEdit(t testing.TB, config state.Config, id uint32, before *format.DocRecord, after *Document) documentEdit {
	t.Helper()
	edit := documentEdit{ID: id, Before: before, After: after}
	if after != nil {
		fp, err := Fingerprint(config, *after)
		if err != nil {
			t.Fatal(err)
		}
		edit.Fingerprint = fp
	}
	return edit
}
func requireProfileDelta(t *testing.T, config state.Config, before index.GenerationResult, final []assignedDocument, got profileDelta) index.GenerationResult {
	t.Helper()
	full := completeGeneration(t, config, final)
	a, err := fingerprintEncoder.Marshal(got.Profiles)
	if err != nil {
		t.Fatal(err)
	}
	b, err := fingerprintEncoder.Marshal(full.Manifest.Profiles)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(a, b) {
		t.Fatal("composed profiles differ from complete generation build")
	}
	old, next := publicObjects(before), publicObjects(full)
	added, released := make(map[format.Digest]bool), make(map[format.Digest]bool)
	for i, o := range got.Objects {
		if i > 0 && got.Objects[i-1].Descriptor.Digest >= o.Descriptor.Digest {
			t.Fatal("unordered or duplicate composed object")
		}
		want, ok := next[o.Descriptor.Digest]
		if !ok || want.Descriptor != o.Descriptor || !bytes.Equal(want.Stored, o.Stored) {
			t.Fatal("composed object unreachable or incorrect")
		}
		if _, same := old[o.Descriptor.Digest]; same {
			t.Fatal("unchanged object emitted")
		}
		added[o.Descriptor.Digest] = true
	}
	for digest := range next {
		if _, same := old[digest]; !same && !added[digest] {
			t.Fatal("new public object missing")
		}
	}
	for i, d := range got.Released {
		if i > 0 && got.Released[i-1].Digest >= d.Digest {
			t.Fatal("unordered or duplicate release")
		}
		want, ok := old[d.Digest]
		if !ok || want.Descriptor != d {
			t.Fatal("release absent from parent")
		}
		if _, live := next[d.Digest]; live {
			t.Fatal("still-live public object released")
		}
		released[d.Digest] = true
	}
	for digest := range old {
		if _, live := next[digest]; !live && !released[digest] {
			t.Fatal("released public object missing")
		}
	}
	expected := contributionRecords(t, config, full, final)
	private := tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	for i, row := range got.Records {
		if i > 0 && got.Records[i-1].DocID >= row.DocID {
			t.Fatal("unordered or duplicate private record")
		}
		item, err := private.Item(row)
		if err != nil {
			t.Fatal(err)
		}
		want, exists := expected[row.DocID]
		if !exists {
			t.Fatal("record is not live")
		}
		golden, err := private.Item(want)
		if err != nil || !bytes.Equal(item.CBOR(), golden.CBOR()) {
			t.Fatal("private record differs from complete build", err)
		}
	}
	return full
}

func TestComposeProfilesRebuildMovesAndReleases(t *testing.T) {
	ctx := context.Background()
	config := state.Config{Metadata: []string{"a", "z"}}
	a, b, c := document(t, "a"), document(t, "b"), document(t, "c")
	b.Extraction.Language = "pt"
	docs := []assignedDocument{{2, a}, {7, b}, {9, c}}
	before := completeGeneration(t, config, docs)
	records := contributionRecords(t, config, before, docs)
	moved, _ := normaliseDocument(a)
	moved.Extraction.Language = "pt"
	changed, _ := normaliseDocument(c)
	changed.Title = "New title"
	delete(changed.Extraction.Fields.Meta, "z")
	changed.Extraction.Fields.Filters = map[string][]string{"tag": {"only"}}
	changed.Extraction.Fields.Sorts = nil
	d := document(t, "d")
	ra, rb, rc := records[2], records[7], records[9]
	edits := []documentEdit{assignedEdit(t, config, 2, &ra, &moved), assignedEdit(t, config, 7, &rb, nil), assignedEdit(t, config, 9, &rc, &changed), assignedEdit(t, config, math.MaxUint32, nil, &d)}
	snapshot, _ := json.Marshal(edits)
	got, err := composeProfiles(ctx, generationFetch(before), config, before.Manifest.Profiles, edits)
	if err != nil {
		t.Fatal(err)
	}
	final := []assignedDocument{{2, moved}, {9, changed}, {math.MaxUint32, d}}
	current := requireProfileDelta(t, config, before, final, got)
	if got.Analysed != 3 || len(got.Records) != 3 {
		t.Fatal("incorrect changed-document analysis count")
	}
	unchanged, _ := json.Marshal(edits)
	if !bytes.Equal(snapshot, unchanged) {
		t.Fatal("profile composition mutated caller changes")
	}
	for _, o := range got.Objects {
		if o.Descriptor == ra.Fragment {
			t.Fatal("profile move re-emitted unchanged fragment")
		}
	}
	currentRecords := contributionRecords(t, config, current, final)
	edits = nil
	for _, doc := range final {
		row := currentRecords[doc.id]
		edits = append(edits, assignedEdit(t, config, doc.id, &row, nil))
	}
	got, err = composeProfiles(ctx, generationFetch(current), config, current.Manifest.Profiles, edits)
	if err != nil {
		t.Fatal(err)
	}
	requireProfileDelta(t, config, current, nil, got)
	if got.Analysed != 0 || len(got.Records) != 0 {
		t.Fatal("removals were analysed or left records")
	}
	initial := []documentEdit{assignedEdit(t, config, 2, nil, &a), assignedEdit(t, config, 7, nil, &b), assignedEdit(t, config, 9, nil, &c)}
	got, err = composeProfiles(ctx, nil, config, nil, initial)
	if err != nil {
		t.Fatal(err)
	}
	requireProfileDelta(t, config, index.GenerationResult{}, docs, got)
}

func TestComposeProfilesZeroAndAbsentFields(t *testing.T) {
	config := state.Config{Metadata: []string{"a", "z"}}
	empty, err := analysis.ExtractText("", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	one, err := analysis.ExtractText("one", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	one.Fields = &analysis.Fields{Meta: map[string]string{"a": "x y"}}
	a := Document{SourceKey: "a", URL: "/a", Extraction: empty}
	b := Document{SourceKey: "b", URL: "/b", Title: "One two", Extraction: one}
	got, err := composeProfiles(context.Background(), nil, config, nil, []documentEdit{assignedEdit(t, config, 0, nil, &a), assignedEdit(t, config, 1, nil, &b)})
	if err != nil {
		t.Fatal(err)
	}
	requireProfileDelta(t, config, index.GenerationResult{}, []assignedDocument{{0, a}, {1, b}}, got)
	if len(got.Profiles) != 1 || got.Profiles[0].Documents != 2 {
		t.Fatal("incorrect profile totals")
	}
	wantDocs := []uint32{2, 2, 1, 0}
	wantWords := []uint64{1, 2, 2, 0}
	for i, field := range got.Profiles[0].Fields {
		if field.Documents != wantDocs[i] || field.TotalWords != wantWords[i] {
			t.Fatal("incorrect literal field aggregate", field)
		}
	}
}

func TestComposeProfilesCrossProfileSortConflict(t *testing.T) {
	config := state.Config{}
	a, b := document(t, "a"), document(t, "b")
	b.Extraction.Language = "pt"
	docs := []assignedDocument{{0, a}, {1, b}}
	before := completeGeneration(t, config, docs)
	records := contributionRecords(t, config, before, docs)
	row := records[0]
	changed, _ := normaliseDocument(a)
	changed.Extraction.Fields.Sorts["rank"] = analysis.SortValue{Type: analysis.SortString, Value: "text"}
	got, err := composeProfiles(context.Background(), generationFetch(before), config, before.Manifest.Profiles, []documentEdit{assignedEdit(t, config, 0, &row, &changed)})
	if !errors.Is(err, index.ErrSortTypeConflict) || len(got.Profiles) != 0 || len(got.Objects) != 0 || len(got.Records) != 0 {
		t.Fatal("cross-profile type conflict returned a partial public delta", err)
	}
}

func TestComposeProfilesBoundedDocument(t *testing.T) {
	config := state.Config{}
	extraction, err := analysis.ExtractText("common", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	extraction.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"common"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "1"}}}
	docs := make([]assignedDocument, 10000)
	for i := range docs {
		key := fmt.Sprintf("doc/%05d", i)
		docs[i] = assignedDocument{uint32(i), Document{SourceKey: key, URL: "/" + key, Extraction: extraction}}
	}
	before := completeGeneration(t, config, docs)
	records := contributionRecords(t, config, before, docs)
	row := records[9000]
	changed, _ := normaliseDocument(docs[9000].doc)
	replacement, err := analysis.ExtractText("common new", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	replacement.Fields = changed.Extraction.Fields
	changed.Extraction = replacement
	read := make(map[format.Digest]uint64)
	fetch := generationFetch(before)
	counting := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if d.Kind == format.KindFragment {
			t.Fatal("composition read an unchanged fragment")
		}
		read[d.Digest]++
		return fetch(ctx, d)
	}
	got, err := composeProfiles(context.Background(), counting, config, before.Manifest.Profiles, []documentEdit{assignedEdit(t, config, 9000, &row, &changed)})
	if err != nil {
		t.Fatal(err)
	}
	postingReads, total := 0, 0
	var postingFetches, totalFetches uint64
	for _, calls := range read {
		totalFetches += calls
	}
	for _, o := range before.Objects {
		if o.Descriptor.Kind == format.KindPostingChunk {
			total++
			if calls := read[o.Descriptor.Digest]; calls > 0 {
				postingReads++
				postingFetches += calls
			}
		}
	}
	t.Logf("profile edit: posting chunks=%d/%d posting fetches=%d unique objects=%d total fetches=%d emitted=%d analysed=%d", postingReads, total, postingFetches, len(read), totalFetches, len(got.Objects), got.Analysed)
	if total < 4 || postingReads > 3 || postingFetches > 4 || len(got.Objects) > 20 || got.Analysed != 1 || len(got.Records) != 1 {
		t.Fatal("profile edit rebuilt distant contributions")
	}
	docs[9000].doc = changed
	requireProfileDelta(t, config, before, docs, got)
}

func TestComposeProfilesIdentityAndOwnership(t *testing.T) {
	config := state.Config{Metadata: []string{"a", "z"}}
	a := document(t, "a")
	docs := []assignedDocument{{3, a}}
	before := completeGeneration(t, config, docs)
	records := contributionRecords(t, config, before, docs)
	row := records[3]
	snapshot, _ := fingerprintEncoder.Marshal(before.Manifest.Profiles)
	noFetch := func(context.Context, format.Descriptor) ([]byte, error) {
		t.Fatal("identity composition read an object")
		return nil, nil
	}
	got, err := composeProfiles(context.Background(), noFetch, config, before.Manifest.Profiles, nil)
	if err != nil {
		t.Fatal(err)
	}
	requireProfileDelta(t, config, before, docs, got)
	if got.Analysed != 0 || len(got.Records) != 0 {
		t.Fatal("identity composition analysed a document")
	}
	got.Profiles[0].Fields[0].Terms.Entries[0].Count++
	after, _ := fingerprintEncoder.Marshal(before.Manifest.Profiles)
	if !bytes.Equal(snapshot, after) {
		t.Fatal("identity result borrows parent root entries")
	}
	same, err := composeProfiles(context.Background(), generationFetch(before), config, before.Manifest.Profiles, []documentEdit{assignedEdit(t, config, 3, &row, &a)})
	if err != nil {
		t.Fatal(err)
	}
	requireProfileDelta(t, config, before, docs, same)
	if same.Analysed != 1 || len(same.Records) != 1 {
		t.Fatal("explicit unchanged replacement was not composed")
	}
	original := slices.Clone(row.FieldKeys[0].Keys)
	same.Records[0].FieldKeys[0].Keys[0] = "mutated"
	if !slices.Equal(original, row.FieldKeys[0].Keys) {
		t.Fatal("result record borrows previous contribution keys")
	}
	same.Profiles[0].Stats.Entries[0].Aggregate[0]++
	after, _ = fingerprintEncoder.Marshal(before.Manifest.Profiles)
	if !bytes.Equal(snapshot, after) {
		t.Fatal("result statistics borrow parent aggregates")
	}
}

func assertNoProfileDelta(t *testing.T, got profileDelta, err error) {
	t.Helper()
	if err == nil || len(got.Profiles) != 0 || len(got.Objects) != 0 || len(got.Released) != 0 || len(got.Records) != 0 || got.Analysed != 0 {
		t.Fatal("invalid composition returned success or a partial delta", err)
	}
}
func TestComposeProfilesRejectsInconsistentChanges(t *testing.T) {
	cases := map[string]func(*documentEdit, *state.Config, []format.Profile){
		"ID":                 func(e *documentEdit, _ *state.Config, _ []format.Profile) { e.ID++ },
		"missing-before":     func(e *documentEdit, _ *state.Config, _ []format.Profile) { e.Before = nil },
		"missing-membership": func(e *documentEdit, _ *state.Config, _ []format.Profile) { e.ID = 99; e.Before.DocID = 99 },
		"source-key":         func(e *documentEdit, _ *state.Config, _ []format.Profile) { e.After.SourceKey = "other" },
		"profile":            func(e *documentEdit, _ *state.Config, _ []format.Profile) { e.Before.Profile = "absent" },
		"URL":                func(e *documentEdit, _ *state.Config, _ []format.Profile) { e.Before.URL = "/wrong" },
		"fragment": func(e *documentEdit, _ *state.Config, _ []format.Profile) {
			e.Before.Fragment.Digest = format.Digest(fmt.Sprintf("%064x", 9))
		},
		"field-presence": func(e *documentEdit, _ *state.Config, _ []format.Profile) {
			e.Before.FieldKeys = e.Before.FieldKeys[:3]
		},
		"field-keys": func(e *documentEdit, _ *state.Config, _ []format.Profile) {
			e.Before.FieldKeys[0].Keys = []string{"nonexistent"}
		},
		"filter": func(e *documentEdit, _ *state.Config, _ []format.Profile) {
			e.Before.Filters[0].Values = []string{"nonexistent"}
		},
		"sort":        func(e *documentEdit, _ *state.Config, _ []format.Profile) { e.Before.Sorts[0].Value = "99" },
		"fingerprint": func(e *documentEdit, _ *state.Config, _ []format.Profile) { e.Fingerprint = "" },
		"selection":   func(_ *documentEdit, c *state.Config, _ []format.Profile) { c.Metadata = []string{"z"} },
		"aggregate":   func(_ *documentEdit, _ *state.Config, p []format.Profile) { p[0].Fields[0].TotalWords++ },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			config := state.Config{Metadata: []string{"a", "z"}}
			a := document(t, "a")
			docs := []assignedDocument{{3, a}}
			before := completeGeneration(t, config, docs)
			records := contributionRecords(t, config, before, docs)
			row := records[3]
			copy, _ := normaliseDocument(a)
			edit := assignedEdit(t, config, 3, &row, &copy)
			mutate(&edit, &config, before.Manifest.Profiles)
			got, err := composeProfiles(context.Background(), generationFetch(before), config, before.Manifest.Profiles, []documentEdit{edit})
			assertNoProfileDelta(t, got, err)
		})
	}
	config := state.Config{}
	a := document(t, "a")
	edit := assignedEdit(t, config, 0, nil, &a)
	for name, edits := range map[string][]documentEdit{"duplicate": {edit, edit}, "empty": {{ID: 0}}} {
		t.Run(name, func(t *testing.T) {
			got, err := composeProfiles(context.Background(), nil, config, nil, edits)
			assertNoProfileDelta(t, got, err)
		})
	}
	config.Metadata = make([]string, 255)
	for i := range config.Metadata {
		config.Metadata[i] = fmt.Sprintf("k%03d", i)
	}
	got, err := composeProfiles(context.Background(), nil, config, nil, nil)
	assertNoProfileDelta(t, got, err)
}

func TestComposeProfilesCancellationAndFetchFailures(t *testing.T) {
	config := state.Config{}
	a := document(t, "a")
	docs := []assignedDocument{{0, a}}
	before := completeGeneration(t, config, docs)
	records := contributionRecords(t, config, before, docs)
	row := records[0]
	edit := assignedEdit(t, config, 0, &row, nil)
	snapshot, _ := fingerprintEncoder.Marshal(before.Manifest.Profiles)
	sentinel := errors.New("fetch failure")
	got, err := composeProfiles(context.Background(), func(context.Context, format.Descriptor) ([]byte, error) { return nil, sentinel }, config, before.Manifest.Profiles, []documentEdit{edit})
	assertNoProfileDelta(t, got, err)
	if !errors.Is(err, sentinel) {
		t.Fatal("lost fetch error", err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	got, err = composeProfiles(ctx, nil, config, before.Manifest.Profiles, []documentEdit{edit})
	assertNoProfileDelta(t, got, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("lost cancellation", err)
	}
	ctx, cancel = context.WithCancel(context.Background())
	defer cancel()
	fetch := generationFetch(before)
	got, err = composeProfiles(ctx, func(ctx context.Context, d format.Descriptor) ([]byte, error) { cancel(); return fetch(ctx, d) }, config, before.Manifest.Profiles, []documentEdit{edit})
	assertNoProfileDelta(t, got, err)
	if !errors.Is(err, context.Canceled) {
		t.Fatal("lost mid-fetch cancellation", err)
	}
	got, err = composeProfiles(context.Background(), func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		data, e := fetch(ctx, d)
		if e == nil {
			data[len(data)-1] ^= 1
		}
		return data, e
	}, config, before.Manifest.Profiles, []documentEdit{edit})
	assertNoProfileDelta(t, got, err)
	after, _ := fingerprintEncoder.Marshal(before.Manifest.Profiles)
	if !bytes.Equal(snapshot, after) {
		t.Fatal("failed composition mutated parent roots")
	}
}
