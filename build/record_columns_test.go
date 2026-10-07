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

func TestRecordColumnsNative(t *testing.T) {
	ctx := context.Background()
	s := state.RecordStore{Dir: t.TempDir()}
	parent, err := s.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return files[d.Path()], nil }
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	up := func(lang, body string) *Upsert {
		ex, e := analysis.ExtractHTML("a", []byte("<html lang="+lang+"><body data-tsuri-meta=\"description:marsh\">"+body+"</body></html>"))
		if e != nil {
			t.Fatal(e)
		}
		return &Upsert{SourceKey: "a", URL: "/a", Title: "Heron", Extraction: ex}
	}
	first, err := PrepareRecordColumns(ctx, s, parent, []Change{{Upsert: up("en", "fishing river")}}, []string{"description"}, opt, source)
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
	// Assemble a manifest entirely from new-path roots (no legacy builder).
	var roots []format.FieldRoot
	for _, field := range []string{"body", "meta:description", "title"} {
		b, _, e := s.Get(ctx, parent.Root(), fieldStatsKey("en", field))
		if e != nil {
			t.Fatal(e)
		}
		var stats RecordFieldStats
		if e = json.Unmarshal(b, &stats); e != nil {
			t.Fatal(e)
		}
		var lexical format.Descriptor
		b, _, e = s.Get(ctx, parent.Root(), lexicalRecordKey("en", field))
		if e != nil {
			t.Fatal(e)
		}
		if e = json.Unmarshal(b, &lexical); e != nil {
			t.Fatal(e)
		}
		roots = append(roots, format.FieldRoot{Name: field, Documents: stats.Documents, TotalWords: stats.TotalWords, Postings: lexical, QueryStats: stats.Directory})
	}
	b, _, err := s.Get(ctx, parent.Root(), resultColumnsKey("en"))
	if err != nil {
		t.Fatal(err)
	}
	var cols RecordResultColumns
	if err = json.Unmarshal(b, &cols); err != nil {
		t.Fatal(err)
	}
	m := format.Manifest{Schema: format.FieldManifestSchema, Format: format.Version{Major: format.Major}, Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: "new-path", Revision: 1, Languages: []format.LanguageRoot{{Profile: "en", Documents: 1, TotalWords: 2, QueryStats: &roots[0].QueryStats, QueryValues: &cols.Values, FragmentRefs: &cols.References, Fields: roots}}}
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
	head, err := format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: path, Digest: digest, Size: uint32(len(bytes))}})
	if err != nil {
		t.Fatal(err)
	}
	files["head.json"] = head
	engine, err := search.OpenWith(ctx, &search.MapFetcher{Files: files}, search.Options{CacheBytes: -1})
	if err != nil {
		t.Fatal(err)
	}
	for _, q := range []string{"fishing", "heron", "marsh"} {
		results, e := engine.Search(ctx, q, "en")
		if e != nil || len(results) != 1 {
			t.Fatalf("%s %d %v", q, len(results), e)
		}
		resolved, fragment, e := engine.Data(ctx, results[0].Reference())
		if e != nil || resolved.URL != "/a" || fragment.Text != "fishing river" {
			t.Fatalf("display %+v %v", resolved, e)
		}
	}
	if _, err = search.Verify(ctx, &search.MapFetcher{Files: files}); err != nil {
		t.Fatalf("new-path closure %v", err)
	}
	no, err := PrepareRecordColumns(ctx, s, parent, []Change{{Upsert: up("en", "fishing river")}}, []string{"description"}, opt, source)
	if err != nil || no.Delta.Root() != parent.Root() || len(no.Files) != 0 {
		t.Fatal("noop changed columns")
	}
	moved, err := PrepareRecordColumns(ctx, s, parent, []Change{{Upsert: up("pt", "pesca lago")}}, []string{"description"}, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	if _, _, err = s.Get(ctx, moved.Delta.Root(), resultColumnsKey("en")); err == nil {
		t.Fatal("old profile columns retained")
	}
	if _, _, err = s.Get(ctx, moved.Delta.Root(), resultColumnsKey("pt")); err != nil {
		t.Fatal(err)
	}
}
