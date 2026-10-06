package search

import (
	"context"
	"gitea.local/rcarmo/tsuri/format"
	"testing"
)

func TestQueryStatsVerifyRejectsDifferentLengths(t *testing.T) {
	files, _ := loadingGeneration(t)
	ctx := context.Background()
	e, err := Open(ctx, &MapFetcher{Files: files})
	if err != nil {
		t.Fatal(err)
	}
	l, _ := e.manifest.Language("en")
	var rewrite func(format.Descriptor) format.Descriptor
	rewrite = func(d format.Descriptor) format.Descriptor {
		r, err := format.DecodeRecord(d, files[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		if dir, ok := r.(*format.Directory); ok {
			for i := range dir.Entries {
				n := rewrite(dir.Entries[i].Descriptor())
				dir.Entries[i].Digest = n.Digest
				dir.Entries[i].StoredSize = n.StoredSize
				dir.Entries[i].DecodedSize = n.DecodedSize
			}
		} else {
			r.(*format.QueryStats).WordCounts[0]++
		}
		b, n, err := format.Encode(r)
		if err != nil {
			t.Fatal(err)
		}
		files[n.Path()] = b
		return n
	}
	changed := rewrite(*l.QueryStats)
	// Use a private decoded manifest to isolate closure validation from digests.
	e.manifest.Languages[0].QueryStats = &changed
	if paths, err := e.verify(ctx); err == nil || paths != nil {
		t.Fatalf("accepted wrong stats lengths: %v %v", paths, err)
	}
	if len(e.cache) != 0 || e.pending != nil {
		t.Fatal("failed verify admitted stats")
	}
}
