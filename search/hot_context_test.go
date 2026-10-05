package search

import (
	"context"
	"errors"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// A-SC026-018: handcrafted contextual records; no builder supplies the oracle.
func hotContextEngine() *Engine {
	return &Engine{manifest: &format.Manifest{Schema: "tsuri-manifest-v3", Analyser: "a", Languages: []format.LanguageRoot{{Profile: "en", Documents: 3}}}}
}

func hotContextLeaf() *format.PostingsLeaf {
	return &format.PostingsLeaf{Analyser: "a", Profile: "en", Terms: []format.TermPostings{{
		Key: "hot", Surfaces: []string{"hot"}, Docs: []format.DocPosting{
			{DocDelta: 8, WordCount: 4, Runs: []format.Run{{Weight: 24, Positions: []uint32{1}}}},
			{DocDelta: 2, WordCount: 4, Runs: []format.Run{{Weight: 24, Positions: []uint32{1}}}},
		},
	}}}
}

func hotContextEntry(low, high string, kind format.Kind) format.DirEntry {
	return format.DirEntry{Low: low, High: high, Kind: kind, Digest: strings.Repeat("0", 64), StoredSize: 100, DecodedSize: 200}
}

func hotContextRoot() *format.PostingsRoot {
	return &format.PostingsRoot{Analyser: "a", Profile: "en", Key: "hot", DF: 2,
		Blocks: format.PostingsDirectory{Kind: format.KindDirectory, Digest: strings.Repeat("0", 64), StoredSize: 100, DecodedSize: 200}}
}

func TestHotContextSparseBlock(t *testing.T) {
	e := hotContextEngine()
	leaf := hotContextLeaf()
	if err := leaf.Validate(); err != nil {
		t.Fatal(err)
	}
	if err := e.checkLeaf(tree{leaf: format.KindPostings, profile: "en", hotKey: "hot"}, hotContextEntry("0000000008", "0000000010", format.KindPostings))(leaf); err != nil {
		t.Fatalf("valid document-ID block rejected: %v", err)
	}
	// Same ordinary wire leaf remains valid in its lexical role.
	if err := e.checkLeaf(tree{leaf: format.KindPostings, profile: "en"}, hotContextEntry("hot", "hot", format.KindPostings))(leaf); err != nil {
		t.Fatalf("lexical leaf rejected: %v", err)
	}
}

func TestHotContextBlockEndpointIDs(t *testing.T) {
	for _, tc := range []struct {
		id    uint32
		bound string
	}{
		{0, "0000000000"}, {4294967295, "4294967295"},
	} {
		leaf := hotContextLeaf()
		leaf.Terms[0].Docs = leaf.Terms[0].Docs[:1]
		leaf.Terms[0].Docs[0].DocDelta = tc.id
		if err := leaf.Validate(); err != nil {
			t.Fatal(err)
		}
		if err := hotContextEngine().checkLeaf(tree{leaf: format.KindPostings, profile: "en", hotKey: "hot"}, hotContextEntry(tc.bound, tc.bound, format.KindPostings))(leaf); err != nil {
			t.Fatalf("valid endpoint block %d: %v", tc.id, err)
		}
	}
	// Ten-digit lexical strings must not implicitly select the document role.
	leaf := hotContextLeaf()
	leaf.Terms[0].Key = "9999999999"
	if err := hotContextEngine().checkLeaf(tree{leaf: format.KindPostings, profile: "en"}, hotContextEntry("9999999999", "9999999999", format.KindPostings))(leaf); err != nil {
		t.Fatalf("numeric lexical key rejected: %v", err)
	}
}

func TestHotContextBlockFailures(t *testing.T) {
	for _, tc := range []struct {
		name string
		edit func(*format.PostingsLeaf, *format.DirEntry, *tree)
		code format.Code
	}{
		{"wrong key", func(l *format.PostingsLeaf, _ *format.DirEntry, _ *tree) { l.Terms[0].Key = "other" }, ""},
		{"multiple keys", func(l *format.PostingsLeaf, _ *format.DirEntry, _ *tree) {
			second := l.Terms[0]
			second.Key = "other"
			l.Terms = append(l.Terms, second)
		}, ""},
		{"wrong analyser", func(l *format.PostingsLeaf, _ *format.DirEntry, _ *tree) { l.Analyser = "other" }, format.CodeAnalyser},
		{"wrong profile", func(l *format.PostingsLeaf, _ *format.DirEntry, _ *tree) { l.Profile = "pt" }, format.CodeAnalyser},
		{"false low", func(_ *format.PostingsLeaf, en *format.DirEntry, _ *tree) { en.Low = "0000000007" }, ""},
		{"false high", func(_ *format.PostingsLeaf, en *format.DirEntry, _ *tree) { en.High = "0000000011" }, ""},
		{"lexical bounds", func(_ *format.PostingsLeaf, en *format.DirEntry, _ *tree) { en.Low, en.High = "hot", "hot" }, ""},
		{"wrong role", func(_ *format.PostingsLeaf, _ *format.DirEntry, tr *tree) { tr.leaf = format.KindQueryValues }, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			l, en, tr := hotContextLeaf(), hotContextEntry("0000000008", "0000000010", format.KindPostings), tree{leaf: format.KindPostings, profile: "en", hotKey: "hot"}
			tc.edit(l, &en, &tr)
			if err := l.Validate(); err != nil {
				t.Fatalf("fixture invalid before context: %v", err)
			}
			err := hotContextEngine().checkLeaf(tr, en)(l)
			if tc.code != "" {
				if format.CodeOf(err) != tc.code {
					t.Fatalf("got %v; want %s", err, tc.code)
				}
			} else if !errors.Is(err, errInconsistent) {
				t.Fatalf("got %v; want inconsistent", err)
			}
		})
	}
}

func TestHotContextDirectoryBoundsAndRole(t *testing.T) {
	tr := tree{leaf: format.KindPostings, profile: "en", hotKey: "hot"}
	for _, tc := range []struct {
		name, low, high string
		kind            format.Kind
		valid           bool
	}{
		{"zero", "0000000000", "0000000000", format.KindPostings, true},
		{"max", "4294967295", "4294967295", format.KindPostings, true},
		{"inner directory", "0000000008", "0000000010", format.KindDirectory, true},
		{"over uint32", "9999999999", "9999999999", format.KindPostings, false},
		{"short", "8", "9", format.KindPostings, false},
		{"lexical", "hot", "hot", format.KindPostings, false},
		{"nested wrapper", "0000000008", "0000000010", format.KindPostingsRoot, false},
		{"column", "0000000008", "0000000010", format.KindQueryValues, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			dir := &format.Directory{Entries: []format.DirEntry{hotContextEntry(tc.low, tc.high, tc.kind)}}
			// Directory codec permits kind 9; the hot-document role forbids it.
			if err := dir.Validate(); err != nil {
				t.Fatal(err)
			}
			err := hotContextEngine().checkDir(tr, nil)(dir)
			if tc.valid && err != nil {
				t.Fatalf("valid directory: %v", err)
			}
			if !tc.valid && !errors.Is(err, errInconsistent) {
				t.Fatalf("got %v; want inconsistent", err)
			}
		})
	}
}

func TestHotContextDirectoryParentAndWrongRole(t *testing.T) {
	dir := &format.Directory{Entries: []format.DirEntry{hotContextEntry("0000000008", "0000000010", format.KindPostings)}}
	parent := hotContextEntry("0000000007", "0000000010", format.KindDirectory)
	if err := hotContextEngine().checkDir(tree{leaf: format.KindPostings, profile: "en", hotKey: "hot"}, &parent)(dir); !errors.Is(err, errInconsistent) {
		t.Fatalf("false parent range accepted: %v", err)
	}
	if err := hotContextEngine().checkDir(tree{leaf: format.KindQueryValues, profile: "en", hotKey: "hot"}, nil)(dir); !errors.Is(err, errInconsistent) {
		t.Fatalf("non-postings hot role accepted: %v", err)
	}
}

func TestHotContextWrapper(t *testing.T) {
	for _, tc := range []struct {
		name  string
		edit  func(*format.PostingsRoot, *format.DirEntry, *tree)
		valid bool
		code  format.Code
	}{
		{"valid", func(*format.PostingsRoot, *format.DirEntry, *tree) {}, true, ""},
		{"DF above live count", func(r *format.PostingsRoot, _ *format.DirEntry, _ *tree) { r.DF = 4 }, false, ""},
		{"profile absent", func(r *format.PostingsRoot, _ *format.DirEntry, tr *tree) { r.Profile, tr.profile = "pt", "pt" }, false, ""},
		{"wrong key", func(r *format.PostingsRoot, _ *format.DirEntry, _ *tree) { r.Key = "other" }, false, ""},
		{"not exact bounds", func(_ *format.PostingsRoot, en *format.DirEntry, _ *tree) { en.High = "zzz" }, false, ""},
		{"wrong analyser", func(r *format.PostingsRoot, _ *format.DirEntry, _ *tree) { r.Analyser = "other" }, false, format.CodeAnalyser},
		{"wrong profile", func(r *format.PostingsRoot, _ *format.DirEntry, _ *tree) { r.Profile = "pt" }, false, format.CodeAnalyser},
		{"hot document role", func(_ *format.PostingsRoot, _ *format.DirEntry, tr *tree) { tr.hotKey = "hot" }, false, ""},
		{"column role", func(_ *format.PostingsRoot, _ *format.DirEntry, tr *tree) { tr.leaf = format.KindQueryValues }, false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r, en, tr := hotContextRoot(), hotContextEntry("hot", "hot", format.KindPostingsRoot), tree{leaf: format.KindPostings, profile: "en"}
			tc.edit(r, &en, &tr)
			if err := r.Validate(); err != nil {
				t.Fatalf("fixture invalid before context: %v", err)
			}
			err := hotContextEngine().checkLeaf(tr, en)(r)
			if tc.valid && err != nil {
				t.Fatalf("valid wrapper: %v", err)
			}
			if !tc.valid {
				if tc.code != "" {
					if format.CodeOf(err) != tc.code {
						t.Fatalf("got %v; want %s", err, tc.code)
					}
				} else if !errors.Is(err, errInconsistent) {
					t.Fatalf("got %v; want inconsistent", err)
				}
			}
		})
	}
}

func TestHotContextRootSchemaGate(t *testing.T) {
	e := hotContextEngine()
	e.manifest.Schema = format.ColumnManifestSchema
	if err := e.checkLeaf(tree{leaf: format.KindPostings, profile: "en"}, hotContextEntry("hot", "hot", format.KindPostingsRoot))(hotContextRoot()); !errors.Is(err, errInconsistent) {
		t.Fatalf("old schema accepted direct root: %v", err)
	}
}

func TestHotContextCachedReferenceValidation(t *testing.T) {
	for _, resident := range []bool{false, true} {
		for _, wrapper := range []bool{false, true} {
			files := map[string][]byte{}
			var record format.Record = hotContextLeaf()
			tr := tree{leaf: format.KindPostings, profile: "en", hotKey: "hot"}
			en := hotContextEntry("0000000008", "0000000010", format.KindPostings)
			if wrapper {
				record, tr.hotKey = hotContextRoot(), ""
				en = hotContextEntry("hot", "hot", format.KindPostingsRoot)
			}
			d := boundaryEncode(t, files, record)
			e := hotContextEngine()
			e.cache = map[string]*cached{}
			e.fetcher = &MapFetcher{Files: files}
			e.begin()
			if _, err := e.load(context.Background(), d, e.checkLeaf(tr, en)); err != nil {
				t.Fatal(err)
			}
			if resident {
				e.end(nil)
				e.begin()
			}
			before := e.CacheStats()
			if resident && before.ResidentObjects != 1 || !resident && before.PendingObjects != 1 {
				t.Fatalf("missing cached premise (resident=%v wrapper=%v): %+v", resident, wrapper, before)
			}
			bad := tr
			if wrapper {
				// Same digest in a forbidden nested hot-document context.
				bad.hotKey = "hot"
			} else {
				bad.hotKey = "other"
			}
			r, slot, err := e.lookupRecord(context.Background(), d, e.checkLeaf(bad, en))
			boundaryError(t, err, CodeInconsistent, d.Path())
			if r != nil || slot != nil || e.CacheStats() != before {
				t.Fatal("bad cached context accepted or changed retention")
			}
			if len(e.fetcher.(*MapFetcher).Requests) != 1 {
				t.Fatal("context test did not use cache")
			}
			e.end(err)
			after := e.CacheStats()
			if after.PendingObjects != 0 || after.PendingBytes != 0 || resident && after.ResidentObjects != 1 || !resident && after.ResidentObjects != 0 {
				t.Fatal("context rollback changed cache ownership")
			}
		}
	}
}

func TestHotContextBlockNoAllocations(t *testing.T) {
	e, leaf := hotContextEngine(), hotContextLeaf()
	check := e.checkLeaf(tree{leaf: format.KindPostings, profile: "en", hotKey: "hot"}, hotContextEntry("0000000008", "0000000010", format.KindPostings))
	if err := check(leaf); err != nil {
		t.Fatal(err)
	}
	if allocs := testing.AllocsPerRun(100, func() {
		if err := check(leaf); err != nil {
			t.Fatal(err)
		}
	}); allocs != 0 {
		t.Fatalf("successful hot-block validation allocated %.0f objects; want 0", allocs)
	}
}

func BenchmarkHotContextBlock(b *testing.B) {
	e, leaf := hotContextEngine(), hotContextLeaf()
	check := e.checkLeaf(tree{leaf: format.KindPostings, profile: "en", hotKey: "hot"}, hotContextEntry("0000000008", "0000000010", format.KindPostings))
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if err := check(leaf); err != nil {
			b.Fatal(err)
		}
	}
}
