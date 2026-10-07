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
	"strings"
	"testing"
)

func TestRecordLexicalNativeReader(t *testing.T) {
	ctx := context.Background()
	key := strings.Repeat("abcdefgh", 12)
	ex, err := analysis.ExtractHTML("a", []byte("<html lang=en><body>"+key+" river</body></html>"))
	if err != nil {
		t.Fatal(err)
	}
	u := &Upsert{SourceKey: "a", URL: "/a", Extraction: ex}
	opt := index.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}
	store := state.RecordStore{Dir: t.TempDir()}
	parent, err := store.Verify(ctx, "")
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{}
	source := func(_ context.Context, d format.Descriptor) ([]byte, error) { return files[d.Path()], nil }
	p, err := PrepareRecordLexical(ctx, store, parent, []Change{{Upsert: u}}, nil, opt, source)
	if err != nil {
		t.Fatal(err)
	}
	for path, b := range p.Files {
		files[path] = b
	}
	sink := MemorySink{}
	legacy, err := Prepare(ctx, state.New("reader", state.Options{LeafBytes: 4096, DocsPerLeaf: 2, Fanout: 16}), []Change{{Upsert: u}}, sink)
	if err != nil {
		t.Fatal(err)
	}
	for path, b := range sink {
		files[path] = b
	}
	m, err := format.DecodeManifest(legacy.Candidate.Manifest, files[legacy.Candidate.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	data, _, err := store.Get(ctx, p.Delta.Root(), lexicalRecordKey("en", "body"))
	if err != nil {
		t.Fatal(err)
	}
	var root format.Descriptor
	if err = json.Unmarshal(data, &root); err != nil {
		t.Fatal(err)
	}
	m.Languages[0].Postings = root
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
	for _, query := range []string{key, key[:32] + "*", "river"} {
		got, e := engine.Search(ctx, query, "en")
		if e != nil || len(got) != 1 {
			t.Fatalf("native %q count %d %v", query, len(got), e)
		}
	}
	if _, err = search.Verify(ctx, &search.MapFetcher{Files: files}); err != nil {
		t.Fatalf("closure verification: %v", err)
	}
}
