package build

import (
	"context"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/state"
)

func TestFieldIncrementalReusesUntouchedProfile(t *testing.T) {
	ctx := context.Background()
	sink := MemorySink{}
	change := func(key, language, body string) Change {
		e, err := analysis.ExtractHTML(key, []byte(`<html lang="`+language+`"><body>`+body+`</body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		return Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: "title", Extraction: e}}
	}
	p, err := Prepare(ctx, state.New("field-incremental", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), []Change{change("a", "en", "heron"), change("b", "pt", "garça")}, sink, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	before := p.Candidate.Clone()
	next, err := Prepare(ctx, p.Candidate, []Change{change("a", "en", "heron marsh")}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(next.Candidate.FieldTrees.Roots["pt"], p.Candidate.FieldTrees.Roots["pt"]) || !reflect.DeepEqual(before, p.Candidate) {
		t.Fatal("untouched roots/parent changed")
	}
	if next.Counters.FieldDocumentsAnalysed != 1 || next.Counters.FieldProfilesRebuilt != 1 {
		t.Fatalf("A-SC029-043 incremental fields analysed%d profiles%d;want1/1", next.Counters.FieldDocumentsAnalysed, next.Counters.FieldProfilesRebuilt)
	}
	if next.Counters.LegacyPostingsProfilesRebuilt != 0 {
		t.Fatalf("A-SC029-045 v5 update rebuilt %d unused legacy posting profiles", next.Counters.LegacyPostingsProfilesRebuilt)
	}
	if _, err := CheckWithColumns(next.Candidate); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name           string
		changes        []Change
		options        []Option
		docs, profiles int
		remaining      int
	}{
		{"language-move", []Change{change("a", "pt", "garça rio")}, nil, 1, 1, 1},
		{"removal", []Change{{Remove: "a"}}, nil, 0, 0, 1},
		{"selection", nil, []Option{WithSearchableFields([]string{"description"})}, 2, 2, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			result, err := Prepare(ctx, p.Candidate, tc.changes, sink, tc.options...)
			if err != nil {
				t.Fatal(err)
			}
			if result.Counters.FieldDocumentsAnalysed != tc.docs || result.Counters.FieldProfilesRebuilt != tc.profiles || len(result.Candidate.FieldTrees.Roots) != tc.remaining {
				t.Fatalf("%s counters/roots: %+v", tc.name, result.Counters)
			}
			if _, err := CheckWithColumns(result.Candidate); err != nil {
				t.Fatal(err)
			}
		})
	}
	legacy := p.Candidate.Clone()
	legacy.FieldTrees.ProfileObjects = nil
	result, err := Prepare(ctx, legacy, []Change{change("a", "en", "heron marsh")}, sink)
	if err != nil || result.Counters.FieldDocumentsAnalysed != 2 || result.Counters.FieldProfilesRebuilt != 2 {
		t.Fatalf("inventory fallback: %v", err)
	}
	if _, err := CheckWithColumns(result.Candidate); err != nil {
		t.Fatal(err)
	}
	bad := next.Candidate.Clone()
	for path := range bad.FieldTrees.ProfileObjects["pt"] {
		delete(bad.FieldTrees.ProfileObjects["pt"], path)
		break
	}
	if _, err := CheckWithColumns(bad); err == nil {
		t.Fatal("corrupt profile closure accepted")
	}
}

func TestFieldSingleProfileChangedDocumentAnalysis(t *testing.T) {
	ctx := context.Background()
	sink := MemorySink{}
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	changes := []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Title: "heron", Extraction: e}}, {Upsert: &Upsert{SourceKey: "b", URL: "/b", Title: "heron", Extraction: e}}}
	p, err := Prepare(ctx, state.New("same-profile", state.Options{}), changes, sink, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	before := p.Candidate.Clone()
	updated := *changes[0].Upsert
	updated.Title = "heron title"
	next, err := Prepare(ctx, p.Candidate, []Change{{Upsert: &updated}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if next.Counters.FieldTreesRebuilt != 1 {
		t.Fatalf("A-SC029-047 title-only edit encoded %d field trees; want 1", next.Counters.FieldTreesRebuilt)
	}
	if next.Counters.FieldValidationDocumentsAnalysed != len(before.Docs) {
		t.Fatalf("validation analysis not counted: %+v", next.Counters)
	}
	if next.Counters.FieldDocumentsAnalysed != 1 {
		t.Fatalf("A-SC029-046 shared profile analysed %d documents; want 1", next.Counters.FieldDocumentsAnalysed)
	}
	if !reflect.DeepEqual(before, p.Candidate) {
		t.Fatal("parent mutated")
	}
	if _, err := CheckWithColumns(next.Candidate); err != nil {
		t.Fatal(err)
	}
	body := next.Candidate.FieldTrees.Roots["en"][0]
	if body != before.FieldTrees.Roots["en"][0] {
		t.Fatal("unchanged body root changed")
	}
	corrupt := next.Candidate.Clone()
	for path := range corrupt.FieldTrees.FieldObjects["en"]["body"] {
		delete(corrupt.FieldTrees.FieldObjects["en"]["body"], path)
		break
	}
	if _, err := CheckWithColumns(corrupt); err == nil {
		t.Fatal("corrupt field-sized closure accepted")
	}
	updated.Extraction, _ = analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron river</body></html>`))
	bodyEdit, err := Prepare(ctx, next.Candidate, []Change{{Upsert: &updated}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if bodyEdit.Counters.FieldTreesRebuilt != 1 || bodyEdit.Candidate.FieldTrees.Roots["en"][1] != next.Candidate.FieldTrees.Roots["en"][1] {
		t.Fatalf("body edit rebuilt title: %+v", bodyEdit.Counters)
	}
	if _, err := CheckWithColumns(bodyEdit.Candidate); err != nil {
		t.Fatal(err)
	}
}

func TestFieldAnalysisInventoryMigrationAndIntegrity(t *testing.T) {
	ctx := context.Background()
	sink := MemorySink{}
	e, _ := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron</body></html>`))
	p, err := Prepare(ctx, state.New("inventory-migration", state.Options{}), []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Title: "heron", Extraction: e}}}, sink, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	for _, missing := range []string{"documents", "profiles", "fields"} {
		t.Run(missing, func(t *testing.T) {
			old := p.Candidate.Clone()
			if missing == "documents" {
				old.FieldTrees.Documents = nil
			} else if missing == "profiles" {
				old.FieldTrees.ProfileObjects = nil
			} else {
				old.FieldTrees.FieldObjects = nil
			}
			before := old.Clone()
			result, err := Prepare(ctx, old, nil, sink)
			if err != nil {
				t.Fatal(err)
			}
			wantAnalysed := 1
			if missing == "fields" {
				wantAnalysed = 0
			}
			if result.Unchanged || result.Counters.FieldDocumentsAnalysed != wantAnalysed || result.Candidate.FieldTrees.Documents == nil || result.Candidate.FieldTrees.ProfileObjects == nil || result.Candidate.FieldTrees.FieldObjects == nil {
				t.Fatalf("no-op migration not repaired: %+v", result.Counters)
			}
			if !reflect.DeepEqual(old, before) {
				t.Fatal("migration mutated parent")
			}
			if _, err := CheckWithColumns(result.Candidate); err != nil {
				t.Fatal(err)
			}
			retry, err := Prepare(ctx, result.Candidate, nil, sink)
			if err != nil || !retry.Unchanged {
				t.Fatalf("repaired no-op: %v", err)
			}
		})
	}
	bad := p.Candidate.Clone()
	for id, record := range bad.FieldTrees.Documents {
		record.Fields[0].Analysis.WordCount++
		bad.FieldTrees.Documents[id] = record
		break
	}
	if _, err := CheckWithColumns(bad); err == nil {
		t.Fatal("altered cached field analysis accepted")
	}
	if _, err := Prepare(ctx, bad, nil, sink); err == nil {
		t.Fatal("altered parent used")
	}
	optionParent := p.Candidate.Clone()
	optionParent.Options.LeafBytes++
	// Private construction exercise: changed partition options must not force textual analysis.
	_, _, analysed, rebuilt, err := prepareIncrementalFields(optionParent, p.Candidate, nil, map[string]bool{}, false, optionParent.FieldTrees.Documents, nil, nil, nil, nil, nil)
	if err != nil || analysed != 0 || rebuilt != 1 {
		t.Fatalf("partition-option derivation: %d/%d %v", analysed, rebuilt, err)
	}
}

func TestFieldStatsChangedBucketRouting(t *testing.T) {
	ctx := context.Background()
	sink := MemorySink{}
	e, _ := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron</body></html>`))
	changes := []Change{{Upsert: &Upsert{SourceKey: "a", URL: "/a", Title: "heron", Extraction: e}}, {Upsert: &Upsert{SourceKey: "b", URL: "/b", Title: "heron", Extraction: e}}, {Upsert: &Upsert{SourceKey: "c", URL: "/c", Title: "heron", Extraction: e}}}
	p, err := Prepare(ctx, state.New("stats-routing", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), changes, sink, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	before := p.Candidate.Clone()
	u := *changes[1].Upsert
	u.Title = "heron marsh"
	next, err := Prepare(ctx, p.Candidate, []Change{{Upsert: &u}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if next.Counters.FieldStatsBucketsEncoded != 1 {
		t.Fatalf("A-SC029-048 stats emitted %d buckets;want1", next.Counters.FieldStatsBucketsEncoded)
	}
	for _, id := range []uint32{0, 2} {
		if next.Candidate.FieldTrees.StatsBuckets["en"]["title"][id] != before.FieldTrees.StatsBuckets["en"]["title"][id] {
			t.Fatal("untouched bucket changed")
		}
	}
	if !reflect.DeepEqual(before, p.Candidate) {
		t.Fatal("parent mutated")
	}
	if _, err := CheckWithColumns(next.Candidate); err != nil {
		t.Fatal(err)
	}
	corrupt := next.Candidate.Clone()
	delete(corrupt.FieldTrees.StatsBuckets["en"]["title"], 0)
	if _, err := CheckWithColumns(corrupt); err == nil {
		t.Fatal("incomplete bucket checkpoint accepted")
	}
	old := next.Candidate.Clone()
	old.FieldTrees.StatsBuckets = nil
	migration, err := Prepare(ctx, old, nil, sink)
	if err != nil {
		t.Fatal(err)
	}
	if migration.Unchanged || migration.Counters.FieldStatsBucketsEncoded != 6 || migration.Counters.FieldDocumentsAnalysed != 0 {
		t.Fatalf("bucket migration: %+v", migration.Counters)
	}
	if _, err := CheckWithColumns(migration.Candidate); err != nil {
		t.Fatal(err)
	}
}

func TestFieldMembershipComparison(t *testing.T) {
	current := map[uint32]state.FieldDocumentAnalysis{}
	previous := map[uint32]state.FieldDocumentAnalysis{}
	for i := uint32(0); i < 1000; i++ {
		r := state.FieldDocumentAnalysis{Fingerprint: "old", Fields: []state.FieldAnalysis{{Name: "body", Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 1, Terms: []analysis.Term{{Key: "heron", Surface: "heron", Position: 0, Weight: 24, Origin: "body", Kind: analysis.KindWord}}}}}}
		current[i] = r
		previous[i] = r
	}
	if !sameFieldDocuments(current, previous, "en", "body") {
		t.Fatal("equal membership differs")
	}
	allocs := testing.AllocsPerRun(10, func() {
		if !sameFieldDocuments(current, previous, "en", "body") {
			panic("membership differs")
		}
	})
	if allocs != 0 {
		t.Fatalf("A-SC029-058 membership allocations%g;want0", allocs)
	}
	r := previous[1]
	r.Fingerprint = "other-field"
	previous[1] = r
	if !sameFieldDocuments(current, previous, "en", "body") {
		t.Fatal("unrelated fingerprint prevents reuse")
	}
	delete(previous, 1)
	if sameFieldDocuments(current, previous, "en", "body") || sameFieldDocuments(previous, current, "en", "body") {
		t.Fatal("changed membership reused")
	}
	previous[1] = r
	r.Fields = append([]state.FieldAnalysis(nil), r.Fields...)
	r.Fields[0].Analysis.Profile = "pt"
	previous[1] = r
	if sameFieldDocuments(current, previous, "en", "body") {
		t.Fatal("profile move reused")
	}
	r.Fields[0].Analysis.Profile = "en"
	for _, mutate := range []func(*analysis.Analysis){
		func(a *analysis.Analysis) { a.Version = "changed" },
		func(a *analysis.Analysis) { a.WordCount++ },
		func(a *analysis.Analysis) { a.Terms[0].Position++ },
		func(a *analysis.Analysis) { a.Terms[0].Weight++ },
		func(a *analysis.Analysis) { a.Terms[0].Surface = "changed" },
		func(a *analysis.Analysis) { a.Terms[0].Variant = true },
	} {
		copy := r
		copy.Fields = append([]state.FieldAnalysis(nil), r.Fields...)
		copy.Fields[0].Analysis.Terms = append([]analysis.Term(nil), r.Fields[0].Analysis.Terms...)
		mutate(&copy.Fields[0].Analysis)
		previous[1] = copy
		if sameFieldDocuments(current, previous, "en", "body") {
			t.Fatal("changed analysis reused")
		}
	}
}

func TestFieldReuseSkipsPostingConstruction(t *testing.T) {
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	u := Upsert{SourceKey: "a", URL: "/a", Title: "old title", Extraction: e}
	sink := MemorySink{}
	p, err := Prepare(context.Background(), state.New("posting-routing", state.Options{}), []Change{{Upsert: &u}}, sink, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	before := p.Candidate.Clone()
	u.Title = "new title"
	next, err := Prepare(context.Background(), p.Candidate, []Change{{Upsert: &u}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if next.Counters.FieldPostingsConstructed != 1 {
		t.Fatalf("A-SC029-057 postings constructed%d;want1", next.Counters.FieldPostingsConstructed)
	}
	if !reflect.DeepEqual(before, p.Candidate) {
		t.Fatal("parent changed")
	}
	if _, err := CheckWithColumns(next.Candidate); err != nil {
		t.Fatal(err)
	}
}

func BenchmarkFieldSingleProfileUpdate1k(b *testing.B) {
	ctx := context.Background()
	sink := MemorySink{}
	extraction, err := analysis.ExtractHTML("fixture", []byte(`<html lang="en"><body>heron marsh</body></html>`))
	if err != nil {
		b.Fatal(err)
	}
	changes := make([]Change, 1000)
	for i := range changes {
		key := fmt.Sprintf("doc-%04d", i)
		changes[i] = Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: "heron title", Extraction: extraction}}
	}
	p, err := Prepare(ctx, state.New("field-update-cost", state.Options{}), changes, sink, WithSearchableFields(nil))
	if err != nil {
		b.Fatal(err)
	}
	updated := changes[0]
	copy := *updated.Upsert
	copy.Title = "new heron title"
	updated.Upsert = &copy
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		plan, err := Prepare(ctx, p.Candidate, []Change{updated}, sink)
		if err != nil || plan.Unchanged {
			b.Fatalf("update: %v", err)
		}
	}
}

func TestPublicFieldHotBlockReuse(t *testing.T) {
	ctx := context.Background()
	sink := MemorySink{}
	var changes []Change
	for i := 0; i < 3; i++ {
		key := fmt.Sprintf("doc%d", i)
		e, _ := analysis.ExtractHTML(key, []byte(`<html lang="en"><body>heron marsh</body></html>`))
		changes = append(changes, Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: "title", Extraction: e}})
	}
	p, err := Prepare(ctx, state.New("field-hot-reuse", state.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}), changes, sink, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	before := p.Candidate.Clone()
	u := *changes[1].Upsert
	u.Extraction, _ = analysis.ExtractHTML(u.SourceKey, []byte(`<html lang="en"><body>marsh heron</body></html>`))
	next, err := Prepare(ctx, p.Candidate, []Change{{Upsert: &u}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, p.Candidate) {
		t.Fatal("parent mutated")
	}
	if next.Counters.FieldPostingBlocksEncoded != 2 {
		t.Fatalf("A-SC029-050 encoded %d hot blocks;want2", next.Counters.FieldPostingBlocksEncoded)
	}
	if _, err := CheckWithColumns(next.Candidate); err != nil {
		t.Fatal(err)
	}
	for key, blocks := range next.Candidate.FieldTrees.HotBlocks["en"]["body"] {
		for _, i := range []int{0, 2} {
			if blocks[i].Descriptor != before.FieldTrees.HotBlocks["en"]["body"][key][i].Descriptor {
				t.Fatal("unrelated block changed")
			}
		}
	}
	corrupt := next.Candidate.Clone()
	for key, blocks := range corrupt.FieldTrees.HotBlocks["en"]["body"] {
		blocks[0].Stored[0] ^= 1
		corrupt.FieldTrees.HotBlocks["en"]["body"][key] = blocks
		break
	}
	if _, err := CheckWithColumns(corrupt); err == nil {
		t.Fatal("corrupt hot checkpoint accepted")
	}
	old := next.Candidate.Clone()
	old.FieldTrees.HotBlocks = nil
	migration, err := Prepare(ctx, old, nil, sink)
	if err != nil {
		t.Fatal(err)
	}
	if migration.Unchanged || migration.Counters.FieldDocumentsAnalysed != 0 || migration.Counters.FieldPostingBlocksEncoded != 9 {
		t.Fatalf("hot inventory migration: %+v", migration.Counters)
	}
	if _, err := CheckWithColumns(migration.Candidate); err != nil {
		t.Fatal(err)
	}
	u.Extraction, _ = analysis.ExtractHTML(u.SourceKey, []byte(`<html lang="en"><body>heron</body></html>`))
	removed, err := Prepare(ctx, next.Candidate, []Change{{Upsert: &u}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := CheckWithColumns(removed.Candidate); err != nil {
		t.Fatal(err)
	}
}

func TestPublicFieldLexicalReuse(t *testing.T) {
	ctx := context.Background()
	sink := MemorySink{}
	e, _ := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>albatross barracuda crocodile dinosaur</body></html>`))
	u := Upsert{SourceKey: "a", URL: "/a", Title: "title", Extraction: e}
	p, err := Prepare(ctx, state.New("lexical-reuse", state.Options{LeafBytes: 70, DocsPerLeaf: 1, Fanout: 2}), []Change{{Upsert: &u}}, sink, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	before := p.Candidate.Clone()
	u.Extraction, _ = analysis.ExtractHTML("a", []byte(`<html lang="en"><body>barracuda albatross crocodile dinosaur</body></html>`))
	next, err := Prepare(ctx, p.Candidate, []Change{{Upsert: &u}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	if len(before.FieldTrees.LexicalLeaves["en"]["body"]) != 2 {
		t.Fatalf("expected2lexicalleaves got%d hot%d", len(before.FieldTrees.LexicalLeaves["en"]["body"]), len(before.FieldTrees.HotBlocks["en"]["body"]))
	}
	if next.Counters.FieldLexicalLeavesEncoded != 1 {
		t.Fatalf("A-SC029-051 emitted %d leaves;want1", next.Counters.FieldLexicalLeavesEncoded)
	}
	if !reflect.DeepEqual(before, p.Candidate) {
		t.Fatal("parent mutated")
	}
	if _, err := CheckWithColumns(next.Candidate); err != nil {
		t.Fatal(err)
	}
	if next.Candidate.FieldTrees.LexicalLeaves["en"]["body"][1].Entry != before.FieldTrees.LexicalLeaves["en"]["body"][1].Entry {
		t.Fatal("unchanged lexical range changed")
	}
	old := next.Candidate.Clone()
	old.FieldTrees.LexicalLeaves = nil
	migration, err := Prepare(ctx, old, nil, sink)
	if err != nil {
		t.Fatal(err)
	}
	if migration.Unchanged || migration.Counters.FieldDocumentsAnalysed != 0 || migration.Counters.FieldLexicalLeavesEncoded != 3 {
		t.Fatalf("migration: %+v", migration.Counters)
	}
	corrupt := next.Candidate.Clone()
	corrupt.FieldTrees.LexicalLeaves["en"]["body"][0].Stored[0] ^= 1
	if _, err := CheckWithColumns(corrupt); err == nil {
		t.Fatal("corrupt lexical inventory accepted")
	}
}

func BenchmarkFieldStateClone1k(b *testing.B) {
	ctx := context.Background()
	sink := MemorySink{}
	e, _ := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
	var changes []Change
	for i := 0; i < 1000; i++ {
		key := fmt.Sprintf("doc%04d", i)
		changes = append(changes, Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: "heron title", Extraction: e}})
	}
	p, err := Prepare(ctx, state.New("clone-cost", state.Options{}), changes, sink, WithSearchableFields(nil))
	if err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		clone := p.Candidate.Clone()
		if len(clone.Docs) != 1000 {
			b.Fatal("lost docs")
		}
	}
}

func TestFieldStateCloneAllocationAndOwnership(t *testing.T) {
	ctx := context.Background()
	sink := MemorySink{}
	e, _ := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
	var changes []Change
	for i := 0; i < 1000; i++ {
		key := fmt.Sprintf("doc%04d", i)
		changes = append(changes, Change{Upsert: &Upsert{SourceKey: key, URL: "/" + key, Title: "heron title", Extraction: e}})
	}
	p, err := Prepare(ctx, state.New("clone-allocation", state.Options{}), changes, sink, WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			clone := p.Candidate.Clone()
			if len(clone.Docs) != 1000 {
				b.Fatal("clone documents")
			}
		}
	})
	if result.AllocedBytesPerOp() > 8<<20 {
		t.Fatalf("A-SC029-052 clone allocated %d bytes;want<=8MiB", result.AllocedBytesPerOp())
	}
	before := p.Candidate.Clone()
	clone := p.Candidate.Clone()
	for _, doc := range clone.Docs {
		doc.Analysis.Terms[0].Key = "altered"
		doc.Extraction.Tokens[0].Text = "altered"
		break
	}
	for id, record := range clone.FieldTrees.Documents {
		record.Fields[0].Analysis.Terms[0].Key = "altered"
		clone.FieldTrees.Documents[id] = record
		break
	}
	if !reflect.DeepEqual(before, p.Candidate) {
		t.Fatal("clone aliases parent")
	}
}
