package search

import (
	"context"
	"gitea.local/rcarmo/tsuri/format"
	"testing"
)

func TestRequestDescriptorsSurviveEviction(t *testing.T) {
	for _, budget := range []int64{-1, 1, 2048} {
		t.Run(fmtBudget(budget), func(t *testing.T) {
			files, lang, _ := prefixFixture(t)
			m := prefixMatcher(files, lang)
			e := m.e
			e.opt.CacheBytes = budget
			root, err := format.DecodeRecord(lang.Postings, files[lang.Postings.Path()])
			if err != nil {
				t.Fatal(err)
			}
			entry := root.(*format.Directory).Entries[0]
			d := entry.Descriptor()
			if _, err := e.load(context.Background(), d, e.checkLeaf(tree{leaf: format.KindPostings, profile: "en"}, entry)); err != nil {
				t.Fatal(err)
			}
			if c := e.pending[d.Digest]; c != nil {
				e.removeCached(c)
			}
			bad := d
			bad.StoredSize++
			wrongKind, wrongDecoded := d, d
			wrongKind.Kind = format.KindDirectory
			wrongDecoded.DecodedSize++
			fetched := len(e.fetcher.(*MapFetcher).Requests)
			for _, conflicting := range []format.Descriptor{bad, wrongKind, wrongDecoded} {
				_, err := e.load(context.Background(), conflicting, nil)
				requireStagedError(t, err, format.CodeDescriptor, d.Path())
				if len(e.fetcher.(*MapFetcher).Requests) != fetched {
					t.Fatal("A-SC026-011 conflicting descriptor fetched")
				}
			}
			e.end(nil)
			e.begin()
			if _, err := e.load(context.Background(), bad, nil); CodeOf(err) != format.CodeSize {
				t.Fatalf("request history leaked: %v", err)
			}
			e.end(nil)
		})
	}
}

func fmtBudget(n int64) string {
	if n < 0 {
		return "disabled"
	}
	if n == 1 {
		return "one-byte"
	}
	return "evicted"
}
