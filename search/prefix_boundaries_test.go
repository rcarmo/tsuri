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

func boundaryLeaf(keys ...string) *format.PostingsLeaf {
	l := &format.PostingsLeaf{Analyser: analysis.AnalyserVersion, Profile: "en"}
	for _, key := range keys {
		l.Terms = append(l.Terms, format.TermPostings{Key: key, Surfaces: []string{key}, Docs: []format.DocPosting{
			{DocDelta: 7, WordCount: 1, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}},
		}})
	}
	return l
}

func boundaryEncode(t *testing.T, files map[string][]byte, r format.Record) format.Descriptor {
	t.Helper()
	b, d, err := format.Encode(r)
	if err != nil {
		t.Fatal(err)
	}
	files[d.Path()] = b
	return d
}

func boundaryEntry(d format.Descriptor, low, high string) format.DirEntry {
	return format.DirEntry{Low: low, High: high, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
}

func boundaryError(t *testing.T, err error, code format.Code, path string) {
	t.Helper()
	var se *Error
	if !errors.As(err, &se) || CodeOf(err) != code || se.Code != code || se.Path != path {
		t.Fatalf("error %v; want %s at %s", err, code, path)
	}
}

func boundaryPaths(t *testing.T, e *Engine, want []string) {
	t.Helper()
	got := e.fetcher.(*MapFetcher).Requests
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("fetch paths %v; want %v", got, want)
	}
}

func boundaryRollback(t *testing.T, e *Engine, err error) {
	t.Helper()
	if s := e.CacheStats(); s.PendingObjects == 0 || s.PendingBytes == 0 {
		t.Fatal("fixture retained no pending records before failure")
	}
	e.end(err)
	s := e.CacheStats()
	if s.PendingObjects != 0 || s.PendingBytes != 0 || s.ResidentObjects != 0 || s.ResidentBytes != 0 || e.cacheBytes != 0 {
		t.Fatalf("failed request retained cache: %+v, bytes %d", s, e.cacheBytes)
	}
}

func TestPrefixCachedContextChecks(t *testing.T) {
	for _, resident := range []bool{false, true} {
		for _, mode := range []string{"directory-range", "directory-tree", "leaf-range", "leaf-profile", "leaf-tree"} {
			t.Run(fmt.Sprintf("resident=%v/%s", resident, mode), func(t *testing.T) {
				files := map[string][]byte{}
				leaf := boundaryEncode(t, files, boundaryLeaf("pre", "prefix"))
				en := boundaryEntry(leaf, "pre", "prefix")
				dir := boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{en}})
				e := prefixMatcher(files, format.LanguageRoot{Profile: "en", Postings: dir}).e
				e.opt.CacheBytes = 0
				tr := tree{leaf: format.KindPostings, profile: "en"}
				d := leaf
				good := e.checkLeaf(tr, en)
				bad := good
				code := CodeInconsistent
				switch mode {
				case "directory-range":
					d, good = dir, e.checkDir(tr, nil)
					parent := boundaryEntry(dir, "pa", "prefix")
					bad = e.checkDir(tr, &parent)
				case "directory-tree":
					d, good = dir, e.checkDir(tr, nil)
					bad = e.checkDir(tree{leaf: format.KindDocValues}, nil)
				case "leaf-range":
					wrong := en
					wrong.High = "prf"
					bad = e.checkLeaf(tr, wrong)
				case "leaf-profile":
					bad = e.checkLeaf(tree{leaf: format.KindPostings, profile: "pt"}, en)
					code = format.CodeAnalyser
				case "leaf-tree":
					bad = e.checkLeaf(tree{leaf: format.KindDocValues}, en)
				}
				if _, err := e.load(context.Background(), d, good); err != nil {
					t.Fatal(err)
				}
				if resident {
					e.end(nil)
					e.begin()
				}
				before := e.CacheStats()
				if resident && before.ResidentObjects != 1 || !resident && before.PendingObjects != 1 {
					t.Fatalf("missing cached premise: %+v", before)
				}
				r, slot, err := e.lookupRecord(context.Background(), d, bad)
				boundaryError(t, err, code, d.Path())
				if r != nil || slot != nil || e.CacheStats() != before {
					t.Fatal("failed cache context returned a record/slot or changed retention")
				}
				boundaryPaths(t, e, []string{d.Path()})
				e.end(err)
				s := e.CacheStats()
				if s.PendingObjects != 0 || s.PendingBytes != 0 || resident && s.ResidentObjects != 1 || !resident && e.cacheBytes != 0 {
					t.Fatalf("context failure cache state: %+v", s)
				}
			})
		}
	}
}

func TestPrefixEncodedContextMismatch(t *testing.T) {
	for _, mode := range []string{"directory-low", "directory-high", "leaf-low", "leaf-high", "profile"} {
		t.Run(mode, func(t *testing.T) {
			files := map[string][]byte{}
			leaf := boundaryLeaf("pre", "prefix")
			if mode == "profile" {
				leaf.Profile = "pt"
			}
			ld := boundaryEncode(t, files, leaf)
			en := boundaryEntry(ld, "pre", "prefix")
			bad := ld
			code := CodeInconsistent
			want := []string{}
			if mode == "leaf-low" {
				en.Low = "pa"
			} else if mode == "leaf-high" {
				en.High = "prf"
			} else if mode == "profile" {
				code = format.CodeAnalyser
			} else {
				child := boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{en}})
				en = boundaryEntry(child, "pre", "prefix")
				if mode == "directory-low" {
					en.Low = "pa"
				} else {
					en.High = "prf"
				}
				bad = child
			}
			root := boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{en}})
			lang := format.LanguageRoot{Profile: "en", Postings: root}
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = 0
			calls := 0
			err := e.visitPrefixTerms(context.Background(), lang, "pre", func(*format.TermPostings) error { calls++; return nil })
			boundaryError(t, err, code, bad.Path())
			want = append(want, root.Path(), bad.Path())
			boundaryPaths(t, e, want)
			if calls != 0 || e.pending[bad.Digest] != nil {
				t.Fatal("invalid context delivered or retained the failing record")
			}
			boundaryRollback(t, e, err)
		})
	}
}

func TestPrefixDirectoryDepthBoundary(t *testing.T) {
	for _, deepest := range []int{16, 17} {
		t.Run(fmt.Sprint(deepest), func(t *testing.T) {
			files := map[string][]byte{}
			leaf := boundaryEncode(t, files, boundaryLeaf("pre"))
			child := leaf
			dirs := make([]format.Descriptor, deepest+1)
			for depth := deepest; depth >= 0; depth-- {
				dirs[depth] = boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{boundaryEntry(child, "pre", "pre")}})
				child = dirs[depth]
			}
			lang := format.LanguageRoot{Profile: "en", Postings: dirs[0]}
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = 0
			var keys []string
			err := e.visitPrefixTerms(context.Background(), lang, "pre", func(tp *format.TermPostings) error { keys = append(keys, tp.Key); return nil })
			var want []string
			for depth := 0; depth <= 16; depth++ {
				want = append(want, dirs[depth].Path())
			}
			if deepest == 16 {
				if err != nil || !reflect.DeepEqual(keys, []string{"pre"}) {
					t.Fatalf("depth 16: keys %v, error %v", keys, err)
				}
				want = append(want, leaf.Path())
				e.end(nil)
			} else {
				boundaryError(t, err, CodeInconsistent, dirs[17].Path())
				if len(keys) != 0 {
					t.Fatalf("depth 17 delivered terms %v", keys)
				}
				boundaryRollback(t, e, err)
			}
			boundaryPaths(t, e, want)
		})
	}
}

// The first and last selected leaves cross the lower and upper prefix bounds.
func boundaryPrefixFixture(t *testing.T) (map[string][]byte, format.LanguageRoot, []string) {
	t.Helper()
	files := map[string][]byte{}
	before := boundaryEncode(t, files, boundaryLeaf("a"))
	first := boundaryEncode(t, files, boundaryLeaf("pa", "pre", "prefix", "presto"))
	last := boundaryEncode(t, files, boundaryLeaf("pretzel", "prf"))
	after := boundaryEncode(t, files, boundaryLeaf("z"))
	left := boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{boundaryEntry(first, "pa", "presto")}})
	right := boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{boundaryEntry(last, "pretzel", "prf")}})
	root := boundaryEncode(t, files, &format.Directory{Entries: []format.DirEntry{
		boundaryEntry(before, "a", "a"), boundaryEntry(left, "pa", "presto"),
		boundaryEntry(right, "pretzel", "prf"), boundaryEntry(after, "z", "z"),
	}})
	return files, format.LanguageRoot{Profile: "en", Postings: root}, []string{root.Path(), left.Path(), first.Path(), right.Path(), last.Path()}
}

func TestPrefixSelectedTermsAndPaths(t *testing.T) {
	for _, mode := range []string{"mixed", "in-leaf-gap", "directory-gap", "no-match", "zero-root"} {
		t.Run(mode, func(t *testing.T) {
			files, lang, paths := boundaryPrefixFixture(t)
			prefix := "pre"
			wantKeys := []string{"pre", "prefix", "presto", "pretzel"}
			wantPaths := paths
			switch mode {
			case "in-leaf-gap":
				prefix, wantKeys, wantPaths = "pb", nil, paths[:3]
			case "directory-gap":
				prefix, wantKeys, wantPaths = "px", nil, paths[:1]
			case "no-match":
				prefix, wantKeys, wantPaths = "zz", nil, paths[:1]
			case "zero-root":
				lang.Postings = format.Descriptor{}
				wantKeys, wantPaths = nil, nil
			}
			e := prefixMatcher(files, lang).e
			var keys []string
			err := e.visitPrefixTerms(context.Background(), lang, prefix, func(tp *format.TermPostings) error { keys = append(keys, tp.Key); return nil })
			if err != nil || !reflect.DeepEqual(keys, wantKeys) {
				t.Fatalf("terms %v, error %v; want %v", keys, err, wantKeys)
			}
			boundaryPaths(t, e, wantPaths)
			e.end(nil)
		})
	}
}

func TestPrefixCancellationBoundaries(t *testing.T) {
	for _, mode := range []string{"waiting-child", "ready-leaf", "callback"} {
		t.Run(mode, func(t *testing.T) {
			files, lang, paths := boundaryPrefixFixture(t)
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = 0
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			var err error
			if mode == "callback" {
				var keys []string
				err = e.visitPrefixTerms(ctx, lang, "pre", func(tp *format.TermPostings) error {
					keys = append(keys, tp.Key)
					cancel()
					return nil
				})
				if !reflect.DeepEqual(keys, []string{"pre"}) {
					t.Fatalf("callbacks after cancellation: %v", keys)
				}
				boundaryPaths(t, e, paths[:3])
			} else {
				c := newPrefixCursor(e, lang, "pre")
				defer c.close()
				fetches := 1
				if mode == "ready-leaf" {
					fetches = 3
				}
				for i := 0; i < fetches; i++ {
					s, nextErr := c.next(ctx)
					if nextErr != nil || s.Need == nil || s.Need.Desc.Path() != paths[i] {
						t.Fatalf("need %d: %+v, %v", i, s, nextErr)
					}
					n := *s.Need
					b, fetchErr := e.fetcher.Fetch(ctx, n.Desc.Path(), int64(n.Desc.StoredSize))
					if err := c.supply(ctx, n, b, fetchErr); err != nil {
						t.Fatal(err)
					}
				}
				if mode == "waiting-child" {
					s, nextErr := c.next(ctx)
					if nextErr != nil || s.Need == nil || s.Need.Desc.Path() != paths[1] {
						t.Fatalf("missing child wait: %+v, %v", s, nextErr)
					}
				} else if _, ok := c.ready.(*format.PostingsLeaf); !ok {
					t.Fatal("fixture has no ready leaf")
				}
				cancel()
				s, nextErr := c.next(ctx)
				err = nextErr
				if s.Need != nil || s.Leaf != nil || s.Done || c.waiting != nil || c.ready != nil || len(c.frames) != 0 {
					t.Fatal("cancelled advance delivered work or retained traversal records")
				}
				if _, again := c.next(context.Background()); again != err {
					t.Fatal("cancellation is not terminal")
				}
				boundaryPaths(t, e, paths[:fetches])
			}
			boundaryError(t, err, CodeFetch, lang.Postings.Path())
			if !errors.Is(err, context.Canceled) {
				t.Fatalf("lost cancellation cause: %v", err)
			}
			boundaryRollback(t, e, err)
		})
	}
}
