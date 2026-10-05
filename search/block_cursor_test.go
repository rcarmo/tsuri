package search

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// A-SC026-019: independent sparse blocks 0, 8, MaxUint32, with one inner directory.
func blockCursorFixture(t testing.TB) (map[string][]byte, *format.PostingsRoot) {
	t.Helper()
	files := map[string][]byte{}
	put := func(r format.Record) format.Descriptor {
		b, d, err := format.Encode(r)
		if err != nil {
			t.Fatal(err)
		}
		files[d.Path()] = b
		return d
	}
	var entries []format.DirEntry
	for _, v := range []struct {
		id  uint32
		key string
	}{{0, "0000000000"}, {8, "0000000008"}, {4294967295, "4294967295"}} {
		leaf := hotContextLeaf()
		leaf.Terms[0].Docs = leaf.Terms[0].Docs[:1]
		leaf.Terms[0].Docs[0].DocDelta = v.id
		d := put(leaf)
		entries = append(entries, boundaryEntry(d, v.key, v.key))
	}
	inner := put(&format.Directory{Entries: entries[1:]})
	root := put(&format.Directory{Entries: []format.DirEntry{entries[0], boundaryEntry(inner, "0000000008", "4294967295")}})
	r := hotContextRoot()
	r.DF = 3
	r.Blocks = format.PostingsDirectory{Kind: root.Kind, Digest: root.Digest, StoredSize: root.StoredSize, DecodedSize: root.DecodedSize}
	return files, r
}

func blockCursorEngine(files map[string][]byte, budget int64) *Engine {
	e := hotContextEngine()
	e.fetcher = &MapFetcher{Files: files}
	e.opt.CacheBytes = budget
	e.cache = map[string]*cached{}
	e.begin()
	return e
}

func TestBlockCursorSparseProgress(t *testing.T) {
	for _, budget := range []int64{-1, 1, 2048} {
		files, root := blockCursorFixture(t)
		e := blockCursorEngine(files, budget)
		c := newBlockCursor(e, root)
		var ids []uint32
		var previous uint64
		seen := map[string]bool{}
		for steps := 0; steps < 20; steps++ {
			s, err := c.next(context.Background())
			if err != nil {
				t.Fatal(err)
			}
			if s.Done {
				break
			}
			if s.Need != nil {
				n := *s.Need
				again, err := c.next(context.Background())
				if err != nil || again.Need == nil || *again.Need != n || n.Token <= previous || seen[n.Desc.Path()] {
					t.Fatal("unstable/replayed need", err)
				}
				previous = n.Token
				seen[n.Desc.Path()] = true
				if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
					t.Fatal(err)
				}
			} else {
				if s.Leaf == nil || len(s.Leaf.Terms) != 1 {
					t.Fatal("missing block")
				}
				ids = append(ids, s.Leaf.Terms[0].Docs[0].DocDelta)
			}
		}
		if !c.done || !reflect.DeepEqual(ids, []uint32{0, 8, 4294967295}) || len(seen) != 5 || c.processedDocs != 3 {
			t.Fatalf("done=%v ids=%v needs=%d docs=%d", c.done, ids, len(seen), c.processedDocs)
		}
		if c.waiting != nil || c.ready != nil || len(c.frames) != 0 || e.request == nil {
			t.Fatal("cursor retention/transaction")
		}
		if len(e.fetcher.(*MapFetcher).Requests) != 0 {
			t.Fatal("staged cursor called fetcher")
		}
		e.end(errors.New("outer rollback"))
	}
}

func TestBlockCursorDFFailure(t *testing.T) {
	for _, df := range []uint32{2, 4} {
		files, root := blockCursorFixture(t)
		root.DF = df
		e := blockCursorEngine(files, 0)
		c := newBlockCursor(e, root)
		var terminal error
		for steps := 0; steps < 20; steps++ {
			s, err := c.next(context.Background())
			if err != nil {
				terminal = err
				break
			}
			if s.Done {
				t.Fatalf("DF%d accepted incomplete closure", df)
			}
			if s.Need != nil {
				if err := c.supply(context.Background(), *s.Need, files[s.Need.Desc.Path()], nil); err != nil {
					t.Fatal(err)
				}
			}
		}
		boundaryError(t, terminal, CodeInconsistent, root.Blocks.Descriptor().Path())
		if _, err := c.next(context.Background()); err != terminal {
			t.Fatal("terminal error changed")
		}
		if c.waiting != nil || c.ready != nil || len(c.frames) != 0 || e.request == nil {
			t.Fatal("failure cleanup/transaction")
		}
		boundaryRollback(t, e, terminal)
	}
}

func TestBlockCursorDepthBoundary(t *testing.T) {
	for _, depth := range []int{32, 33} {
		files, wrapper := blockCursorFixture(t)
		// Independent singleton block at absolute ID 8.
		leaf := hotContextLeaf()
		leaf.Terms[0].Docs = leaf.Terms[0].Docs[:1]
		put := func(r format.Record) format.Descriptor {
			b, d, err := format.Encode(r)
			if err != nil {
				t.Fatal(err)
			}
			files[d.Path()] = b
			return d
		}
		d := put(leaf)
		var forbidden format.Descriptor
		for i := depth; i >= 0; i-- {
			d = put(&format.Directory{Entries: []format.DirEntry{boundaryEntry(d, "0000000008", "0000000008")}})
			if i == 33 {
				forbidden = d
			}
		}
		wrapper.DF = 1
		wrapper.Blocks = format.PostingsDirectory{Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
		e := blockCursorEngine(files, -1)
		c := newBlockCursor(e, wrapper)
		var terminal error
		var leaves int
		for steps := 0; steps < 90; steps++ {
			s, err := c.next(context.Background())
			if err != nil {
				terminal = err
				break
			}
			if s.Done {
				break
			}
			if s.Need != nil {
				if s.Need.Desc == forbidden {
					t.Fatal("depth-33 directory requested")
				}
				if err := c.supply(context.Background(), *s.Need, files[s.Need.Desc.Path()], nil); err != nil {
					t.Fatal(err)
				}
			} else {
				leaves++
			}
		}
		if depth == 32 {
			if terminal != nil || leaves != 1 || !c.done {
				t.Fatalf("depth32 rejected: %v, leaves%d", terminal, leaves)
			}
		} else {
			boundaryError(t, terminal, CodeInconsistent, forbidden.Path())
			if leaves != 0 {
				t.Fatal("depth33 yielded leaf")
			}
		}
		e.end(terminal)
	}
}

func TestBlockCursorSupplyAndLateFailure(t *testing.T) {
	for _, mode := range []string{"token", "ended", "cancel", "late digest"} {
		t.Run(mode, func(t *testing.T) {
			files, root := blockCursorFixture(t)
			e := blockCursorEngine(files, 0)
			c := newBlockCursor(e, root)
			var terminal error
			var leaves int
			for steps := 0; steps < 20; steps++ {
				s, err := c.next(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if s.Done {
					t.Fatal("failure not injected")
				}
				if s.Need == nil {
					leaves++
					continue
				}
				n := *s.Need
				ctx := context.Background()
				b := files[n.Desc.Path()]
				if mode == "late digest" && leaves == 0 {
					if err := c.supply(ctx, n, b, nil); err != nil {
						t.Fatal(err)
					}
					continue
				}
				code := CodeInconsistent
				switch mode {
				case "token":
					n.Token++
				case "ended":
					e.end(nil)
					e.begin()
				case "cancel":
					var cancel context.CancelFunc
					ctx, cancel = context.WithCancel(ctx)
					cancel()
					code = CodeFetch
				case "late digest":
					b = append([]byte(nil), b...)
					b[len(b)-1] ^= 1
					code = format.CodeDigest
				}
				terminal = c.supply(ctx, n, b, nil)
				boundaryError(t, terminal, code, n.Desc.Path())
				if _, err := c.next(context.Background()); err != terminal {
					t.Fatal("terminal error changed")
				}
				break
			}
			if terminal == nil || c.waiting != nil || c.ready != nil || len(c.frames) != 0 {
				t.Fatal("failure retained records")
			}
			e.end(terminal)
		})
	}
}

func BenchmarkBlockCursorSparse(b *testing.B) {
	files, root := blockCursorFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		e := blockCursorEngine(files, -1)
		c := newBlockCursor(e, root)
		for {
			s, err := c.next(context.Background())
			if err != nil {
				b.Fatal(err)
			}
			if s.Done {
				break
			}
			if s.Need != nil {
				if err := c.supply(context.Background(), *s.Need, files[s.Need.Desc.Path()], nil); err != nil {
					b.Fatal(err)
				}
			}
		}
		e.end(nil)
	}
}
