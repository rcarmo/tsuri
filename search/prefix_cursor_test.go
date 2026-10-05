package search

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func nestedPrefixFixture(t *testing.T) (map[string][]byte, format.LanguageRoot) {
	t.Helper()
	files, lang, _ := prefixFixture(t)
	rec, err := format.DecodeRecord(lang.Postings, files[lang.Postings.Path()])
	if err != nil {
		t.Fatal(err)
	}
	old := rec.(*format.Directory)
	root := &format.Directory{}
	for i := 0; i < 32; i += 8 {
		child := &format.Directory{Entries: append([]format.DirEntry(nil), old.Entries[i:i+8]...)}
		b, d, err := format.Encode(child)
		if err != nil {
			t.Fatal(err)
		}
		files[d.Path()] = b
		root.Entries = append(root.Entries, format.DirEntry{Low: child.Entries[0].Low, High: child.Entries[7].High, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize})
	}
	b, d, err := format.Encode(root)
	if err != nil {
		t.Fatal(err)
	}
	files[d.Path()] = b
	lang.Postings = d
	return files, lang
}

func TestPrefixCursorProgress(t *testing.T) {
	for _, budget := range []int64{-1, 1, 2048} {
		t.Run(fmtBudget(budget), func(t *testing.T) {
			files, lang := nestedPrefixFixture(t)
			e := prefixMatcher(files, lang).e
			e.opt.CacheBytes = budget
			c := newPrefixCursor(e, lang, "prefix1")
			defer c.close()
			seen := map[string]bool{}
			var keys []string
			for steps := 0; steps < 80; steps++ {
				s, err := c.next(context.Background())
				if err != nil {
					t.Fatal(err)
				}
				if s.Done {
					break
				}
				if s.Need != nil {
					again, err := c.next(context.Background())
					if err != nil || again.Need == nil || *again.Need != *s.Need {
						t.Fatal("advance changed outstanding need")
					}
					n := *s.Need
					if seen[n.Desc.Path()] {
						t.Fatal("cursor restarted an evicted path")
					}
					seen[n.Desc.Path()] = true
					if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
						t.Fatal(err)
					}
				} else {
					for _, term := range s.Leaf.Terms {
						keys = append(keys, term.Key)
					}
				}
			}
			var want []string
			for i := 10; i < 20; i++ {
				want = append(want, fmt.Sprintf("prefix%02d", i))
			}
			if !c.done || !reflect.DeepEqual(keys, want) || len(seen) != 13 {
				t.Fatalf("progress: done%v keys%v requests%d", c.done, keys, len(seen))
			}
			if e.pending == nil {
				t.Fatal("cursor committed outer request")
			}
			e.end(errors.New("later query failure"))
			if len(e.cache) != 0 || e.pending != nil {
				t.Fatal("partial operation committed")
			}
		})
	}
}

func TestPrefixCursorSupplyLifecycle(t *testing.T) {
	for _, mode := range []string{"token", "descriptor", "duplicate", "ended", "cancel", "corrupt", "digest", "fetch"} {
		t.Run(mode, func(t *testing.T) {
			files, lang, _ := prefixFixture(t)
			e := prefixMatcher(files, lang).e
			c := newPrefixCursor(e, lang, "prefix")
			s, err := c.next(context.Background())
			if err != nil || s.Need == nil {
				t.Fatal("missing first need", err)
			}
			n := *s.Need
			ctx := context.Background()
			b := files[n.Desc.Path()]
			code := CodeInconsistent
			var fetchErr error
			switch mode {
			case "token":
				n.Token++
			case "descriptor":
				n.Desc.StoredSize++
			case "duplicate":
				if err := c.supply(ctx, n, b, nil); err != nil {
					t.Fatal(err)
				}
			case "ended":
				e.end(nil)
				e.begin()
			case "cancel":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
				code = CodeFetch
			case "corrupt":
				b = []byte("bad")
				code = format.CodeSize
			case "digest":
				b = append([]byte(nil), b...)
				b[len(b)-1] ^= 1
				code = format.CodeDigest
			case "fetch":
				fetchErr = errors.New("transport failure")
				code = CodeFetch
			}
			err = c.supply(ctx, n, b, fetchErr)
			requireStagedError(t, err, code, lang.Postings.Path())
			if mode == "cancel" && !errors.Is(err, context.Canceled) || fetchErr != nil && !errors.Is(err, fetchErr) {
				t.Fatal("lost error cause")
			}
			if again := c.supply(context.Background(), n, b, nil); again != err {
				t.Fatal("terminal supply error changed")
			}
			if _, nextErr := c.next(context.Background()); nextErr != err {
				t.Fatal("terminal error changed")
			}
			if c.waiting != nil || c.ready != nil || len(c.frames) != 0 {
				t.Fatal("failed cursor retains records")
			}
			e.end(err)
		})
	}
}
