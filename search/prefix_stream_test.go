package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// prefixFixture uses hand-authored postings so extraction/stemming cannot define the oracle.
func prefixFixture(tb testing.TB) (map[string][]byte, format.LanguageRoot, string) {
	tb.Helper()
	files := map[string][]byte{}
	root := &format.Directory{}
	var last string
	for i := 0; i < 32; i++ {
		key := fmt.Sprintf("prefix%02d", i)
		leaf := &format.PostingsLeaf{Analyser: analysis.AnalyserVersion, Profile: "en", Terms: []format.TermPostings{{Key: key, Surfaces: []string{key}, Docs: []format.DocPosting{
			{DocDelta: 7, WordCount: 32, Runs: []format.Run{{Weight: 24, Positions: []uint32{uint32(i)}}}},
			{DocDelta: 0xfffffff8, WordCount: 32, Runs: []format.Run{{Weight: 24, Positions: []uint32{uint32(i)}}}},
		}}}}
		b, d, err := format.Encode(leaf)
		if err != nil {
			tb.Fatal(err)
		}
		files[d.Path()] = b
		last = d.Path()
		root.Entries = append(root.Entries, format.DirEntry{Low: key, High: key, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize})
	}
	b, d, err := format.Encode(root)
	if err != nil {
		tb.Fatal(err)
	}
	files[d.Path()] = b
	return files, format.LanguageRoot{Profile: "en", Documents: 2, TotalWords: 64, Postings: d}, last
}

func prefixMatcher(files map[string][]byte, lang format.LanguageRoot) *matcher {
	e := &Engine{fetcher: &MapFetcher{Files: files}, opt: Options{CacheBytes: -1}, manifest: &format.Manifest{Analyser: analysis.AnalyserVersion, Languages: []format.LanguageRoot{lang}}}
	e.resetCache()
	e.begin()
	return &matcher{e: e, lang: lang, words: map[uint32]uint32{}, terms: map[string]*format.TermPostings{}}
}

func TestPrefixConsumesLeaves(t *testing.T) {
	files, lang, last := prefixFixture(t)
	m := prefixMatcher(files, lang)
	h := hits{}
	if err := m.prefixed(context.Background(), "prefix", h); err != nil {
		t.Fatal(err)
	}
	// A-SC026-010: finite prefixes must not pin every decoded leaf in matcher.terms.
	for key, tp := range m.terms {
		if tp != nil {
			t.Errorf("A-SC026-010 decoded prefix term retained: %s", key)
		}
	}
	if m.e.CacheStats().PendingObjects != 0 {
		t.Fatal("disabled cache retained records")
	}
	wantWords := map[uint32]uint32{7: 32, 0xffffffff: 32}
	if !reflect.DeepEqual(m.words, wantWords) || len(h) != 2 {
		t.Fatalf("words/hits: %v %v", m.words, h)
	}
	for _, id := range []uint32{7, 0xffffffff} {
		if len(h[id]) != 32 {
			t.Fatalf("positions for %d: %v", id, h[id])
		}
		for p := uint32(0); p < 32; p++ {
			if x, ok := h[id].lookup(p); !ok || x != (hit{value: 18}) {
				t.Fatalf("position %d/%d: %v", id, p, h[id][p])
			}
		}
	}
	m.e.end(nil)
	// Corruption of the final leaf must return no partial public query results.
	files[last] = []byte("corrupt final leaf")
	bad := prefixMatcher(files, lang)
	res, err := bad.e.Search(context.Background(), "prefix*", "en")
	var queryError *Error
	if !errors.As(err, &queryError) || queryError.Path != last || CodeOf(err) != format.CodeSize || len(res) != 0 {
		t.Fatalf("late failure returned %v %v; want size error at %s", res, err, last)
	}
	if bad.e.pending != nil || len(bad.e.cache) != 0 {
		t.Fatal("failed query cached records")
	}
}

func BenchmarkPrefixConsumesLeaves(b *testing.B) {
	files, lang, _ := prefixFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		m := prefixMatcher(files, lang)
		if err := m.prefixed(context.Background(), "prefix", hits{}); err != nil {
			b.Fatal(err)
		}
		m.e.end(nil)
	}
}
