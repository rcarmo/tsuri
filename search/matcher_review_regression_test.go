package search

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

func TestMatcherReviewCachedExactWithoutEngine(t *testing.T) {
	tp := matcherCursorTerm("echo", "echo", 32, 24, 0, 2)
	leaf := &format.PostingsLeaf{Analyser: analysis.AnalyserVersion, Profile: "en", Terms: []format.TermPostings{tp}}
	if err := leaf.Validate(); err != nil {
		t.Fatal(err)
	}
	m := &matcher{terms: map[string]*format.TermPostings{"echo": &leaf.Terms[0]}}
	h := hits{}
	defer func() {
		if p := recover(); p != nil {
			t.Fatalf("cached exact with nil engine panicked: %v", p)
		}
	}()
	if err := m.exact(context.Background(), characterizationWord("echo"), h); err != nil {
		t.Fatal(err)
	}
	if want := (hits{7: {{position: 0, value: 24}, {position: 2, value: 24}}}); !reflect.DeepEqual(h, want) {
		t.Fatalf("hits %v; want %v", h, want)
	}
}

func TestMatcherReviewDirectFailureRetainsHits(t *testing.T) {
	for _, mode := range []string{"exact", "prefixed"} {
		t.Run(mode, func(t *testing.T) {
			files := map[string][]byte{}
			first := boundaryEncode(t, files, &format.PostingsLeaf{
				Analyser: analysis.AnalyserVersion, Profile: "en",
				Terms: []format.TermPostings{matcherCursorTerm("pre", "pre", 32, 12, 0)},
			})
			last := boundaryEncode(t, files, &format.PostingsLeaf{
				Analyser: analysis.AnalyserVersion, Profile: "en",
				Terms: []format.TermPostings{matcherCursorTerm("prefix", "prefix", 32, 24, 1)},
			})
			root := stagedDir(t, files, stagedEntry(first, "pre", "pre"), stagedEntry(last, "prefix", "prefix"))
			files[last.Path()] = []byte("bad")
			m := prefixMatcher(files, format.LanguageRoot{Profile: "en", Postings: root})
			defer m.e.end(nil)
			h := hits{9: {{position: 2, value: 5}}}
			var err error
			if mode == "exact" {
				err = m.exact(context.Background(), analysis.QueryWord{Terms: []analysis.Term{{Key: "pre"}, {Key: "prefix"}}}, h)
			} else {
				err = m.prefixed(context.Background(), "pre", h)
			}
			boundaryError(t, err, format.CodeSize, last.Path())
			if m.words[7] != 32 {
				t.Fatal("failure preceded acceptance of the first term")
			}
			want := hits{9: {{position: 2, value: 5}}, 7: {{position: 0, value: 12}}}
			if !reflect.DeepEqual(h, want) {
				t.Fatalf("hits after late failure %v; want %v", h, want)
			}
		})
	}
}

func TestMatcherReviewForwardTermCancellation(t *testing.T) {
	m := characterizationMatcher(t, matcherCursorTerm("pre", "pre", 32, 12, 0))
	defer m.e.end(nil)
	c := newMatcherCursor(m, clause{words: []analysis.QueryWord{{}}, prefix: "pre"})
	files := m.e.fetcher.(*MapFetcher).Files
	var n recordNeed
	for i := 0; i < 10; i++ {
		s := matcherCursorNext(t, c)
		if s.Need == nil {
			t.Fatal("expected forward-prefix need")
		}
		n = *s.Need
		if err := c.supply(context.Background(), n, files[n.Desc.Path()], nil); err != nil {
			t.Fatal(err)
		}
		if _, ready := c.prefix.ready.(*format.PostingsLeaf); ready {
			break
		}
	}
	if c.prefix == nil || c.prefix.ready == nil || n.Desc.Kind != format.KindPostings {
		t.Fatal("no accepted forward leaf")
	}
	base, cancel := context.WithCancel(context.Background())
	defer cancel()
	// Host entry and prefix.next succeed; the per-term check observes cancellation.
	ctx := &routeCancelCheckpoint{Context: base, cancel: cancel, remaining: 2}
	s, err := c.next(ctx)
	if !errors.Is(err, context.Canceled) || s.Units != nil || s.Need != nil || s.Done || m.words[7] != 0 {
		t.Fatalf("per-term cancellation: step %+v, words %v, error %v", s, m.words, err)
	}
	matcherCursorTerminal(t, c, n, err)
	boundaryError(t, err, CodeFetch, m.lang.Postings.Path())
}

// A warm root and leaf use five Err checks before the first visitor check.
type matcherReviewContext struct {
	context.Context
	remaining int
	change    func()
	fired     bool
}

func (c *matcherReviewContext) Err() error {
	c.remaining--
	if c.remaining == 0 {
		c.fired = true
		c.change()
	}
	return nil
}

func TestMatcherReviewVisitorOwnership(t *testing.T) {
	for _, boundary := range []string{"context", "visitor"} {
		for _, identity := range []string{"request", "transition", "dataOwner"} {
			t.Run(boundary+"/"+identity, func(t *testing.T) {
				files := map[string][]byte{}
				leaf := boundaryEncode(t, files, boundaryLeaf("pre", "prefix"))
				root := stagedDir(t, files, stagedEntry(leaf, "pre", "prefix"))
				lang := format.LanguageRoot{Profile: "en", Postings: root}
				e := prefixMatcher(files, lang).e
				e.opt.CacheBytes = 0
				defer e.end(nil)
				for _, d := range []format.Descriptor{root, leaf} {
					if _, err := e.load(context.Background(), d, nil); err != nil {
						t.Fatal(err)
					}
				}
				e.dataOwner = &dataState{live: true}
				request, transition, owner := e.request, e.transition, e.dataOwner
				change := func() {
					switch identity {
					case "request":
						e.end(nil)
						e.begin()
					case "transition":
						e.markTransition()
					case "dataOwner":
						e.dataOwner = &dataState{live: true}
					}
					if identity == "request" && e.request == request || identity == "transition" && e.transition == transition || identity == "dataOwner" && e.dataOwner == owner {
						t.Fatal("replacement did not change identity")
					}
					request, transition, owner = e.request, e.transition, e.dataOwner
				}
				ctx := &matcherReviewContext{Context: context.Background(), remaining: 6, change: change}
				var callCtx context.Context = context.Background()
				if boundary == "context" {
					callCtx = ctx
				}
				var keys []string
				err := e.visitPrefixTerms(callCtx, lang, "pre", func(tp *format.TermPostings) error {
					keys = append(keys, tp.Key)
					if boundary == "visitor" && len(keys) == 1 {
						change()
					}
					return nil
				})
				want := []string(nil)
				if boundary == "visitor" {
					want = []string{"pre"}
				} else if !ctx.fired {
					t.Fatal("context boundary not reached")
				}
				if !reflect.DeepEqual(keys, want) {
					t.Errorf("stale callbacks %v; want %v", keys, want)
				}
				if e.request != request || e.transition != transition || e.dataOwner != owner || e.pending == nil || !owner.live {
					t.Error("visitor ended or changed replacement work")
				}
				boundaryPaths(t, e, []string{root.Path(), leaf.Path()})
				boundaryError(t, err, CodeInconsistent, lang.Postings.Path())
			})
		}
	}
}

func TestMatcherReviewMultibyteInversePrefix(t *testing.T) {
	m := characterizationMatcher(t, matcherCursorTerm("猫", "猫犬鳥", 32, 18, 3), matcherCursorTerm("猫犬山", "猫犬山", 32, 18, 1))
	defer m.e.end(nil)
	c := newMatcherCursor(m, clause{words: []analysis.QueryWord{{}}, prefix: "猫犬"})
	got, _ := matcherCursorDrive(t, c)
	want := []hits{{7: {{position: 1, value: 12}, {position: 3, value: 12}}}}
	if !reflect.DeepEqual(got, want) || len(m.terms) != 1 || m.terms["猫"] == nil {
		t.Fatalf("multibyte prefix: units %v, cached keys %v; want %v and only 猫", got, m.terms, want)
	}
}
