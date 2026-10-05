package search

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// Deliberately small, hand-specified records: no indexer or native route driver.
func routeCursorFixture(t *testing.T) (map[string][]byte, format.LanguageRoot, []format.Descriptor) {
	t.Helper()
	files := map[string][]byte{}
	leaf := stagedRecord(t, files, boundaryLeaf("m", "o"))
	child := stagedDir(t, files, stagedEntry(leaf, "m", "o"))
	root := stagedDir(t, files, stagedEntry(child, "m", "o"))
	return files, format.LanguageRoot{Profile: "en", Postings: root}, []format.Descriptor{root, child, leaf}
}

func routeCursorNeed(t *testing.T, c *routeCursor, d format.Descriptor) recordNeed {
	t.Helper()
	s, err := c.next(context.Background())
	if err != nil || s.Need == nil || s.Need.Desc != d || s.Need.Token == 0 || s.Record != nil || s.Done {
		t.Fatalf("need at %+v: %+v, %v", d, s, err)
	}
	return *s.Need
}

func routeCursorCleared(t *testing.T, c *routeCursor) {
	t.Helper()
	if !c.done || c.waiting != nil || c.ready != nil || c.parent != (format.DirEntry{}) {
		t.Fatalf("cursor retained traversal state: done=%v waiting=%v ready=%T parent=%+v", c.done, c.waiting != nil, c.ready, c.parent)
	}
}

func routeCursorSticky(t *testing.T, c *routeCursor, n recordNeed, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("missing terminal error")
	}
	if again := c.supply(context.Background(), n, nil, nil); again != err {
		t.Fatalf("supply changed terminal error: %v -> %v", err, again)
	}
	if _, again := c.next(context.Background()); again != err {
		t.Fatalf("next changed terminal error: %v -> %v", err, again)
	}
	routeCursorCleared(t, c)
}

func TestRouteCursorNeedOrderAndCompletion(t *testing.T) {
	for _, budget := range []int64{-1, 1} {
		t.Run(fmt.Sprint(budget), func(t *testing.T) {
			files, lang, ds := routeCursorFixture(t)
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = budget
			owner := e.request
			c := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
			defer c.close()
			var last uint64
			for _, d := range ds {
				n := routeCursorNeed(t, c, d)
				if n.Token <= last {
					t.Fatal("token did not advance")
				}
				last = n.Token
				a, err := c.next(context.Background())
				b, err2 := c.next(context.Background())
				if err != nil || err2 != nil || a.Need == nil || b.Need == nil || a.Need == b.Need || *a.Need != n || *b.Need != n {
					t.Fatal("outstanding need was not a stable fresh copy")
				}
				a.Need.Token++
				a.Need.Desc.StoredSize++
				if again := routeCursorNeed(t, c, d); again != n {
					t.Fatal("caller mutation changed cursor need")
				}
				if err := c.supply(context.Background(), n, files[d.Path()], nil); err != nil {
					t.Fatal(err)
				}
				if c.waiting != nil || c.ready == nil {
					t.Fatal("supply did not release slot and stage record")
				}
			}
			s, err := c.next(context.Background())
			leaf, ok := s.Record.(*format.PostingsLeaf)
			if err != nil || !ok || len(leaf.Terms) != 2 || leaf.Terms[0].Key != "m" || s.Desc != ds[2] || s.Need != nil || s.Done {
				t.Fatalf("single routed record: %+v, %v", s, err)
			}
			routeCursorCleared(t, c)
			for i := 0; i < 2; i++ {
				s, err = c.next(context.Background())
				if err != nil || !s.Done || s.Record != nil || s.Need != nil {
					t.Fatalf("completion repeated record: %+v, %v", s, err)
				}
			}
			if e.request != owner || e.pending == nil || len(e.cache) != 0 {
				t.Fatal("cursor ended or committed outer request")
			}
			if len(e.fetcher.(*MapFetcher).Requests) != 0 {
				t.Fatal("staged cursor eagerly fetched")
			}
			e.end(nil)
			if stats := e.CacheStats(); stats.ResidentObjects != 0 || stats.PendingObjects != 0 {
				t.Fatalf("small cache retained records: %+v", stats)
			}
		})
	}
}

func TestRouteCursorCopiesParentAndCloses(t *testing.T) {
	files, lang, ds := routeCursorFixture(t)
	e := prefixMatcher(files, lang).e
	c := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
	n := routeCursorNeed(t, c, ds[0])
	if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
		t.Fatal(err)
	}
	dir, ok := c.ready.(*format.Directory)
	if !ok {
		t.Fatal("root not staged as directory")
	}
	routeCursorNeed(t, c, ds[1])
	want := dir.Entries[0]
	dir.Entries[0].Low = "changed by owner"
	if c.parent != want {
		t.Fatal("cursor did not copy selected parent entry")
	}
	owner := e.request
	c.close()
	c.close()
	routeCursorCleared(t, c)
	if e.request != owner || e.pending == nil {
		t.Fatal("close ended outer request")
	}
	e.end(nil)
}

func TestRouteCursorGapAndEndedNext(t *testing.T) {
	for _, ended := range []bool{false, true} {
		t.Run(fmt.Sprint(ended), func(t *testing.T) {
			files, lang, ds := routeCursorFixture(t)
			e := prefixMatcher(files, lang).e
			c := newRouteCursor(e, lang.Postings, "z", tree{leaf: format.KindPostings, profile: "en"})
			n := routeCursorNeed(t, c, ds[0])
			if ended {
				e.end(nil)
				e.begin()
				_, err := c.next(context.Background())
				boundaryError(t, err, CodeInconsistent, lang.Postings.Path())
				routeCursorSticky(t, c, n, err)
				e.end(err)
				return
			}
			if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
				t.Fatal(err)
			}
			s, err := c.next(context.Background())
			if err != nil || !s.Done || s.Record != nil || s.Need != nil || s.Desc != ds[0] {
				t.Fatalf("gap completion: %+v, %v", s, err)
			}
			routeCursorCleared(t, c)
			e.end(nil)
		})
	}
}

func TestRouteCursorCachedContext(t *testing.T) {
	for _, resident := range []bool{false, true} {
		t.Run(fmt.Sprint(resident), func(t *testing.T) {
			files, lang, ds := routeCursorFixture(t)
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = 0
			c := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
			for _, d := range ds {
				n := routeCursorNeed(t, c, d)
				if err := c.supply(context.Background(), n, files[d.Path()], nil); err != nil {
					t.Fatal(err)
				}
			}
			if s, err := c.next(context.Background()); err != nil || s.Record == nil {
				t.Fatalf("warm route: %+v, %v", s, err)
			}
			if resident {
				e.end(nil)
				e.begin()
			}
			if !resident && len(e.pending) != 3 || resident && len(e.cache) != 3 {
				t.Fatal("missing warm-cache premise")
			}
			// Only the new parent needs bytes; the cached leaf must still be
			// checked against this parent's incompatible low bound.
			badRoot := stagedDir(t, files, stagedEntry(ds[2], "l", "o"))
			bad := newRouteCursor(e, badRoot, "m", tree{leaf: format.KindPostings, profile: "en"})
			n := routeCursorNeed(t, bad, badRoot)
			if err := bad.supply(context.Background(), n, files[badRoot.Path()], nil); err != nil {
				t.Fatal(err)
			}
			_, err := bad.next(context.Background())
			boundaryError(t, err, CodeInconsistent, ds[2].Path())
			routeCursorSticky(t, bad, n, err)
			if len(e.fetcher.(*MapFetcher).Requests) != 0 {
				t.Fatal("cached context fetched")
			}
			e.end(err)
			want := 0
			if resident {
				want = 3
			}
			if s := e.CacheStats(); s.PendingObjects != 0 || s.ResidentObjects != want {
				t.Fatalf("context rollback: %+v", s)
			}
		})
	}
}

func TestRouteCursorSupplyLifecycle(t *testing.T) {
	for _, mode := range []string{"stale", "cross-cursor", "duplicate", "wrong-desc", "ended", "end-new", "reset", "old-at-new", "old-after-reset"} {
		t.Run(mode, func(t *testing.T) {
			files, lang, ds := routeCursorFixture(t)
			e := prefixMatcher(files, lang).e
			c := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
			n := routeCursorNeed(t, c, ds[0])
			b := files[n.Desc.Path()]
			switch mode {
			case "stale":
				if err := c.supply(context.Background(), n, b, nil); err != nil {
					t.Fatal(err)
				}
				routeCursorNeed(t, c, ds[1])
			case "cross-cursor":
				other := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
				defer other.close()
				n = routeCursorNeed(t, other, ds[0])
			case "duplicate":
				if err := c.supply(context.Background(), n, b, nil); err != nil {
					t.Fatal(err)
				}
			case "wrong-desc":
				n.Desc.StoredSize++
			case "ended":
				e.end(nil)
			case "end-new":
				e.end(nil)
				e.begin()
			case "reset":
				e.resetCache()
				e.begin()
			case "old-at-new", "old-after-reset":
				c.close()
				if mode == "old-after-reset" {
					e.resetCache()
				} else {
					e.end(nil)
				}
				e.begin()
				c = newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
				current := routeCursorNeed(t, c, ds[0])
				if current.Desc != n.Desc || current.Token == n.Token {
					t.Fatal("expected same descriptor but a new request token")
				}
			}
			err := c.supply(context.Background(), n, b, nil)
			boundaryError(t, err, CodeInconsistent, lang.Postings.Path())
			routeCursorSticky(t, c, n, err)
			e.end(err)
		})
	}
}

func TestRouteCursorCancellationAndObjectErrors(t *testing.T) {
	for _, mode := range []string{"waiting", "ready", "supply-cancel", "size", "digest", "fetch"} {
		t.Run(mode, func(t *testing.T) {
			files, lang, ds := routeCursorFixture(t)
			e := prefixMatcher(files, lang).e
			c := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
			for _, d := range ds[:2] {
				n := routeCursorNeed(t, c, d)
				if err := c.supply(context.Background(), n, files[d.Path()], nil); err != nil {
					t.Fatal(err)
				}
			}
			n := routeCursorNeed(t, c, ds[2])
			b := files[n.Desc.Path()]
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			code, path := CodeFetch, ds[2].Path()
			var err, cause error
			switch mode {
			case "waiting", "ready":
				if mode == "ready" {
					if err := c.supply(ctx, n, b, nil); err != nil {
						t.Fatal(err)
					}
				}
				cancel()
				cause, path = context.Canceled, lang.Postings.Path()
				_, err = c.next(ctx)
			case "supply-cancel":
				cancel()
				cause = context.Canceled
				err = c.supply(ctx, n, b, nil)
			case "size":
				code = format.CodeSize
				err = c.supply(ctx, n, []byte("bad"), nil)
			case "digest":
				code = format.CodeDigest
				b = append([]byte(nil), b...)
				b[len(b)-1] ^= 1
				err = c.supply(ctx, n, b, nil)
			case "fetch":
				cause = errors.New("route transport failure")
				err = c.supply(ctx, n, nil, cause)
			}
			boundaryError(t, err, code, path)
			if cause != nil && !errors.Is(err, cause) {
				t.Fatal("lost error cause")
			}
			routeCursorSticky(t, c, n, err)
			if len(e.fetcher.(*MapFetcher).Requests) != 0 {
				t.Fatal("error path eagerly fetched")
			}
			e.end(err)
		})
	}
}

func TestRouteCursorSharedTokensAndExhaustion(t *testing.T) {
	files, lang, ds := routeCursorFixture(t)
	e := prefixMatcher(files, lang).e
	r := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
	defer r.close()
	a := routeCursorNeed(t, r, ds[0])
	p := newPrefixCursor(e, lang, "m")
	defer p.close()
	ps, err := p.next(context.Background())
	if err != nil || ps.Need == nil || ps.Need.Token == a.Token {
		t.Fatal("route/prefix tokens collided", err)
	}
	if err := r.supply(context.Background(), a, files[a.Desc.Path()], nil); err != nil {
		t.Fatal(err)
	}
	b := routeCursorNeed(t, r, ds[1])
	if b.Token == a.Token || b.Token == ps.Need.Token {
		t.Fatal("interleaved route token reused")
	}
	e.end(nil)
	e.begin()
	if e.nextToken != b.Token {
		t.Fatal("request transition reset token sequence")
	}
	e.nextToken = ^uint64(0) - 1
	last := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
	defer last.close()
	n := routeCursorNeed(t, last, ds[0])
	if n.Token != ^uint64(0) {
		t.Fatal("last token not issued")
	}
	if err := last.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
		t.Fatal(err)
	}
	_, err = last.next(context.Background())
	boundaryError(t, err, CodeInconsistent, ds[1].Path())
	routeCursorSticky(t, last, n, err)
	if e.nextToken != ^uint64(0) {
		t.Fatal("token exhaustion wrapped counter")
	}
	e.resetCache()
	e.begin()
	fresh := newRouteCursor(e, lang.Postings, "m", tree{leaf: format.KindPostings, profile: "en"})
	_, err = fresh.next(context.Background())
	boundaryError(t, err, CodeInconsistent, ds[0].Path())
	routeCursorSticky(t, fresh, recordNeed{}, err)
	e.end(err)
}
