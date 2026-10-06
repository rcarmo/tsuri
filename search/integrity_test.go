package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

// generation builds a small en/pt generation with one term per postings
// leaf and two documents per document-values leaf.
func generation(t *testing.T) map[string][]byte {
	t.Helper()
	docs := []index.Document{
		doc(t, 1, "/a", `<html lang="en"><body><p>Salmon swim upstream</p></body></html>`),
		doc(t, 2, "/b", `<html lang="en"><body><p>Salmon salmon river</p></body></html>`),
		doc(t, 3, "/c", `<html lang="en"><body><p>River boats</p></body></html>`),
		doc(t, 4, "/d", `<html lang="pt"><body><p>O salmão nada</p></body></html>`),
	}
	out, err := index.Build(docs, index.Options{Lineage: "t", Revision: 1, LeafBytes: 1, DocsPerLeaf: 2})
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"head.json": out.Head}
	for p, b := range out.Files {
		files[p] = b
	}
	// These faults specifically exercise ordinary lexical leaves. Preserve
	// that shape explicitly; hot-wrapper faults have independent fixtures.
	g := open(t, files)
	for i := range g.m.Languages {
		language := &g.m.Languages[i]
		root := g.get(language.Postings).(*format.Directory)
		for j := range root.Entries {
			e := &root.Entries[j]
			r, ok := g.get(e.Descriptor()).(*format.PostingsRoot)
			if !ok {
				t.Fatal("expected selected hot fixture key")
			}
			var selected []index.Analysed
			for _, source := range docs {
				a := analysis.AnalyseDocument(source.Extraction)
				if a.Profile != r.Profile {
					continue
				}
				var terms []analysis.Term
				for _, term := range a.Terms {
					if term.Key == r.Key {
						terms = append(terms, term)
					}
				}
				if len(terms) != 0 {
					a.Terms = terms
					selected = append(selected, index.Analysed{ID: source.ID, Analysis: a})
				}
			}
			terms, err := index.Postings(selected)
			if err != nil || len(terms) != 1 {
				t.Fatalf("cold integrity fixture: %v", err)
			}
			setDescriptor(e, g.put(&format.PostingsLeaf{Analyser: r.Analyser, Profile: r.Profile, Terms: terms}))
		}
		language.Postings = g.put(root)
	}
	return g.commit()
}

type gen struct {
	t     *testing.T
	files map[string][]byte
	m     *format.Manifest
}

func open(t *testing.T, files map[string][]byte) *gen {
	t.Helper()
	h, err := format.DecodeHead(files["head.json"])
	if err != nil {
		t.Fatal(err)
	}
	m, err := format.DecodeManifest(h.Manifest, files[h.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	return &gen{t: t, files: files, m: m}
}

func (g *gen) get(d format.Descriptor) format.Record {
	g.t.Helper()
	r, err := format.DecodeRecord(d, g.files[d.Path()])
	if err != nil {
		g.t.Fatal(err)
	}
	return r
}

func (g *gen) put(r format.Record) format.Descriptor {
	g.t.Helper()
	stored, d, err := format.Encode(r)
	if err != nil {
		g.t.Fatal(err)
	}
	g.files[d.Path()] = stored
	return d
}

func (g *gen) en() *format.LanguageRoot {
	for i := range g.m.Languages {
		if g.m.Languages[i].Profile == "en" {
			return &g.m.Languages[i]
		}
	}
	g.t.Fatal("no en root")
	return nil
}

func (g *gen) entry(dir *format.Directory, key string) *format.DirEntry {
	for i := range dir.Entries {
		if dir.Entries[i].Low <= key && key <= dir.Entries[i].High {
			return &dir.Entries[i]
		}
	}
	g.t.Fatalf("no entry for %q", key)
	return nil
}

// commit writes the manifest and head without validating ranges.
func (g *gen) commit() map[string][]byte {
	g.t.Helper()
	mb, err := format.EncodeJSON(g.m)
	if err != nil {
		g.t.Fatal(err)
	}
	sum := sha256.Sum256(mb)
	ref := format.FileRef{Path: format.ManifestPath(hex.EncodeToString(sum[:])), Digest: hex.EncodeToString(sum[:]), Size: uint32(len(mb))}
	g.files[ref.Path] = mb
	if g.files["head.json"], err = format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref}); err != nil {
		g.t.Fatal(err)
	}
	return g.files
}

func setDescriptor(e *format.DirEntry, d format.Descriptor) {
	e.Kind, e.Digest, e.StoredSize, e.DecodedSize = d.Kind, d.Digest, d.StoredSize, d.DecodedSize
}

func mustFail(t *testing.T, label string, f func() ([]Result, error)) format.Code {
	t.Helper()
	var res []Result
	var err error
	func() {
		defer func() {
			if p := recover(); p != nil {
				t.Fatalf("%s panicked: %v", label, p)
			}
		}()
		res, err = f()
	}()
	if err == nil || CodeOf(err) == "" || res != nil {
		t.Fatalf("%s: results %v, error %v; want a typed error and no results", label, res, err)
	}
	return CodeOf(err)
}

func TestCachedObjectWithConflictingKind(t *testing.T) {
	g := open(t, generation(t))
	proot := g.get(g.en().Postings).(*format.Directory)
	boat := g.entry(proot, "boat").Descriptor()
	droot := g.get(*g.en().QueryValues).(*format.Directory)
	// The document-values entry for document 3 reuses the postings leaf.
	setDescriptor(g.entry(droot, index.DocKey(3)), format.Descriptor{Kind: format.KindQueryValues, Digest: boat.Digest, StoredSize: boat.StoredSize, DecodedSize: boat.DecodedSize})
	root := g.put(droot)
	g.en().QueryValues = &root
	e, err := Open(context.Background(), &MapFetcher{Files: g.commit()})
	if err != nil {
		t.Fatal(err)
	}
	results, err := e.Search(context.Background(), "boat", "en")
	if err != nil || len(results) != 1 {
		t.Fatalf("compact search: %v %v", results, err)
	}
	resolve := func() ([]Result, error) {
		_, err := e.ResolveReference(context.Background(), results[0].Reference())
		return nil, err
	}
	first := mustFail(t, "first lazy resolution", resolve)
	second := mustFail(t, "repeated lazy resolution", resolve)
	if first != second {
		t.Fatalf("codes %s then %s", first, second)
	}
}

func TestCachedObjectWithConflictingSizes(t *testing.T) {
	g := open(t, generation(t))
	proot := g.get(g.en().Postings).(*format.Directory)
	boat := g.entry(proot, "boat").Descriptor()
	river := g.entry(proot, "river")
	setDescriptor(river, format.Descriptor{Kind: format.KindPostings, Digest: boat.Digest, StoredSize: boat.StoredSize + 1, DecodedSize: boat.DecodedSize})
	g.en().Postings = g.put(proot)
	e, err := Open(context.Background(), &MapFetcher{Files: g.commit()})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.Search(context.Background(), "boats", "en"); err != nil {
		t.Fatalf("boats: %v", err)
	}
	mustFail(t, "river after boats", func() ([]Result, error) { return e.Search(context.Background(), "river", "en") })
	mustFail(t, "repeated river", func() ([]Result, error) { return e.Search(context.Background(), "river", "en") })
}

func TestIncompatibleLeafIsNotCached(t *testing.T) {
	g := open(t, generation(t))
	proot := g.get(g.en().Postings).(*format.Directory)
	e := g.entry(proot, "boat")
	leaf := g.get(e.Descriptor()).(*format.PostingsLeaf)
	leaf.Profile = "pt"
	bad := g.put(leaf)
	setDescriptor(e, bad)
	g.en().Postings = g.put(proot)
	f := &MapFetcher{Files: g.commit()}
	eng, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	for i := 1; i <= 2; i++ {
		if code := mustFail(t, "boats", func() ([]Result, error) { return eng.Search(context.Background(), "boats", "en") }); code != format.CodeAnalyser {
			t.Fatalf("code %s", code)
		}
		if eng.Cached(bad.Digest) || f.Fetched(bad.Path()) != i {
			t.Fatalf("attempt %d: cached %v, fetched %d times", i, eng.Cached(bad.Digest), f.Fetched(bad.Path()))
		}
	}
}

func TestInconsistentDocValuesAreNotCached(t *testing.T) {
	g := open(t, generation(t))
	droot := g.get(*g.en().QueryValues).(*format.Directory)
	e := g.entry(droot, index.DocKey(3))
	leaf := g.get(e.Descriptor()).(*format.QueryValues)
	for i, id := range format.ColumnIDs(leaf.Docs) {
		if id == 3 {
			leaf.WordCounts[i]++
		}
	}
	bad := g.put(leaf)
	setDescriptor(e, bad)
	root := g.put(droot)
	g.en().QueryValues = &root
	f := &MapFetcher{Files: g.commit()}
	eng, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	results, err := eng.Search(context.Background(), "boats", "en")
	if err != nil || len(results) != 1 {
		t.Fatalf("compact search: %v %v", results, err)
	}
	for i := 1; i <= 2; i++ {
		mustFail(t, "boats lazy resolution", func() ([]Result, error) {
			_, err := eng.ResolveReference(context.Background(), results[0].Reference())
			return nil, err
		})
		if eng.Cached(bad.Digest) || f.Fetched(bad.Path()) != i {
			t.Fatalf("attempt %d: cached %v, fetched %d times", i, eng.Cached(bad.Digest), f.Fetched(bad.Path()))
		}
	}
}

func verifyFails(t *testing.T, label string, files map[string][]byte) {
	t.Helper()
	if _, err := Verify(context.Background(), &MapFetcher{Files: files}); err == nil || CodeOf(err) == "" {
		t.Fatalf("%s: Verify returned %v", label, err)
	}
}

func TestVerifyRejectsTamperedStructure(t *testing.T) {
	if _, err := Verify(context.Background(), &MapFetcher{Files: generation(t)}); err != nil {
		t.Fatalf("valid generation: %v", err)
	}
	t.Run("postings range", func(t *testing.T) {
		g := open(t, generation(t))
		proot := g.get(g.en().Postings).(*format.Directory)
		e := g.entry(proot, "boat")
		e.Low, e.High = "bob", "bob"
		g.en().Postings = g.put(proot)
		files := g.commit()
		verifyFails(t, "boat leaf under bob", files)
		eng, err := Open(context.Background(), &MapFetcher{Files: files})
		if err != nil {
			t.Fatal(err)
		}
		mustFail(t, "search bob", func() ([]Result, error) { return eng.Search(context.Background(), "bob", "en") })
	})
	t.Run("document key syntax", func(t *testing.T) {
		g := open(t, generation(t))
		droot := g.get(*g.en().QueryValues).(*format.Directory)
		droot.Entries[0].Low = "0000000000a"
		root := g.put(droot)
		g.en().QueryValues = &root
		verifyFails(t, "short document key", g.commit())
	})
	t.Run("role", func(t *testing.T) {
		g := open(t, generation(t))
		proot := g.get(g.en().Postings).(*format.Directory)
		droot := g.get(*g.en().QueryValues).(*format.Directory)
		e := g.entry(proot, "boat")
		e.Kind, e.Digest, e.StoredSize, e.DecodedSize = droot.Entries[0].Kind, droot.Entries[0].Digest, droot.Entries[0].StoredSize, droot.Entries[0].DecodedSize
		g.en().Postings = g.put(proot)
		verifyFails(t, "document values in postings tree", g.commit())
	})
	t.Run("statistics", func(t *testing.T) {
		g := open(t, generation(t))
		g.en().TotalWords++
		verifyFails(t, "total words", g.commit())
	})
	t.Run("postings word count", func(t *testing.T) {
		g := open(t, generation(t))
		proot := g.get(g.en().Postings).(*format.Directory)
		e := g.entry(proot, "boat")
		leaf := g.get(e.Descriptor()).(*format.PostingsLeaf)
		leaf.Terms[0].Docs[0].WordCount++
		setDescriptor(e, g.put(leaf))
		g.en().Postings = g.put(proot)
		verifyFails(t, "postings word count", g.commit())
	})
}

func TestBoundedFetch(t *testing.T) {
	files := generation(t)
	files["head.json"] = append(files["head.json"][:len(files["head.json"])-1], []byte(strings.Repeat(" ", 5000)+"\n")...)
	_, err := Open(context.Background(), &MapFetcher{Files: files})
	if CodeOf(err) != format.CodeSize {
		t.Fatalf("oversized head: %v", err)
	}
}

func TestDirFetcherIsBounded(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "big"), make([]byte, 10000), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := DirFetcher(dir).Fetch(context.Background(), "big", 9999); format.CodeOf(err) != format.CodeSize {
		t.Fatalf("limit 9999: %v", err)
	}
	if b, err := DirFetcher(dir).Fetch(context.Background(), "big", 10000); err != nil || len(b) != 10000 {
		t.Fatalf("limit 10000: %d bytes, %v", len(b), err)
	}
	if _, err := ReadLimited(io.MultiReader(strings.NewReader("ab"), failingReader{}), 1); format.CodeOf(err) != format.CodeSize {
		t.Fatalf("reader beyond limit was read: %v", err)
	}
}

// failingReader fails the test's read if ReadLimited reads past limit+1.
type failingReader struct{}

func (failingReader) Read([]byte) (int, error) { return 0, errors.New("read beyond limit") }
