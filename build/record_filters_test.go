package build

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"testing"
)

func TestRecordFiltersNative(t *testing.T) {
	ctx := context.Background()
	s := state.RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return files[d.Path()], nil }
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	up := func(k, tag, number string) *Upsert {
		ex, e := analysis.ExtractHTML(k, []byte("<html lang=en><body>heron</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		ex.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {tag}}, Sorts: map[string]analysis.SortValue{"date": {Type: analysis.SortNumber, Value: number}}}
		return &Upsert{SourceKey: k, URL: "/" + k, Title: "Title", Extraction: ex}
	}
	first, err := PrepareRecordFilters(ctx, s, parent, []Change{{Upsert: up("a", "river", "2")}, {Upsert: up("b", "river", "1")}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range first.Files {
		files[p] = b
	}
	parent, _, err = s.CommitDelta(ctx, first.Delta)
	if err != nil {
		t.Fatal(err)
	}
	var fields []format.FieldRoot
	for _, field := range []string{"body", "title"} {
		b, _, e := s.Get(ctx, parent.Root(), fieldStatsKey("en", field))
		if e != nil {
			t.Fatal(e)
		}
		var stats RecordFieldStats
		_ = json.Unmarshal(b, &stats)
		b, _, e = s.Get(ctx, parent.Root(), lexicalRecordKey("en", field))
		if e != nil {
			t.Fatal(e)
		}
		var lexical format.Descriptor
		_ = json.Unmarshal(b, &lexical)
		fields = append(fields, format.FieldRoot{Name: field, Documents: stats.Documents, TotalWords: stats.TotalWords, Postings: lexical, QueryStats: stats.Directory})
	}
	get := func(key string, out any) {
		b, _, e := s.Get(ctx, parent.Root(), key)
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, out); e != nil {
			t.Fatal(e)
		}
	}
	var cols RecordResultColumns
	get(resultColumnsKey("en"), &cols)
	var filters format.Descriptor
	get(filterRootKey("en"), &filters)
	var sorts RecordSortRoot
	get(sortRootKey("en", "date"), &sorts)
	m := format.Manifest{Schema: format.FieldManifestSchema, Format: format.Version{Major: format.Major}, Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: "filters", Revision: 1, Sorts: map[string]string{"date": format.SortNumber}, Languages: []format.LanguageRoot{{Profile: "en", Documents: 2, TotalWords: 2, Fields: fields, QueryStats: &fields[0].QueryStats, QueryValues: &cols.Values, FragmentRefs: &cols.References, Filters: &filters, SortValues: map[string]format.Descriptor{"date": sorts.Directory}}}}
	if err = m.Validate(); err != nil {
		t.Fatal(err)
	}
	bytes, err := format.EncodeJSON(m)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(bytes)
	digest := hex.EncodeToString(sum[:])
	path := format.ManifestPath(digest)
	files[path] = bytes
	head, _ := format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: path, Digest: digest, Size: uint32(len(bytes))}})
	files["head.json"] = head
	engine, err := search.OpenWith(ctx, &search.MapFetcher{Files: files}, search.Options{CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	result, err := engine.Query(ctx, search.Request{Profile: "en", Filters: []search.Filter{{Field: "tag", Any: []string{"river"}}}, Sort: &search.Sort{Field: "date"}})
	if err != nil || len(result.Results) != 2 || result.Results[0].DocID != 1 {
		t.Fatalf("native sorted filter %+v %v", result, err)
	}
	counts, err := engine.FilterValues(ctx, "en")
	if err != nil || counts["tag"]["river"] != 2 {
		t.Fatalf("facets %v %v", counts, err)
	}
	if _, err = search.Verify(ctx, &search.MapFetcher{Files: files}); err != nil {
		t.Fatal(err)
	}
	edited, err := PrepareRecordFilters(ctx, s, parent, []Change{{Upsert: up("a", "lake", "2")}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for p, b := range edited.Files {
		files[p] = b
	}
	next, _, err := s.CommitDelta(ctx, edited.Delta)
	if err != nil {
		t.Fatal(err)
	}
	removed, err := PrepareRecordFilters(ctx, s, next, []Change{{Remove: "a"}, {Remove: "b"}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Get(ctx, removed.Delta.Root(), filterRootKey("en")); err == nil {
		t.Fatal("empty filter root retained")
	}
	no, err := PrepareRecordFilters(ctx, s, next, []Change{{Upsert: up("a", "lake", "2")}}, nil, opt, source)
	if err != nil || no.Delta.Root() != next.Root() || len(no.Files) != 0 {
		t.Fatal("noop changed filters")
	}
}
