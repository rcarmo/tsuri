package index

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func termsFixture() []FieldDocument {
	return []FieldDocument{
		{ID: 7, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 12, Terms: []analysis.Term{
			{Key: "w:cafe", Surface: "café", Position: 3, Weight: 24, Origin: "body", Kind: analysis.KindWord},
			{Key: "w:cafe", Surface: "cafe", Position: 4, Weight: 24, Origin: "attribute", Kind: analysis.KindCompound, Variant: true},
			{Key: "w:other", Surface: "other", Position: 1, Weight: 24, Origin: "body", Kind: analysis.KindWord},
		}}},
		{ID: 2, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 10, Terms: []analysis.Term{
			{Key: "w:cafe", Surface: "café", Position: 5, Weight: 72, Origin: "heading", Kind: analysis.KindWord},
			{Key: "w:cafe", Surface: "café", Position: 2, Weight: 72, Origin: "heading", Kind: analysis.KindWord},
			{Key: "w:cafe", Surface: "café", Position: 2, Weight: 72, Origin: "heading", Kind: analysis.KindWord},
		}}},
	}
}
func fetchObjects(result tree.Result) tree.Fetch {
	objects := make(map[format.Digest]tree.Object, len(result.Objects))
	for _, object := range result.Objects {
		objects[object.Descriptor.Digest] = object
	}
	return func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		object, ok := objects[d.Digest]
		if !ok || object.Descriptor != d {
			return nil, fmt.Errorf("missing or conflicting object %s", d.Digest)
		}
		return bytes.Clone(object.Stored), nil
	}
}
func readTerms(t testing.TB, result tree.Result) []format.Term {
	t.Helper()
	collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body"}}
	var terms []format.Term
	if err := tree.Walk(context.Background(), fetchObjects(result), collection, result.Root, nil, func(item tree.Item) (bool, error) {
		value, err := collection.Value(item)
		if err == nil {
			terms = append(terms, value.(format.Term))
		}
		return true, err
	}); err != nil {
		t.Fatal(err)
	}
	if err := tree.Verify(context.Background(), fetchObjects(result), collection, result.Root); err != nil {
		t.Fatal(err)
	}
	return terms
}

func TestBuildTermsRuns(t *testing.T) {
	input := termsFixture()
	before := termsFixture()
	result, err := BuildTerms(context.Background(), "en", "body", input)
	if err != nil {
		t.Fatal(err)
	}
	terms := readTerms(t, result)
	if len(terms) != 2 || terms[0].Key != "w:cafe" || terms[1].Key != "w:other" {
		t.Fatalf("wrong term rows: %+v", terms)
	}
	cafe := terms[0]
	if cafe.DF != 2 || cafe.Body.Chunked {
		t.Fatalf("wrong dictionary/DF: %+v", cafe)
	}
	want := []format.Posting{
		{DocDelta: 2, WordCount: 10, Surfaces: []string{"café"}, Runs: []format.Run{{Weight: 72, Flags: format.OriginHeading, Surface: 0, Positions: []uint32{2, 3}}}},
		{DocDelta: 5, WordCount: 12, Surfaces: []string{"cafe", "café"}, Runs: []format.Run{{Weight: 24, Flags: format.OriginBody, Surface: 1, Positions: []uint32{3}}, {Weight: 24, Flags: format.OriginAttribute | format.KindCompound | format.FlagVariant, Surface: 0, Positions: []uint32{4}}}},
	}
	if !reflect.DeepEqual(cafe.Body.Postings, want) {
		t.Fatalf("runs %+v, want %+v", cafe.Body.Postings, want)
	}
	if !reflect.DeepEqual(input, before) {
		t.Fatal("term assembly mutated input")
	}
	reordered := termsFixture()
	slices.Reverse(reordered)
	for i := range reordered {
		slices.Reverse(reordered[i].Analysis.Terms)
	}
	again, err := BuildTerms(context.Background(), "en", "body", reordered)
	if err != nil || !reflect.DeepEqual(result, again) {
		t.Fatal("input order changed output", err)
	}
	for i, object := range result.Objects {
		if i > 0 && result.Objects[i-1].Descriptor.Digest >= object.Descriptor.Digest {
			t.Fatal("objects not unique and digest ordered")
		}
	}
}

func largeTerms(count int) []FieldDocument {
	docs := make([]FieldDocument, count)
	for i := range docs {
		docs[i] = FieldDocument{ID: uint32(i * 3), Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 2, Terms: []analysis.Term{{Key: "w:common", Surface: "common", Weight: 24, Kind: analysis.KindWord, Origin: "body"}}}}
	}
	return docs
}
func TestBuildTermsChunked(t *testing.T) {
	documents := largeTerms(2000)
	result, err := BuildTerms(context.Background(), "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	terms := readTerms(t, result)
	if len(terms) != 1 || !terms[0].Body.Chunked || terms[0].DF != 2000 || len(terms[0].Body.Postings) != 0 {
		t.Fatal("large postings were not chunked")
	}
	term := terms[0]
	collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: term.Key}}
	fetch := fetchObjects(result)
	if err := tree.Verify(context.Background(), fetch, collection, term.Body.Root); err != nil {
		t.Fatal(err)
	}
	count := 0
	if err := tree.Walk(context.Background(), fetch, collection, term.Body.Root, nil, func(item tree.Item) (bool, error) {
		value, err := collection.Value(item)
		if err != nil {
			return false, err
		}
		row := value.(format.Posting)
		if row.DocDelta != uint32(count*3) || row.WordCount != 2 {
			return false, fmt.Errorf("wrong absolute posting at %d", count)
		}
		count++
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if count != len(documents) {
		t.Fatal("incomplete postings closure")
	}
	checkTermOracle(t, documents, result)
	if !reflect.DeepEqual(documents, largeTerms(2000)) {
		t.Fatal("chunking mutated input")
	}
}

func TestBuildTermsSurfaceLocality(t *testing.T) {
	documents := largeTerms(10000)
	before, err := BuildTerms(context.Background(), "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	documents[0].Analysis.Terms = append(documents[0].Analysis.Terms, analysis.Term{Key: "w:common", Surface: "aaa", Position: 1, Weight: 24, Origin: "body", Kind: analysis.KindWord})
	after, err := BuildTerms(context.Background(), "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	old := make(map[format.Digest]tree.Object)
	for _, object := range before.Objects {
		if object.Descriptor.Kind == format.KindPostingChunk {
			old[object.Descriptor.Digest] = object
		}
	}
	reused := 0
	for _, object := range after.Objects {
		if previous, ok := old[object.Descriptor.Digest]; ok {
			if !bytes.Equal(previous.Stored, object.Stored) {
				t.Fatal("same digest has different stored bytes")
			}
			reused++
		}
	}
	t.Logf("posting chunks: before=%d reused=%d", len(old), reused)
	if len(old) < 3 || reused < len(old)/2 {
		t.Fatalf("a surface in one document rewrote distant postings: %d/%d chunks reused", reused, len(old))
	}
	checkTermOracle(t, documents, after)

	oldTerm, newTerm := readTerms(t, before)[0], readTerms(t, after)[0]
	collection := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body", Key: "w:common"}}
	row, err := collection.Item(format.Posting{DocDelta: 0, WordCount: 2, Surfaces: []string{"aaa", "common"}, Runs: []format.Run{
		{Weight: 24, Surface: 0, Positions: []uint32{1}},
		{Weight: 24, Surface: 1, Positions: []uint32{0}},
	}})
	if err != nil {
		t.Fatal(err)
	}
	reads := make(map[format.Digest]bool)
	fetch := fetchObjects(before)
	counting := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if d.Kind == format.KindPostingChunk {
			reads[d.Digest] = true
		}
		return fetch(ctx, d)
	}
	edited, err := tree.Edit(context.Background(), counting, collection, oldTerm.Body.Root, []tree.Mutation{{Key: format.IDKey(0), Item: &row}})
	if err != nil {
		t.Fatal(err)
	}
	editedWire, err := format.PayloadCBOR(format.Node(edited.Root))
	if err != nil {
		t.Fatal(err)
	}
	fullWire, err := format.PayloadCBOR(format.Node(newTerm.Body.Root))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(editedWire, fullWire) {
		t.Fatalf("one-row edit differs from full rebuild: edited=%+v rebuilt=%+v", edited.Root, newTerm.Body.Root)
	}
	t.Logf("one-row edit: reads=%d/%d posting chunks, emitted=%d objects", len(reads), len(old), len(edited.Objects))
	if len(reads) >= len(old)/2 {
		t.Fatal("one-row edit fetched distant posting chunks")
	}
	union := tree.Result{Objects: append(slices.Clone(before.Objects), edited.Objects...)}
	if err := tree.Verify(context.Background(), fetchObjects(union), collection, edited.Root); err != nil {
		t.Fatal(err)
	}
}

func TestBuildTermsInlineBoundary(t *testing.T) {
	documents := largeTerms(215)
	for i := range 7 {
		documents[i].Analysis.WordCount = 24
	}
	result, err := BuildTerms(context.Background(), "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	terms := readTerms(t, result)
	if len(terms) != 1 || terms[0].Body.Chunked {
		t.Fatal("exact-limit postings were not inline")
	}
	raw, err := terms[0].Body.MarshalCBOR()
	if err != nil || len(raw) != 4096 {
		t.Fatal("boundary fixture is not exactly 4 KiB", len(raw), err)
	}
	documents[7].Analysis.WordCount = 24
	result, err = BuildTerms(context.Background(), "en", "body", documents)
	if err != nil {
		t.Fatal(err)
	}
	terms = readTerms(t, result)
	if len(terms) != 1 || !terms[0].Body.Chunked {
		t.Fatal("one-byte-over-limit postings were inline")
	}
}

func TestBuildTermsNativeAnalyses(t *testing.T) {
	for _, language := range []string{"en", "pt"} {
		for _, field := range []string{"body", "title", "meta:genre"} {
			extraction, err := analysis.ExtractText("Café cafés co-operar 👩‍💻", language, 24)
			if err != nil {
				t.Fatal(err)
			}
			analysed := analysis.AnalyseDocument(extraction)
			result, err := BuildTerms(context.Background(), analysed.Profile, field, []FieldDocument{{ID: ^uint32(0), Analysis: analysed}})
			if err != nil {
				t.Fatal(language, field, err)
			}
			collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: analysed.Profile, Field: field}}
			if err := tree.Verify(context.Background(), fetchObjects(result), collection, result.Root); err != nil {
				t.Fatal(language, field, err)
			}
		}
	}
}

func TestBuildTermsConcurrent(t *testing.T) {
	input := termsFixture()
	expected, err := BuildTerms(context.Background(), "en", "body", input)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 8)
	for range 8 {
		go func() {
			for range 10 {
				got, err := BuildTerms(context.Background(), "en", "body", input)
				if err != nil || !reflect.DeepEqual(expected, got) {
					results <- fmt.Errorf("concurrent assembly changed output: %v", err)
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
	if !reflect.DeepEqual(input, termsFixture()) {
		t.Fatal("concurrent assembly mutated input")
	}
}

func TestBuildTermsInvalidAndEmpty(t *testing.T) {
	result, err := BuildTerms(context.Background(), "en", "body", nil)
	if err != nil || result.Root.Role != format.RoleTerms || len(result.Root.Entries) != 0 || len(result.Objects) != 0 {
		t.Fatal("bad empty field", err)
	}
	cases := map[string]func([]FieldDocument) []FieldDocument{
		"duplicate-id": func(d []FieldDocument) []FieldDocument { return append(d, d[0]) },
		"version":      func(d []FieldDocument) []FieldDocument { d[0].Analysis.Version = "other"; return d },
		"profile":      func(d []FieldDocument) []FieldDocument { d[0].Analysis.Profile = "pt"; return d },
		"position": func(d []FieldDocument) []FieldDocument {
			d[0].Analysis.Terms[0].Position = d[0].Analysis.WordCount
			return d
		},
		"origin":  func(d []FieldDocument) []FieldDocument { d[0].Analysis.Terms[0].Origin = "other"; return d },
		"kind":    func(d []FieldDocument) []FieldDocument { d[0].Analysis.Terms[0].Kind = "other"; return d },
		"key":     func(d []FieldDocument) []FieldDocument { d[0].Analysis.Terms[0].Key = ""; return d },
		"surface": func(d []FieldDocument) []FieldDocument { d[0].Analysis.Terms[0].Surface = ""; return d },
		"utf8": func(d []FieldDocument) []FieldDocument {
			d[0].Analysis.Terms[0].Surface = string([]byte{0xff})
			return d
		},
	}
	for name, change := range cases {
		t.Run(name, func(t *testing.T) {
			result, err := BuildTerms(context.Background(), "en", "body", change(termsFixture()))
			if format.CodeOf(err) == "" || len(result.Objects) != 0 || len(result.Root.Entries) != 0 {
				t.Fatal("bad analysis accepted or partial result returned", err)
			}
		})
	}
	for _, names := range [][2]string{{"", "body"}, {"en", ""}, {"en", string([]byte{0xff})}} {
		if _, err := BuildTerms(context.Background(), names[0], names[1], nil); format.CodeOf(err) == "" {
			t.Fatal("bad context accepted", err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result, err := BuildTerms(ctx, "en", "body", termsFixture()); !errors.Is(err, context.Canceled) || len(result.Objects) != 0 {
		t.Fatal("cancelled assembly returned results", err)
	}
}
