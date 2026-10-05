package search

import (
	"context"
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// Cancel just after returning the final successful acceptance check. This
// places cancellation between load completion and traversal without a race.
type routeCancelCheckpoint struct {
	context.Context
	cancel    context.CancelFunc
	remaining int
}

func (c *routeCancelCheckpoint) Err() error {
	err := c.Context.Err()
	if c.remaining > 0 {
		c.remaining--
		if c.remaining == 0 {
			c.cancel()
		}
	}
	return err
}

type routeCancelFetcher struct {
	*MapFetcher
	ctx  *routeCancelCheckpoint
	path string
}

func (f *routeCancelFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	b, err := f.MapFetcher.Fetch(ctx, path, limit)
	if path == f.path && err == nil {
		// recordLoad.accept checks cancellation before and after decoding.
		f.ctx.remaining = 2
	}
	return b, err
}

func TestRouteNativeCancellationCheckpoints(t *testing.T) {
	for _, mode := range []string{"leaf", "cached-leaf", "child", "gap", "depth"} {
		t.Run(mode, func(t *testing.T) {
			files := map[string][]byte{}
			leaf := stagedRecord(t, files, boundaryLeaf("m", "o"))
			child := stagedDir(t, files, stagedEntry(leaf, "m", "o"))
			root := stagedDir(t, files, stagedEntry(child, "m", "o"))
			cancelPath, wantDesc := leaf.Path(), leaf
			key := "m"
			var wantCode format.Code
			switch mode {
			case "child":
				cancelPath, wantCode = child.Path(), CodeFetch
			case "gap":
				left := stagedRecord(t, files, boundaryLeaf("a"))
				child = stagedDir(t, files, stagedEntry(left, "a", "a"), stagedEntry(leaf, "m", "o"))
				root = stagedDir(t, files, stagedEntry(child, "a", "o"))
				cancelPath, wantDesc, key = child.Path(), child, "g"
			case "depth":
				last := stagedDir(t, files, stagedEntry(leaf, "m", "o"))
				wantDesc, wantCode = last, CodeInconsistent
				for depth := 32; depth >= 0; depth-- {
					last = stagedDir(t, files, stagedEntry(last, "m", "o"))
					if depth == 32 {
						cancelPath = last.Path()
					}
				}
				root = last
			}
			e := prefixMatcher(files, format.LanguageRoot{Profile: "en", Postings: root}).e
			base, cancel := context.WithCancel(context.Background())
			defer cancel()
			ctx := &routeCancelCheckpoint{Context: base, cancel: cancel}
			f := &routeCancelFetcher{MapFetcher: e.fetcher.(*MapFetcher), ctx: ctx, path: cancelPath}
			e.fetcher = f
			if mode == "cached-leaf" {
				e.opt.CacheBytes = 0
				if _, err := e.load(context.Background(), leaf, nil); err != nil {
					t.Fatal(err)
				}
				e.end(nil)
				e.begin()
				// With no transport re-arming, cancellation follows the two
				// cold loads and the cached leaf's final acceptance check.
				f.path = ""
				ctx.remaining = 8 // root 3, child 3, cached leaf 2
			}
			r, d, err := e.route(ctx, root, key, tree{leaf: format.KindPostings, profile: "en"})
			if base.Err() != context.Canceled {
				t.Fatal("cancellation boundary not reached")
			}
			if d != wantDesc {
				t.Fatalf("descriptor %+v, want %+v", d, wantDesc)
			}
			if wantCode != "" {
				boundaryError(t, err, wantCode, wantDesc.Path())
				if r != nil {
					t.Fatal("failure returned record")
				}
				if wantCode == CodeFetch && !errors.Is(err, context.Canceled) {
					t.Fatal("lost cancellation cause")
				}
			} else if err != nil || (r != nil) != (mode != "gap") {
				t.Fatalf("accepted record/gap changed: %T, %v", r, err)
			}
			if mode == "child" || mode == "depth" {
				for _, path := range f.Requests {
					if path == wantDesc.Path() {
						t.Fatal("fetched rejected child")
					}
				}
			}
			e.end(err)
		})
	}
}
