package search

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// These fixtures specify keys and ranges directly, without indexing or analysis.
func stagedRecord(t *testing.T, files map[string][]byte, r format.Record) format.Descriptor {
	t.Helper()
	return boundaryEncode(t, files, r)
}

func stagedEntry(d format.Descriptor, low, high string) format.DirEntry {
	return boundaryEntry(d, low, high)
}

func stagedDir(t *testing.T, files map[string][]byte, entries ...format.DirEntry) format.Descriptor {
	t.Helper()
	return stagedRecord(t, files, &format.Directory{Entries: entries})
}

func TestRouteCharacterizationRanges(t *testing.T) {
	for _, tc := range []struct {
		name, key string
		leaf      bool
		nested    bool
	}{
		{"root-low", "a", true, false},
		{"root-high", "c", true, false},
		{"nested-low", "m", true, true},
		{"nested-high", "o", true, true},
		{"nested-last", "s", true, true},
		{"root-gap", "g", false, false},
		{"nested-gap", "p", false, true},
		{"below-root", "0", false, false},
		{"above-root", "z", false, false},
		{"missing-interior-key", "b", true, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			files := map[string][]byte{}
			left := stagedRecord(t, files, boundaryLeaf("a", "c"))
			middle := stagedRecord(t, files, boundaryLeaf("m", "o"))
			right := stagedRecord(t, files, boundaryLeaf("q", "s"))
			child := stagedDir(t, files, stagedEntry(middle, "m", "o"), stagedEntry(right, "q", "s"))
			root := stagedDir(t, files, stagedEntry(left, "a", "c"), stagedEntry(child, "m", "s"))
			lang := format.LanguageRoot{Profile: "en", Postings: root}
			e := prefixMatcher(files, lang).e
			tr := tree{leaf: format.KindPostings, profile: "en"}
			r, d, err := e.route(context.Background(), root, tc.key, tr)
			wantDesc := root
			wantPaths := []string{root.Path()}
			if tc.nested {
				wantDesc = child
				wantPaths = append(wantPaths, child.Path())
			}
			if tc.leaf {
				wantDesc = left
				if tc.nested {
					wantDesc = middle
					if tc.key == "s" {
						wantDesc = right
					}
				}
				wantPaths = append(wantPaths, wantDesc.Path())
			}
			if err != nil || d != wantDesc || (r != nil) != tc.leaf {
				t.Fatalf("route %q: record %T, descriptor %+v, error %v; want leaf=%v at %+v", tc.key, r, d, err, tc.leaf, wantDesc)
			}
			if tc.leaf {
				leaf, ok := r.(*format.PostingsLeaf)
				if !ok || len(leaf.Terms) != 2 || leaf.Terms[0].Key != map[format.Descriptor]string{left: "a", middle: "m", right: "q"}[wantDesc] {
					t.Fatalf("unexpected containing leaf: %#v", r)
				}
			}
			boundaryPaths(t, e, wantPaths)
			e.end(nil)
			if tc.name == "missing-interior-key" {
				e.begin()
				tp, termErr := e.term(context.Background(), lang, "b")
				if tp != nil || termErr != nil {
					t.Fatalf("absent interior term: %v, %v", tp, termErr)
				}
				boundaryPaths(t, e, []string{root.Path(), left.Path(), root.Path(), left.Path()})
				e.end(termErr)
			}
		})
	}
}

func TestRouteCharacterizationDepth(t *testing.T) {
	for _, deepest := range []int{32, 33} {
		t.Run(fmt.Sprint(deepest), func(t *testing.T) {
			files := map[string][]byte{}
			leaf := stagedRecord(t, files, boundaryLeaf("m"))
			child := leaf
			dirs := make([]format.Descriptor, deepest+1)
			for depth := deepest; depth >= 0; depth-- {
				dirs[depth] = stagedDir(t, files, stagedEntry(child, "m", "m"))
				child = dirs[depth]
			}
			e := prefixMatcher(files, format.LanguageRoot{Profile: "en", Postings: dirs[0]}).e
			r, d, err := e.route(context.Background(), dirs[0], "m", tree{leaf: format.KindPostings, profile: "en"})
			want := make([]string, 0, 34)
			for depth := 0; depth <= 32; depth++ {
				want = append(want, dirs[depth].Path())
			}
			if deepest == 32 {
				if err != nil || d != leaf || r == nil {
					t.Fatalf("depth 32 leaf: %T, %+v, %v", r, d, err)
				}
				want = append(want, leaf.Path())
			} else {
				boundaryError(t, err, CodeInconsistent, dirs[33].Path())
				if r != nil || d != dirs[33] || !strings.Contains(err.Error(), "directory deeper than 32 levels") {
					t.Fatalf("depth 33: %T, %+v, %v", r, d, err)
				}
			}
			boundaryPaths(t, e, want)
			e.end(err)
		})
	}
}

func TestRouteCharacterizationSmallCache(t *testing.T) {
	for _, budget := range []int64{-1, 1} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			files := map[string][]byte{}
			leaf := stagedRecord(t, files, boundaryLeaf("a", "c"))
			child := stagedDir(t, files, stagedEntry(leaf, "a", "c"))
			root := stagedDir(t, files, stagedEntry(child, "a", "c"))
			e := prefixMatcher(files, format.LanguageRoot{Profile: "en", Postings: root}).e
			e.opt.CacheBytes = budget
			for i := 0; i < 2; i++ {
				r, d, err := e.route(context.Background(), root, "a", tree{leaf: format.KindPostings, profile: "en"})
				if err != nil || r == nil || d != leaf {
					t.Fatalf("route %d: %T, %+v, %v", i, r, d, err)
				}
				e.end(err)
				if s := e.CacheStats(); s.ResidentObjects != 0 || s.PendingObjects != 0 || e.cacheBytes != 0 {
					t.Fatalf("small cache retained records: %+v", s)
				}
				if i == 0 {
					e.begin()
				}
			}
			boundaryPaths(t, e, []string{root.Path(), child.Path(), leaf.Path(), root.Path(), child.Path(), leaf.Path()})
		})
	}
}

func TestRouteCharacterizationCachedContext(t *testing.T) {
	for _, resident := range []bool{false, true} {
		for _, mode := range []string{"leaf-range", "leaf-profile", "parent-range", "directory-role"} {
			t.Run(fmt.Sprintf("resident=%v/%s", resident, mode), func(t *testing.T) {
				files := map[string][]byte{}
				leaf := stagedRecord(t, files, boundaryLeaf("m", "o"))
				root := stagedDir(t, files, stagedEntry(leaf, "m", "o"))
				e := prefixMatcher(files, format.LanguageRoot{Profile: "en", Postings: root}).e
				e.opt.CacheBytes = 0
				tr := tree{leaf: format.KindPostings, profile: "en"}
				if r, d, err := e.route(context.Background(), root, "m", tr); err != nil || r == nil || d != leaf {
					t.Fatalf("warm route: %T, %+v, %v", r, d, err)
				}
				if resident {
					e.end(nil)
					e.begin()
				}
				if !resident && len(e.pending) != 2 || resident && len(e.cache) != 2 {
					t.Fatal("missing warm-cache premise")
				}
				badRoot, badDesc, code := root, leaf, CodeInconsistent
				want := []string{root.Path(), leaf.Path()}
				switch mode {
				case "leaf-range":
					badRoot = stagedDir(t, files, stagedEntry(leaf, "l", "o"))
					want = append(want, badRoot.Path())
				case "leaf-profile":
					tr.profile, code = "pt", format.CodeAnalyser
				case "parent-range":
					badRoot = stagedDir(t, files, stagedEntry(root, "l", "o"))
					badDesc = root
					want = append(want, badRoot.Path())
				case "directory-role":
					tr.leaf, badDesc = format.KindFilters, root
				}
				r, d, err := e.route(context.Background(), badRoot, "m", tr)
				boundaryError(t, err, code, badDesc.Path())
				if r != nil || d != badDesc {
					t.Fatalf("failed context: %T, %+v", r, d)
				}
				boundaryPaths(t, e, want)
				e.end(err)
				wantResidents := 0
				if resident {
					wantResidents = 2
				}
				if s := e.CacheStats(); s.PendingObjects != 0 || s.ResidentObjects != wantResidents {
					t.Fatalf("context rollback: %+v", s)
				}
			})
		}
	}
}

func TestRouteCharacterizationCorruptLeafRollback(t *testing.T) {
	files := map[string][]byte{}
	prior := stagedRecord(t, files, boundaryLeaf("z"))
	leaf := stagedRecord(t, files, boundaryLeaf("m"))
	child := stagedDir(t, files, stagedEntry(leaf, "m", "m"))
	root := stagedDir(t, files, stagedEntry(child, "m", "m"))
	e := prefixMatcher(files, format.LanguageRoot{Profile: "en", Postings: root}).e
	e.opt.CacheBytes = 0
	if _, err := e.load(context.Background(), prior, nil); err != nil {
		t.Fatal(err)
	}
	e.end(nil)
	before := e.CacheStats()
	priorNode := e.cache[prior.Digest]
	if priorNode == nil || before.ResidentObjects != 1 {
		t.Fatal("missing prior resident")
	}
	e.begin()
	bad := append([]byte(nil), files[leaf.Path()]...)
	bad[len(bad)-1] ^= 1
	files[leaf.Path()] = bad
	r, d, err := e.route(context.Background(), root, "m", tree{leaf: format.KindPostings, profile: "en"})
	boundaryError(t, err, format.CodeDigest, leaf.Path())
	if r != nil || d != leaf || len(e.pending) != 2 || e.pending[root.Digest] == nil || e.pending[child.Digest] == nil || e.pending[leaf.Digest] != nil {
		t.Fatalf("late failure: %T, %+v, pending=%d", r, d, len(e.pending))
	}
	boundaryPaths(t, e, []string{prior.Path(), root.Path(), child.Path(), leaf.Path()})
	e.end(err)
	if e.CacheStats() != before || e.cache[prior.Digest] != priorNode || e.cacheBytes != before.ResidentBytes || e.request != nil || e.pending != nil {
		t.Fatalf("rollback changed prior resident: %+v", e.CacheStats())
	}
}

type routeLimitFetcher struct {
	MapFetcher
	limits []int64
}

func (f *routeLimitFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	f.limits = append(f.limits, limit)
	return f.MapFetcher.Fetch(ctx, path, limit)
}

func TestRouteCharacterizationZeroRoot(t *testing.T) {
	for _, present := range []bool{false, true} {
		t.Run(fmt.Sprintf("present=%v", present), func(t *testing.T) {
			files := map[string][]byte{}
			if present {
				files["objects/.cbor.gz"] = []byte{}
			}
			lang := format.LanguageRoot{Profile: "en"}
			e := prefixMatcher(files, lang).e
			f := &routeLimitFetcher{MapFetcher: MapFetcher{Files: files}}
			e.fetcher = f
			if tp, err := e.term(context.Background(), lang, "m"); tp != nil || err != nil || len(f.Requests) != 0 {
				t.Fatalf("zero term guard: %v, %v, paths %v", tp, err, f.Requests)
			}
			r, d, err := e.route(context.Background(), format.Descriptor{}, "m", tree{leaf: format.KindPostings, profile: "en"})
			code := CodeFetch
			if present {
				code = format.CodeDescriptor
			}
			boundaryError(t, err, code, "objects/.cbor.gz")
			if r != nil || d != (format.Descriptor{}) || len(f.Requests) != 1 || f.Requests[0] != "objects/.cbor.gz" || len(f.limits) != 1 || f.limits[0] != 0 {
				t.Fatalf("direct zero route: %T, %+v, paths %v, limits %v", r, d, f.Requests, f.limits)
			}
			if !present && !errors.Is(err, fs.ErrNotExist) {
				t.Fatalf("lost missing-object cause: %v", err)
			}
			e.end(err)
			if e.cacheBytes != 0 || len(e.cache) != 0 || e.request != nil {
				t.Fatal("zero route retained state")
			}
		})
	}
}
