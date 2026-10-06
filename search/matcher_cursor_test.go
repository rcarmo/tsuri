package search

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

func matcherCursorTerm(key, surface string, count uint32, weight uint8, positions ...uint32) format.TermPostings {
	return format.TermPostings{Key: key, Surfaces: []string{surface}, Docs: []format.DocPosting{
		{DocDelta: 7, WordCount: count, Runs: []format.Run{{Weight: weight, Positions: positions}}},
	}}
}

func matcherCursorClosed(t *testing.T, c *matcherCursor) {
	t.Helper()
	if !c.done || c.all != nil || c.route != nil || c.prefix != nil || c.need != nil || c.seen != nil || len(c.clause.words) != 0 || c.clause.prefix != "" {
		t.Fatal("matcher retained state after close")
	}
	if len(c.m.e.fetcher.(*MapFetcher).Requests) != 0 {
		t.Fatal("staged matcher called Fetch")
	}
}

func matcherCursorNext(t *testing.T, c *matcherCursor) matcherStep {
	t.Helper()
	s, err := c.next(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if s.Need != nil {
		n := *s.Need
		a, err := c.next(context.Background())
		if err != nil || a.Need == nil || a.Need == s.Need || *a.Need != n || s.Done || s.Units != nil || a.Done || a.Units != nil || n.Token == 0 {
			t.Fatal("unstable need")
		}
		a.Need.Token++
		a.Need.Desc.StoredSize++
		b, err := c.next(context.Background())
		if err != nil || b.Need == nil || *b.Need != n {
			t.Fatal("need alias escaped")
		}
	}
	return s
}

func matcherCursorDrive(t *testing.T, c *matcherCursor) ([]hits, []format.Descriptor) {
	t.Helper()
	var ds []format.Descriptor
	files := c.m.e.fetcher.(*MapFetcher).Files
	for i := 0; i < 80; i++ {
		s := matcherCursorNext(t, c)
		if s.Done {
			if s.Need != nil {
				t.Fatal("done with need")
			}
			matcherCursorClosed(t, c)
			again := matcherCursorNext(t, c)
			if !again.Done || again.Units != nil || again.Need != nil {
				t.Fatal("completion delivered twice")
			}
			if c.m.e.request != c.request || c.m.e.pending == nil {
				t.Fatal("matcher ended outer request")
			}
			return s.Units, ds
		}
		if s.Need == nil {
			t.Fatal("no progress")
		}
		n := *s.Need
		ds = append(ds, n.Desc)
		if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
			t.Fatal(err)
		}
	}
	t.Fatal("matcher did not finish")
	return nil, nil
}

func matcherCursorTerminal(t *testing.T, c *matcherCursor, n recordNeed, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("missing terminal error")
	}
	s, again := c.next(context.Background())
	if again != err || s.Units != nil || s.Need != nil || s.Done {
		t.Fatal("terminal next changed")
	}
	if c.supply(context.Background(), n, nil, nil) != err {
		t.Fatal("terminal supply changed")
	}
	matcherCursorClosed(t, c)
}

func TestMatcherCursorExactAndPhrase(t *testing.T) {
	for _, phrase := range []bool{false, true} {
		m := characterizationMatcher(t, matcherCursorTerm("echo", "echo", 32, 24, 0, 1, 1, 3))
		m.e.opt.CacheBytes = -1
		w := characterizationWord("echo")
		w.Terms = append(w.Terms, analysis.Term{Key: "echo", Variant: true}, analysis.Term{Key: "absent", Kind: analysis.KindCompound})
		words := []analysis.QueryWord{w}
		want := []hits{{7: {{position: 0, value: 24}, {position: 1, value: 24}, {position: 2, value: 24}, {position: 5, value: 24}}}}
		if phrase {
			words = append(words, w)
			want = []hits{{7: {{position: 0, value: 24}, {position: 1, value: 24}}}, {7: {{position: 1, value: 24}, {position: 2, value: 24}}}}
		}
		c := newMatcherCursor(m, clause{words: words})
		got, ds := matcherCursorDrive(t, c)
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("units %v; want %v", got, want)
		}
		files := m.e.fetcher.(*MapFetcher).Files
		root, err := format.DecodeRecord(m.lang.Postings, files[m.lang.Postings.Path()])
		if err != nil {
			t.Fatal(err)
		}
		child := root.(*format.Directory).Entries[0].Descriptor()
		rec, err := format.DecodeRecord(child, files[child.Path()])
		if err != nil {
			t.Fatal(err)
		}
		wantDS := []format.Descriptor{m.lang.Postings, child, rec.(*format.Directory).Entries[0].Descriptor()}
		if !reflect.DeepEqual(ds, wantDS) {
			t.Fatalf("route order/duplicates: %v; want %v", ds, wantDS)
		}
		if _, ok := m.terms["absent"]; ok {
			t.Fatal("compound loaded")
		}
		m.e.end(nil)
	}
}

func TestMatcherCursorPrefix(t *testing.T) {
	m := characterizationMatcher(t, matcherCursorTerm("pr", "pre猫", 32, 16, 3), matcherCursorTerm("pre", "pre", 32, 12, 0), matcherCursorTerm("prefix", "prefix", 32, 24, 1))
	m.e.opt.CacheBytes = -1
	defer m.e.end(nil)
	c := newMatcherCursor(m, clause{words: []analysis.QueryWord{characterizationWord("pre")}, prefix: "pre"})
	got, _ := matcherCursorDrive(t, c)
	want := []hits{{7: {{position: 0, value: 12}, {position: 1, value: 12}, {position: 3, value: 12}}}}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("prefix %v; want %v", got, want)
	}
	if _, ok := m.terms["prefix"]; ok {
		t.Fatal("forward prefix retained")
	}
	if m.terms["pre"] == nil || m.terms["pr"] == nil {
		t.Fatal("exact/inverse missing")
	}
}

func TestMatcherCursorClose(t *testing.T) {
	m := characterizationMatcher(t, matcherCursorTerm("pre", "pre", 32, 12, 0))
	defer m.e.end(nil)
	c := newMatcherCursor(m, clause{words: []analysis.QueryWord{{}}, prefix: "pre"})
	matcherCursorNext(t, c)
	if c.prefix == nil || c.need == nil {
		t.Fatal("missing waiting prefix")
	}
	owner := m.e.request
	c.close()
	c.close()
	matcherCursorClosed(t, c)
	if m.e.request != owner || m.e.pending == nil {
		t.Fatal("close ended request")
	}
}

func TestMatcherCursorBadSupply(t *testing.T) {
	for _, mode := range []string{"wrong", "stale", "duplicate"} {
		t.Run(mode, func(t *testing.T) {
			m := characterizationMatcher(t, matcherCursorTerm("echo", "echo", 32, 24, 0))
			defer m.e.end(nil)
			c := newMatcherCursor(m, clause{words: []analysis.QueryWord{characterizationWord("echo")}})
			n := *matcherCursorNext(t, c).Need
			b := m.e.fetcher.(*MapFetcher).Files[n.Desc.Path()]
			if mode == "wrong" {
				n.Desc.StoredSize++
			} else {
				if err := c.supply(context.Background(), n, b, nil); err != nil {
					t.Fatal(err)
				}
				if mode == "stale" {
					matcherCursorNext(t, c)
				}
			}
			err := c.supply(context.Background(), n, b, nil)
			requireStagedError(t, err, CodeInconsistent, m.lang.Postings.Path())
			matcherCursorTerminal(t, c, n, err)
		})
	}
}

func TestMatcherCursorReplacement(t *testing.T) {
	for _, mode := range []string{"cold", "before-cache", "after-cache"} {
		t.Run(mode, func(t *testing.T) {
			m := characterizationMatcher(t, matcherCursorTerm("echo", "echo", 32, 24, 0), matcherCursorTerm("pre", "pre", 32, 12, 1))
			m.e.opt.CacheBytes = 0
			defer m.e.end(nil)
			if mode != "cold" {
				matcherCursorDrive(t, newMatcherCursor(m, clause{words: []analysis.QueryWord{characterizationWord("echo")}}))
			}
			c := newMatcherCursor(m, clause{words: []analysis.QueryWord{characterizationWord("echo"), characterizationWord("pre")}})
			var n recordNeed
			if mode != "before-cache" {
				n = *matcherCursorNext(t, c).Need
				if mode == "after-cache" && (c.all[0][7][0].value != 24 || len(m.e.pending) != 3) {
					t.Fatal("missing cached-hit premise")
				}
			}
			m.e.end(nil)
			m.e.begin()
			owner := m.e.request
			s, err := c.next(context.Background())
			requireStagedError(t, err, CodeInconsistent, m.lang.Postings.Path())
			if s.Units != nil {
				t.Fatal("stale units")
			}
			matcherCursorTerminal(t, c, n, err)
			if m.e.request != owner || m.e.pending == nil {
				t.Fatal("replacement request ended")
			}
		})
	}
}

func TestMatcherCursorPrefixFailures(t *testing.T) {
	for _, mode := range []string{"cancel", "corrupt", "wordcount"} {
		t.Run(mode, func(t *testing.T) {
			count := uint32(32)
			if mode == "wordcount" {
				count = 31
			}
			m := characterizationMatcher(t, matcherCursorTerm("pre", "pre", 32, 12, 0), matcherCursorTerm("prefix", "prefix", count, 24, 1))
			m.e.opt.CacheBytes = -1
			defer m.e.end(nil)
			c := newMatcherCursor(m, clause{words: []analysis.QueryWord{characterizationWord("pre")}, prefix: "pre"})
			files := m.e.fetcher.(*MapFetcher).Files
			for i := 0; i < 40; i++ {
				s, err := c.next(context.Background())
				if err != nil {
					if mode != "wordcount" || m.words[7] != 32 || m.terms["pre"] == nil {
						t.Fatal("failure before exact hit", err)
					}
					requireStagedError(t, err, CodeInconsistent, "postings")
					if _, ok := m.terms["prefix"]; ok {
						t.Fatal("failed prefix retained")
					}
					matcherCursorTerminal(t, c, recordNeed{}, err)
					return
				}
				if s.Done || s.Units != nil || s.Need == nil {
					t.Fatal("unexpected delivery")
				}
				n := *s.Need
				b := files[n.Desc.Path()]
				if c.prefix != nil && mode == "cancel" {
					ctx, cancel := context.WithCancel(context.Background())
					cancel()
					err = c.supply(ctx, n, b, nil)
					requireStagedError(t, err, CodeFetch, n.Desc.Path())
					if !errors.Is(err, context.Canceled) {
						t.Fatal("lost cancellation cause")
					}
					matcherCursorTerminal(t, c, n, err)
					return
				}
				if c.prefix != nil && mode == "corrupt" && n.Desc.Kind == format.KindPostings {
					rec, decodeErr := format.DecodeRecord(n.Desc, b)
					if decodeErr != nil {
						t.Fatal(decodeErr)
					}
					if rec.(*format.PostingsLeaf).Terms[0].Key == "prefix" {
						if m.terms["pre"] == nil || c.all[0][7][0].value != 12 {
							t.Fatal("not late corruption")
						}
						err = c.supply(context.Background(), n, []byte("bad"), nil)
						requireStagedError(t, err, format.CodeSize, n.Desc.Path())
						matcherCursorTerminal(t, c, n, err)
						return
					}
				}
				if err := c.supply(context.Background(), n, b, nil); err != nil {
					t.Fatal(err)
				}
			}
			t.Fatal("failure not reached")
		})
	}
}
