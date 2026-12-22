package search

import (
	"context"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

// Unlike the small structural fixtures, this exercises production inline/root
// limits, including a chunked membership that would fit the posting limit.
func TestProductionProfileLayout(t *testing.T) {
	oldInline, oldRoot := tree.InlineLimit, tree.TermsRootLimit
	tree.InlineLimit, tree.TermsRootLimit = tree.DefaultInlineLimit, tree.DefaultTermsRootLimit
	t.Cleanup(func() { tree.InlineLimit, tree.TermsRootLimit = oldInline, oldRoot })
	docs := make([]index.Document, 2000)
	for i := range docs {
		docs[i] = queryDocument(t, uint32(i*3), "red blue", "red", nil)
		docs[i].URL = fmt.Sprintf("/production/%d", i)
		docs[i].Extraction.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"common"}}}
	}
	f := queryFixtureFor(t, docs, nil)
	p := profileIndexOf(t, f, 0)
	if p.Terms.Level != 1 {
		t.Fatalf("terms need an internal object: %d", p.Terms.Level)
	}
	inline := false
	fetch := func(ctx context.Context, d format.Descriptor) ([]byte, error) { return f.f.files[d.Path()], nil }
	if err := tree.Walk(context.Background(), fetch, index.TermsCollection("en"), p.Terms, nil, func(item tree.Item) (bool, error) {
		value, err := index.TermsCollection("en").Value(item)
		if err != nil {
			return false, err
		}
		term := value.(format.Term)
		if term.Key == "red" && term.Field == 0 {
			inline = !term.Body.Chunked && len(term.Body.Postings) == len(docs)
		}
		return true, nil
	}); err != nil {
		t.Fatal(err)
	}
	if !inline {
		t.Fatal("production common posting was not inline")
	}
	out, err := f.e.Query(context.Background(), Request{Text: "red", Profile: "en", Page: &Page{Limit: 10}})
	if err != nil || out.Total != len(docs) {
		t.Fatalf("query total=%d error=%v", out.Total, err)
	}
	f.f.requests = nil
	if _, _, err := f.e.Data(context.Background(), out.Results[0].Reference()); err != nil {
		t.Fatal(err)
	}
	if len(f.f.requests) != 2 {
		t.Fatalf("data requests=%v (expected PageLeaf + Fragment)", f.f.requests)
	}
	if _, err := Verify(context.Background(), f.f); err != nil {
		t.Fatal(err)
	}
}
