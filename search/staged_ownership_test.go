package search

import (
	"context"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func assertCacheOwnership(t *testing.T, e *Engine) {
	t.Helper()
	seen := map[*cached]bool{}
	var bytes int64
	var prev *cached
	for c := e.oldest; c != nil; c = c.newer {
		if seen[c] || c.older != prev {
			t.Fatal("A-SC026-012 invalid LRU links")
		}
		seen[c] = true
		owner := e.cache[c.desc.Digest]
		if c.pending {
			owner = e.pending[c.desc.Digest]
		}
		if owner != c {
			t.Fatal("A-SC026-012 cache node has no matching map owner")
		}
		bytes += c.bytes
		prev = c
	}
	stats := e.CacheStats()
	if prev != e.newest || len(seen) != len(e.cache)+len(e.pending) || bytes != e.cacheBytes || bytes != stats.ResidentBytes+stats.PendingBytes {
		t.Fatalf("A-SC026-012 cache accounting: nodes=%d bytes=%d recorded=%d stats=%+v", len(seen), bytes, e.cacheBytes, stats)
	}
}

func requireStagedError(t *testing.T, err error, code format.Code, path string) {
	t.Helper()
	var se *Error
	if !errors.As(err, &se) || se.Code != code || se.Path != path {
		t.Fatalf("error=%v; want %s at %s", err, code, path)
	}
}

func firstNeed(t *testing.T, c *prefixCursor) recordNeed {
	t.Helper()
	s, err := c.next(context.Background())
	if err != nil || s.Need == nil {
		t.Fatalf("need: %+v %v", s, err)
	}
	return *s.Need
}

func TestStagedCrossRequestSupply(t *testing.T) {
	for _, reset := range []bool{false, true} {
		t.Run(map[bool]string{false: "end", true: "reset"}[reset], func(t *testing.T) {
			files, lang, _ := prefixFixture(t)
			e := prefixMatcher(files, lang).e
			a := newPrefixCursor(e, lang, "prefix")
			defer a.close()
			old := firstNeed(t, a)
			if reset {
				e.resetCache()
			} else {
				e.end(nil)
			}
			e.begin()
			b := newPrefixCursor(e, lang, "prefix")
			defer b.close()
			current := firstNeed(t, b)
			if current.Desc != old.Desc {
				t.Fatal("fixture must request the same object")
			}
			err := b.supply(context.Background(), old, files[old.Desc.Path()], nil)
			requireStagedError(t, err, CodeInconsistent, lang.Postings.Path())
			if _, again := b.next(context.Background()); again != err {
				t.Fatal("stale response error changed")
			}
			e.end(err)
			assertCacheOwnership(t, e)
		})
	}
}

func TestStagedOverlappingSupply(t *testing.T) {
	for _, rollback := range []bool{false, true} {
		t.Run(map[bool]string{false: "commit", true: "rollback"}[rollback], func(t *testing.T) {
			files, lang, _ := prefixFixture(t)
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = 1 << 20
			a, b := newPrefixCursor(e, lang, "prefix"), newPrefixCursor(e, lang, "prefix")
			defer a.close()
			defer b.close()
			na, nb := firstNeed(t, a), firstNeed(t, b)
			if na.Token == nb.Token || na.Desc != nb.Desc {
				t.Fatal("overlapping fixture needs must be distinct tokens for one descriptor")
			}
			for _, pair := range []struct {
				c *prefixCursor
				n recordNeed
			}{{a, na}, {b, nb}} {
				if err := pair.c.supply(context.Background(), pair.n, files[pair.n.Desc.Path()], nil); err != nil {
					t.Fatal(err)
				}
			}
			assertCacheOwnership(t, e)
			if e.CacheStats().PendingObjects != 1 || e.CacheStats().PendingBytes == 0 {
				t.Fatal("expected exactly one retained object")
			}
			var endErr error
			if rollback {
				endErr = errors.New("later failure")
			}
			e.end(endErr)
			assertCacheOwnership(t, e)
			if rollback {
				if e.cacheBytes != 0 {
					t.Fatal("rollback retained an object")
				}
			} else {
				if !e.Cached(na.Desc.Digest) {
					t.Fatal("commit lost object")
				}
				e.removeCached(e.oldest)
				assertCacheOwnership(t, e)
				if e.cacheBytes != 0 {
					t.Fatal("eviction retained an object")
				}
			}
		})
	}
}

func TestStagedRequestTeardown(t *testing.T) {
	for _, mode := range []string{"success", "failure", "replace", "reset"} {
		t.Run(mode, func(t *testing.T) {
			files, lang, _ := prefixFixture(t)
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = 1 << 20
			root, err := e.load(context.Background(), lang.Postings, e.checkDir(tree{leaf: format.KindPostings}, nil))
			if err != nil {
				t.Fatal(err)
			}
			e.end(nil)
			e.begin()
			leaf := root.(*format.Directory).Entries[0].Descriptor()
			if _, err := e.load(context.Background(), leaf, nil); err != nil {
				t.Fatal(err)
			}
			if e.CacheStats().PendingObjects != 1 {
				t.Fatal("missing pending premise")
			}
			missing := root.(*format.Directory).Entries[1].Descriptor()
			_, slot, err := e.lookupRecord(context.Background(), missing, func(format.Record) error { return nil })
			if err != nil || slot == nil {
				t.Fatal("missing slot", err)
			}
			old := e.request
			if len(old.descriptors) == 0 {
				t.Fatal("missing history premise")
			}
			switch mode {
			case "success":
				e.end(nil)
			case "failure":
				e.end(errors.New("failed request"))
			case "replace":
				e.begin()
			case "reset":
				e.resetCache()
			}
			if old.descriptors != nil {
				t.Error("A-SC026-012 ended request retains descriptor history")
			}
			assertCacheOwnership(t, e)
			if mode != "reset" && !e.Cached(lang.Postings.Digest) {
				t.Fatal("lost prior resident")
			}
			if mode != "success" && e.Cached(leaf.Digest) {
				t.Fatal("failed pending object committed")
			}
			if len(e.pending) != 0 {
				t.Fatal("replacement inherited pending objects")
			}
			_, err = slot.accept(context.Background(), files[missing.Path()], nil)
			requireStagedError(t, err, CodeInconsistent, missing.Path())
			if slot.check != nil {
				t.Fatal("stale slot retained context closure")
			}
			if mode == "replace" {
				e.end(nil)
			}
		})
	}
}

func TestStagedOverlappingSlotValidation(t *testing.T) {
	for _, mode := range []string{"corrupt", "context"} {
		t.Run(mode, func(t *testing.T) {
			files, lang, _ := prefixFixture(t)
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = 1 << 20
			d := lang.Postings
			_, a, err := e.lookupRecord(context.Background(), d, nil)
			if err != nil || a == nil {
				t.Fatal("first slot", err)
			}
			check := func(format.Record) error { return nil }
			if mode == "context" {
				check = func(format.Record) error { return errInconsistent }
			}
			_, b, err := e.lookupRecord(context.Background(), d, check)
			if err != nil || b == nil {
				t.Fatal("second slot", err)
			}
			if _, err := a.accept(context.Background(), files[d.Path()], nil); err != nil {
				t.Fatal(err)
			}
			payload := append([]byte(nil), files[d.Path()]...)
			code := CodeInconsistent
			if mode == "corrupt" {
				payload[len(payload)-1] ^= 1
				code = format.CodeDigest
			}
			_, err = b.accept(context.Background(), payload, nil)
			requireStagedError(t, err, code, d.Path())
			assertCacheOwnership(t, e)
			e.end(err)
			assertCacheOwnership(t, e)
			if e.cacheBytes != 0 {
				t.Fatal("failed slots retained cache")
			}
		})
	}
}
