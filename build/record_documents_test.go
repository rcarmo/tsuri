package build

import (
	"context"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func TestRecordDocumentsAdapter(t *testing.T) {
	ctx := context.Background()
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	makeUpsert := func(key, title, html string) *Upsert {
		ex, e := analysis.ExtractHTML(key, []byte(html))
		if e != nil {
			t.Fatal(e)
		}
		return &Upsert{SourceKey: key, URL: "/" + key, Title: title, Extraction: ex}
	}
	a := makeUpsert("a", "Heron", "<html lang=en><body data-tsuri-meta=\"description:marsh\">Fishing heron</body></html>")
	b := makeUpsert("b", "Other", "<html lang=en><body>Fishing river</body></html>")
	delta, report, err := PrepareRecordDocuments(ctx, store, parent, []Change{{Upsert: a}, {Upsert: b}}, []string{"description"})
	if err != nil {
		t.Fatal(err)
	}
	if report.DocumentsAnalysed != 2 {
		t.Fatalf("analysed %+v", report)
	}
	first, _, err := store.CommitDelta(ctx, delta)
	if err != nil {
		t.Fatal(err)
	}
	route := state.RecordRoute{Profile: "en", Field: "body", Term: "fish"}
	docs, cost, err := LoadRecordRoute(ctx, store, first.Root(), route, []string{"description"})
	if err != nil || len(docs) != 2 || cost.DocumentsRead != 2 {
		t.Fatalf("routed %d %+v %v", len(docs), cost, err)
	}
	expected := make([]index.FieldDocument, 2)
	for i, u := range []*Upsert{a, b} {
		expected[i], err = index.AnalyseDocumentFields(index.Document{ID: uint32(i), Title: u.Title, Extraction: u.Extraction}, []string{"description"})
		if err != nil {
			t.Fatal(err)
		}
	}
	if !reflect.DeepEqual(docs, expected) {
		t.Fatal("stored analysis differs")
	}
	actualPostings, err := index.PostingsByField(docs)
	if err != nil {
		t.Fatal(err)
	}
	fullPostings, err := index.PostingsByField(expected)
	if err != nil || !reflect.DeepEqual(actualPostings, fullPostings) {
		t.Fatal("routed postings differ from full construction")
	}
	// Unknown terms do not load unrelated document payloads.
	absent, absentCost, err := LoadRecordRoute(ctx, store, first.Root(), state.RecordRoute{Profile: "en", Field: "body", Term: "absent"}, []string{"description"})
	if err != nil || len(absent) != 0 || absentCost.DocumentsRead != 0 {
		t.Fatalf("unrelated payloads %+v %v", absentCost, err)
	}
	noop, report, err := PrepareRecordDocuments(ctx, store, first, []Change{{Upsert: a}}, []string{"description"})
	if err != nil || noop.Root() != first.Root() || report.DocumentsAnalysed != 0 {
		t.Fatalf("noop %+v %v", report, err)
	}
	moved := makeUpsert("a", "Garça", "<html lang=pt><body>Pesca garça</body></html>")
	change, report, err := PrepareRecordDocuments(ctx, store, first, []Change{{Upsert: moved}}, []string{"description"})
	if err != nil || report.DocumentsAnalysed != 1 {
		t.Fatalf("move %+v %v", report, err)
	}
	second, _, err := store.CommitDelta(ctx, change)
	if err != nil {
		t.Fatal(err)
	}
	docs, _, err = LoadRecordRoute(ctx, store, second.Root(), route, []string{"description"})
	if err != nil || len(docs) != 1 || docs[0].ID != 1 {
		t.Fatalf("obsolete routes %v %v", docs, err)
	}
	title := state.RecordRoute{Profile: "pt", Field: "title", Term: ""}
	docs, _, err = LoadRecordRoute(ctx, store, second.Root(), title, []string{"description"})
	if err != nil || len(docs) != 1 || docs[0].ID != 0 {
		t.Fatalf("title route %v %v", docs, err)
	}
	if _, _, err = PrepareRecordDocuments(ctx, store, second, []Change{{Upsert: moved}}, nil); err == nil {
		t.Fatal("selection change silently reused")
	}
	if _, _, err = PrepareRecordDocuments(ctx, store, second, []Change{{Upsert: makeUpsert("new", "New", "<body>new</body>")}}, nil); err == nil {
		t.Fatal("new source bypassed corpus selection")
	}
	if _, _, err = PrepareRecordDocuments(ctx, store, second, []Change{{Remove: "a"}}, nil); err == nil {
		t.Fatal("removal bypassed corpus selection")
	}
	removal, report, err := PrepareRecordDocuments(ctx, store, second, []Change{{Remove: "a"}}, []string{"description"})
	if err != nil || report.DocumentsAnalysed != 0 {
		t.Fatalf("remove %+v %v", report, err)
	}
	third, _, err := store.CommitDelta(ctx, removal)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = store.DocumentByID(ctx, third.Root(), 0); err == nil {
		t.Fatal("removed ID still live")
	}
}
