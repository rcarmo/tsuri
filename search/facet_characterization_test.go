package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// The root contains a leaf followed by a child with two leaves. Ranges and
// memberships are hand-authored; Docs hold deltas for IDs 7 and 0xffffffff.
func facetBaseline(t *testing.T) (*Engine, format.LanguageRoot, map[string][]byte, []format.Descriptor) {
	t.Helper()
	files := map[string][]byte{}
	left := boundaryEncode(t, files, &format.FilterLeaf{Memberships: []format.FilterMembership{
		{Field: "author", Value: "ada", Docs: []uint32{7}},
		{Field: "author", Value: "zoe", Docs: []uint32{0xffffffff}},
	}})
	middle := boundaryEncode(t, files, &format.FilterLeaf{Memberships: []format.FilterMembership{
		{Field: "tag", Value: "a", Docs: []uint32{7, 0xfffffff8}},
		{Field: "tag", Value: "b", Docs: []uint32{0xffffffff}},
	}})
	last := boundaryEncode(t, files, &format.FilterLeaf{Memberships: []format.FilterMembership{
		{Field: "tag", Value: "y", Docs: []uint32{0xffffffff}},
		{Field: "tag", Value: "z", Docs: []uint32{7}},
	}})
	child := stagedDir(t, files, stagedEntry(middle, "tag\x00a", "tag\x00b"), stagedEntry(last, "tag\x00y", "tag\x00z"))
	root := stagedDir(t, files, stagedEntry(left, "author\x00ada", "author\x00zoe"), stagedEntry(child, "tag\x00a", "tag\x00z"))
	lang := format.LanguageRoot{Profile: "en", Filters: &root}
	return prefixMatcher(files, lang).e, lang, files, []format.Descriptor{root, left, child, middle, last}
}

type facetRow struct {
	key string
	ids []uint32
}

// Expected rows use absolute IDs, independently of fixture delta encoding.
func facetExpectedRows() []facetRow {
	return []facetRow{
		{"author\x00ada", []uint32{7}},
		{"author\x00zoe", []uint32{0xffffffff}},
		{"tag\x00a", []uint32{7, 0xffffffff}},
		{"tag\x00b", []uint32{0xffffffff}},
		{"tag\x00y", []uint32{0xffffffff}},
		{"tag\x00z", []uint32{7}},
	}
}

func TestFacetCharacterizationMembershipOrderAndFailure(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(fmt.Sprint(fail), func(t *testing.T) {
			e, lang, _, ds := facetBaseline(t)
			defer e.end(nil)
			sentinel := errors.New("membership callback failed")
			var delivered []facetRow
			calls := 0
			err := e.eachMembership(context.Background(), lang, func(m format.FilterMembership) error {
				calls++
				if fail && m.Field == "tag" && m.Value == "b" {
					return sentinel
				}
				delivered = append(delivered, facetRow{m.Field + "\x00" + m.Value, m.IDs()})
				return nil
			})
			want, wantCalls := facetExpectedRows(), 6
			paths := []string{ds[0].Path(), ds[1].Path(), ds[2].Path(), ds[3].Path()}
			if fail {
				want, wantCalls = want[:3], 4
				if err != sentinel {
					t.Fatalf("callback error %v; want exact sentinel", err)
				}
			} else {
				paths = append(paths, ds[4].Path())
				if err != nil {
					t.Fatal(err)
				}
			}
			if calls != wantCalls || !reflect.DeepEqual(delivered, want) {
				t.Fatalf("callbacks %d, rows %v; want %d, %v", calls, delivered, wantCalls, want)
			}
			boundaryPaths(t, e, paths)
		})
	}
}

func TestFacetCharacterizationCounts(t *testing.T) {
	for _, tc := range []struct {
		name string
		in   func(uint32) bool
		want map[string]map[string]int
	}{
		{"selected", func(id uint32) bool { return id == 7 }, map[string]map[string]int{
			"author": {"ada": 1, "zoe": 0}, "tag": {"a": 1, "b": 0, "y": 0, "z": 1},
		}},
		{"empty", func(uint32) bool { return false }, map[string]map[string]int{
			"author": {"ada": 0, "zoe": 0}, "tag": {"a": 0, "b": 0, "y": 0, "z": 0},
		}},
		{"all-profile", func(uint32) bool { return true }, map[string]map[string]int{
			"author": {"ada": 1, "zoe": 1}, "tag": {"a": 2, "b": 1, "y": 1, "z": 1},
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, lang, _, ds := facetBaseline(t)
			defer e.end(nil)
			got, err := e.filterCounts(context.Background(), lang, tc.in)
			if err != nil || !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("counts %v, %v; want %v", got, err, tc.want)
			}
			boundaryPaths(t, e, []string{ds[0].Path(), ds[1].Path(), ds[2].Path(), ds[3].Path(), ds[4].Path()})
		})
	}
}

func TestFacetCharacterizationLateCorruption(t *testing.T) {
	e, lang, files, ds := facetBaseline(t)
	defer e.end(nil)
	bad := append([]byte(nil), files[ds[4].Path()]...)
	bad[len(bad)-1] ^= 1 // Same size, wrong digest, after four valid memberships.
	files[ds[4].Path()] = bad
	var seen []uint32
	got, err := e.filterCounts(context.Background(), lang, func(id uint32) bool {
		seen = append(seen, id)
		return true
	})
	boundaryError(t, err, format.CodeDigest, ds[4].Path())
	if got != nil || !reflect.DeepEqual(seen, []uint32{7, 0xffffffff, 7, 0xffffffff, 0xffffffff}) {
		t.Fatalf("partial counts %v, predicate IDs %v", got, seen)
	}
	boundaryPaths(t, e, []string{ds[0].Path(), ds[1].Path(), ds[2].Path(), ds[3].Path(), ds[4].Path()})
}

func TestFacetCharacterizationAbsentRoot(t *testing.T) {
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	ctx := filterNoErrContext{cancelled} // Err panics even if its result is ignored.
	var e *Engine                        // No engine or request is needed when the root is absent.
	lang := format.LanguageRoot{Profile: "en"}
	if err := e.eachMembership(ctx, lang, func(format.FilterMembership) error {
		t.Fatal("absent root delivered membership")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	got, err := e.filterCounts(ctx, lang, func(uint32) bool {
		t.Fatal("absent root called predicate")
		return false
	})
	if err != nil || got == nil || len(got) != 0 {
		t.Fatalf("absent-root counts %v, %v", got, err)
	}
}

func TestFacetCharacterizationCancellationAfterLastAcceptance(t *testing.T) {
	e, lang, _, ds := facetBaseline(t)
	defer e.end(nil)
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	ctx := &routeCancelCheckpoint{Context: base, cancel: cancel}
	fetcher := &routeCancelFetcher{MapFetcher: e.fetcher.(*MapFetcher), ctx: ctx, path: ds[4].Path()}
	e.fetcher = fetcher
	// The native walk has no callback checkpoint after the last accepted leaf.
	got, err := e.filterCounts(ctx, lang, func(uint32) bool { return true })
	want := map[string]map[string]int{
		"author": {"ada": 1, "zoe": 1}, "tag": {"a": 2, "b": 1, "y": 1, "z": 1},
	}
	if base.Err() != context.Canceled || err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("last acceptance: context %v, counts %v, error %v", base.Err(), got, err)
	}
	paths := []string{ds[0].Path(), ds[1].Path(), ds[2].Path(), ds[3].Path(), ds[4].Path()}
	if !reflect.DeepEqual(fetcher.Requests, paths) {
		t.Fatalf("fetch paths %v; want %v", fetcher.Requests, paths)
	}
}

func TestFacetCharacterizationDepth(t *testing.T) {
	for _, deepest := range []int{16, 17} {
		t.Run(fmt.Sprint(deepest), func(t *testing.T) {
			files := map[string][]byte{}
			leaf := boundaryEncode(t, files, &format.FilterLeaf{Memberships: []format.FilterMembership{
				{Field: "tag", Value: "a", Docs: []uint32{7}},
			}})
			child := leaf
			dirs := make([]format.Descriptor, deepest+1)
			for depth := deepest; depth >= 0; depth-- {
				dirs[depth] = stagedDir(t, files, stagedEntry(child, "tag\x00a", "tag\x00a"))
				child = dirs[depth]
			}
			lang := format.LanguageRoot{Profile: "en", Filters: &dirs[0]}
			e := prefixMatcher(files, lang).e
			defer e.end(nil)
			got, err := e.filterCounts(context.Background(), lang, func(uint32) bool { return true })
			var paths []string
			for depth := 0; depth <= 16; depth++ {
				paths = append(paths, dirs[depth].Path())
			}
			if deepest == 16 {
				if err != nil || !reflect.DeepEqual(got, map[string]map[string]int{"tag": {"a": 1}}) {
					t.Fatalf("depth 16 counts %v, %v", got, err)
				}
				paths = append(paths, leaf.Path())
			} else {
				boundaryError(t, err, CodeInconsistent, dirs[17].Path())
				if got != nil {
					t.Fatalf("depth 17 returned counts %v", got)
				}
			}
			boundaryPaths(t, e, paths)
		})
	}
}
