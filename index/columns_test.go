package index_test

import (
	"context"
	"math"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
)

func columnDocument(t *testing.T, id uint32, url, lang, text string) index.Document {
	t.Helper()
	ex, err := analysis.ExtractHTML(url, []byte("<html lang=\""+lang+"\"><body><p>"+text+"</p></body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	return index.Document{ID: id, URL: url, Extraction: ex}
}

func columnBuild(t *testing.T, docs []index.Document, opt index.Options) *index.Output {
	t.Helper()
	out, err := index.Build(docs, opt)
	if err != nil {
		t.Fatal(err)
	}
	if out.Manifest.Schema != format.QueryManifestSchema || out.Manifest.Documents != (format.Descriptor{}) {
		t.Fatalf("legacy manifest: %+v", out.Manifest)
	}
	if len(out.Manifest.Sorts) != 0 {
		t.Fatal("unexpected sorts")
	}
	return out
}

func columnTree(t *testing.T, out *index.Output, root format.Descriptor) (map[string]format.Record, int) {
	t.Helper()
	records := map[string]format.Record{}
	maxDepth := 0
	var walk func(format.Descriptor, int)
	walk = func(d format.Descriptor, depth int) {
		t.Helper()
		data, ok := out.Files[d.Path()]
		if !ok {
			t.Fatalf("missing inventory %s", d.Path())
		}
		r, err := format.DecodeRecord(d, data)
		if err != nil {
			t.Fatal(err)
		}
		records[d.Path()] = r
		if dir, ok := r.(*format.Directory); ok {
			if depth > maxDepth {
				maxDepth = depth
			}
			for _, e := range dir.Entries {
				walk(e.Descriptor(), depth+1)
			}
		}
	}
	walk(root, 1)
	return records, maxDepth
}

func TestBuildColumnsSparseLazyAndComplete(t *testing.T) {
	docs := []index.Document{
		columnDocument(t, math.MaxUint32, "/high", "en", "Salmon river"),
		columnDocument(t, 0, "/zero", "en", "Salmon swim"),
		columnDocument(t, 12345, "/empty", "pt", ""),
	}
	out := columnBuild(t, docs, index.Options{Lineage: "columns", DocsPerLeaf: 1, Fanout: 2})
	rPaths := map[string]bool{}
	for _, l := range out.Manifest.Languages {
		if l.QueryValues == nil || l.FragmentRefs == nil || len(l.SortValues) != 0 {
			t.Fatalf("roots: %+v", l)
		}
		if l.Profile == "pt" && (l.Documents != 1 || l.Postings != (format.Descriptor{})) {
			t.Fatalf("termless profile: %+v", l)
		}
		qr, depth := columnTree(t, out, *l.QueryValues)
		if depth > 32 || (l.Profile == "en" && depth != 32) {
			t.Fatalf("directory depth %d", depth)
		}
		rr, _ := columnTree(t, out, *l.FragmentRefs)
		gotQ, gotR := map[uint32]bool{}, map[uint32]bool{}
		for _, r := range qr {
			if q, ok := r.(*format.QueryValues); ok {
				for _, id := range format.ColumnIDs(q.Docs) {
					gotQ[id] = true
				}
			}
		}
		for path, r := range rr {
			rPaths[path] = true
			if refs, ok := r.(*format.FragmentRefs); ok {
				for i, id := range format.ColumnIDs(refs.Docs) {
					gotR[id] = true
					d := format.Descriptor{Kind: format.KindFragment, Digest: refs.Digests[i], StoredSize: refs.StoredSizes[i], DecodedSize: refs.DecodedSizes[i]}
					if _, err := format.DecodeRecord(d, out.Files[d.Path()]); err != nil {
						t.Fatal(err)
					}
				}
			}
		}
		want := map[uint32]bool{0: true, math.MaxUint32: true}
		if l.Profile == "pt" {
			want = map[uint32]bool{12345: true}
		}
		if !reflect.DeepEqual(gotQ, want) || !reflect.DeepEqual(gotR, want) {
			t.Fatalf("column membership: %v / %v", gotQ, gotR)
		}
	}
	files := map[string][]byte{"head.json": out.Head}
	for p, b := range out.Files {
		files[p] = b
	}
	fetch := &search.MapFetcher{Files: files}
	ctx := context.Background()
	eng, err := search.Open(ctx, fetch)
	if err != nil {
		t.Fatal(err)
	}
	if len(fetch.Requests) != 2 {
		t.Fatalf("open fetched %v", fetch.Requests)
	}
	results, err := eng.Search(ctx, "salmon", "en")
	if err != nil || len(results) != 2 {
		t.Fatalf("search: %v %v", results, err)
	}
	for _, p := range fetch.Requests {
		if rPaths[p] {
			t.Fatalf("search fetched references: %s", p)
		}
	}
	for p := range files {
		if len(p) >= 10 && p[:10] == "fragments/" && fetch.Fetched(p) != 0 {
			t.Fatalf("search fetched fragment %s", p)
		}
	}
	for _, result := range results {
		f, err := eng.Fragment(ctx, result)
		if err != nil || f.DocID != result.DocID || f.URL != map[uint32]string{0: "/zero", math.MaxUint32: "/high"}[result.DocID] {
			t.Fatalf("fragment: %v %v", f, err)
		}
	}
	verified, err := search.Verify(ctx, &search.MapFetcher{Files: files})
	if err != nil {
		t.Fatal(err)
	}
	wantPaths := map[string]bool{"head.json": true}
	for p := range out.Files {
		wantPaths[p] = true
	}
	gotPaths := map[string]bool{}
	for _, p := range verified {
		gotPaths[p] = true
	}
	if !reflect.DeepEqual(gotPaths, wantPaths) {
		t.Fatalf("Verify closure: got %d paths, want %d", len(gotPaths), len(wantPaths))
	}
}

func TestBuildColumnRoutingStable(t *testing.T) {
	opt := index.Options{Lineage: "routing", DocsPerLeaf: 2, Fanout: 2}
	docs := []index.Document{columnDocument(t, 16, "/a", "en", "Salmon"), columnDocument(t, 18, "/b", "en", "Salmon")}
	before := columnBuild(t, docs, opt)
	after := columnBuild(t, append(docs, columnDocument(t, 1, "/new", "en", "Salmon")), opt)
	for _, refs := range []bool{false, true} {
		a, b := before.Manifest.Languages[0].QueryValues, after.Manifest.Languages[0].QueryValues
		if refs {
			a, b = before.Manifest.Languages[0].FragmentRefs, after.Manifest.Languages[0].FragmentRefs
		}
		old, _ := columnTree(t, before, *a)
		next, _ := columnTree(t, after, *b)
		for path := range old {
			// The root changes when a lower logical group is inserted.
			if path == a.Path() {
				continue
			}
			if _, ok := next[path]; !ok {
				t.Fatalf("unaffected column object changed: %s", path)
			}
		}
	}
}

func TestBuildColumnsMatchPrepare(t *testing.T) {
	ctx := context.Background()
	docs := []index.Document{columnDocument(t, 0, "/a", "en", "Salmon swim"), columnDocument(t, 1, "/b", "pt", "")}
	out := columnBuild(t, docs, index.Options{Lineage: "parity", DocsPerLeaf: 1, Fanout: 2})
	var changes []build.Change
	for _, d := range docs {
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: d.URL, URL: d.URL, Extraction: d.Extraction}})
	}
	sink := build.MemorySink{}
	plan, err := build.Prepare(ctx, state.New("parity", state.Options{DocsPerLeaf: 1, Fanout: 2}), changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	m, err := format.DecodeManifest(plan.Manifest, sink[plan.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(out.Manifest.Languages, m.Languages) {
		t.Fatalf("roots differ: %+v / %+v", out.Manifest.Languages, m.Languages)
	}
	for p, b := range out.Files {
		if len(p) >= 10 && p[:10] == "manifests/" {
			continue
		}
		if !reflect.DeepEqual(b, sink[p]) {
			t.Fatalf("encoding differs: %s", p)
		}
	}
}

func TestBuildColumnsRejectFields(t *testing.T) {
	d := columnDocument(t, 1, "/fields", "en", "Salmon")
	ex, err := analysis.ExtractHTML("fields", []byte("<html lang=\"en\"><body data-tsuri-filter=\"tag:keep\">Salmon</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	d.Extraction = ex
	if _, err := index.Build([]index.Document{d}, index.Options{Lineage: "fields"}); err == nil {
		t.Fatal("accepted fields")
	}
}

func TestBuildColumnsLogicalBucketsAndDeltas(t *testing.T) {
	var docs []index.Document
	for _, id := range []uint32{8, 5, 1, 4} {
		docs = append(docs, columnDocument(t, id, "/"+index.DocKey(id), "en", "Salmon"))
	}
	out := columnBuild(t, docs, index.Options{Lineage: "buckets", DocsPerLeaf: 4, Fanout: 2})
	l := out.Manifest.Languages[0]
	for _, root := range []format.Descriptor{*l.QueryValues, *l.FragmentRefs} {
		records, _ := columnTree(t, out, root)
		leaves := map[uint32][]uint32{}
		for _, r := range records {
			var deltas []uint32
			switch v := r.(type) {
			case *format.QueryValues:
				deltas = v.Docs
			case *format.FragmentRefs:
				deltas = v.Docs
			default:
				continue
			}
			ids := format.ColumnIDs(deltas)
			leaves[ids[0]/4] = ids
			if ids[0]/4 == 1 && !reflect.DeepEqual(deltas, []uint32{4, 1}) {
				t.Fatalf("deltas: %v", deltas)
			}
		}
		want := map[uint32][]uint32{0: {1}, 1: {4, 5}, 2: {8}}
		if !reflect.DeepEqual(leaves, want) {
			t.Fatalf("logical buckets: %v", leaves)
		}
	}
}

func TestBuildTermlessColumnsVerifyMissingReference(t *testing.T) {
	out := columnBuild(t, []index.Document{columnDocument(t, math.MaxUint32, "/empty", "pt", "")}, index.Options{Lineage: "empty", DocsPerLeaf: 1, Fanout: 2})
	l := out.Manifest.Languages[0]
	if l.Postings != (format.Descriptor{}) {
		t.Fatal("termless postings")
	}
	files := map[string][]byte{"head.json": out.Head}
	for p, b := range out.Files {
		files[p] = b
	}
	if _, err := search.Verify(context.Background(), &search.MapFetcher{Files: files}); err != nil {
		t.Fatal(err)
	}
	refs, _ := columnTree(t, out, *l.FragmentRefs)
	for p, r := range refs {
		if _, ok := r.(*format.FragmentRefs); ok {
			delete(files, p)
			break
		}
	}
	if _, err := search.Verify(context.Background(), &search.MapFetcher{Files: files}); err == nil {
		t.Fatal("Verify accepted missing lazy reference")
	}
}
