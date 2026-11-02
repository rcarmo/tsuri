package search

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

type matchFetchFunc func(context.Context, string, int64) ([]byte, error)

func (f matchFetchFunc) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	return f(ctx, path, limit)
}

func TestFieldMatchingRoutedReads(t *testing.T) {
	f := routedFixture(t)
	mf := &matchFixture{e: f.e, f: f.f, profile: "en", field: format.Field{Name: "body", Documents: 1600, TotalWords: 1600, Terms: f.root}}
	for _, prefix := range []string{"魚00", "\U0010ffff01"} {
		mf.e.resetObjects()
		mf.e.options.CacheBytes = -1
		out, _ := matching(t, mf, matchClause{words: []analysis.QueryWord{matchWord(prefix)}, prefix: prefix}, true)
		if len(out) != 1 || len(out[0].docs) != 100 {
			t.Fatalf("prefix %q matches=%v", prefix, out)
		}
		// Independent route oracle uses byte intervals, not matcher job selection.
		spans := []routeSpan{{Low: textKey(prefix), High: textKey(prefix)}, {Prefix: prefix}}
		for offset := range prefix {
			if offset != 0 {
				spans = append(spans, routeSpan{Low: textKey(prefix[:offset]), High: textKey(prefix[:offset])})
			}
		}
		var want []string
		for _, span := range spans {
			paths, _ := oraclePaths(f, span)
			want = append(want, paths...)
		}
		var got []string
		for _, n := range mf.f.requests {
			got = append(got, n.Path)
			r := f.records[format.Digest(n.Path[len("objects/"):len(n.Path)-len(".cbor.gz")])]
			switch r.(type) {
			case *format.Node, *format.TermLeaf:
			default:
				t.Fatalf("compact match fetched %T", r)
			}
		}
		if !reflect.DeepEqual(got, want) {
			t.Fatalf("unrouted fetches:\n%v\nwant %v", got, want)
		}
	}
}
func TestFieldMatchingAnalysedLanguages(t *testing.T) {
	for _, profile := range []string{"en", "pt"} {
		text := "running café azul"
		queries := []string{"café", "cafe"}
		if profile == "pt" {
			text = "correndo vulnerável azul"
			queries = []string{"vulnerável", "vulneravel"}
		}
		// Public tokenisation and query analysis provide the actual stem/variant keys.
		plain, err := analysis.ExtractText(text, profile, 24)
		if err != nil {
			t.Fatal(err)
		}
		doc := analysis.AnalyseDocument(plain)
		f := matchFixtureFor(t, profile, "meta:description", []index.FieldDocument{{ID: sparseID, Analysis: doc}})
		for _, query := range queries {
			out, _ := matching(t, f, matchClause{words: analysis.AnalyseQuery(query, profile)}, true)
			if len(out) != 1 || len(out[0].docs) != 1 {
				t.Fatalf("%s %s has no match", profile, query)
			}
			value := 24.0
			variant := query == "vulneravel"
			if variant {
				value = 12
			}
			wantOccurrences(t, out[0], map[uint32][]occurrence{sparseID: {expected(1, value, variant)}})
		}
	}
}
func TestFieldMatchingInputsAndLifecycle(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"empty-clause", "phrase-prefix", "private-root", "key", "prefix", "cancel"} {
		t.Run(kind, func(t *testing.T) {
			f := reviewedMatchFixture(t)
			q := f.e.beginRequest()
			cl := matchClause{words: []analysis.QueryWord{matchWord("run")}}
			field := f.field
			callCtx := ctx
			switch kind {
			case "empty-clause":
				cl.words = nil
			case "phrase-prefix":
				cl.words = append(cl.words, matchWord("red"))
				cl.prefix = "r"
			case "private-root":
				field.Terms.Role = format.RoleDocs
			case "key":
				cl.words[0].Terms[0].Key = "x\x00y"
			case "prefix":
				cl.prefix = "x\x00y"
			case "cancel":
				cancelCtx, cancel := context.WithCancel(ctx)
				cancel()
				callCtx = cancelCtx
			}
			_, err := newFieldMatcher(callCtx, q, f.profile, field, cl, nil)
			if err == nil || q.live {
				t.Fatalf("invalid matcher accepted: %v", err)
			}
		})
	}
	f := reviewedMatchFixture(t)
	q := f.e.beginRequest()
	cl := matchClause{words: []analysis.QueryWord{matchWord("run")}}
	field := f.field
	c, err := newFieldMatcher(ctx, q, f.profile, field, cl, nil)
	if err != nil {
		t.Fatal(err)
	}
	cl.words[0].Terms[0].Key = "blue"
	field.Terms.Entries[0].Child.StoredSize++
	out, err := driveField(t, c, true)
	if err != nil || len(out) != 1 || len(out[0].docs) != 2 {
		t.Fatalf("caller mutated matching context: %v %+v", err, out)
	}
	if err = q.finish(ctx); err != nil {
		t.Fatal(err)
	}
	c.Close()
	// Constructed but unstarted matching prevents outer admission.
	q = f.e.beginRequest()
	c, err = newFieldMatcher(ctx, q, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord("run")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err = q.finish(ctx); err == nil {
		t.Fatal("unfinished matcher admitted")
	}
	if _, err = c.Next(ctx); err == nil {
		t.Fatal("matcher survived outer failure")
	}
}
func chunkMatchingFixture(t testing.TB) *matchFixture {
	var docs []index.FieldDocument
	for i := range 1200 {
		docs = append(docs, index.FieldDocument{ID: uint32(i), Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 2, Terms: []analysis.Term{matchTerm("red", "red", 0, 24, false), matchTerm("blue", "blue", 1, 24, false)}}})
	}
	return matchFixtureFor(t, "en", "body", docs)
}
func TestFieldMatchingPartialFailure(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"transport", "close", "cancel", "reentrant", "stale-error"} {
		t.Run(kind, func(t *testing.T) {
			f := chunkMatchingFixture(t)
			q := f.e.beginRequest()
			c, err := newFieldMatcher(ctx, q, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord("red"), matchWord("blue")}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			// Load at least one chunk and suspend on a later dependency.
			var need Need
			supplies := 0
			for {
				s, e := c.Next(ctx)
				if e != nil || s.Need == nil {
					t.Fatalf("did not suspend: %+v %v", s, e)
				}
				need = *s.Need
				if supplies >= 2 {
					break
				}
				if e = c.Supply(ctx, need, f.f.files[need.Path], nil); e != nil {
					t.Fatal(e)
				}
				supplies++
			}
			if f.e.CacheStats().PendingObjects == 0 {
				t.Fatal("fixture has no pending objects")
			}
			switch kind {
			case "transport":
				err = c.Supply(ctx, need, nil, errors.New("missing chunk"))
			case "close":
				c.Close()
				_, err = c.Next(ctx)
			case "cancel":
				cancelCtx, cancel := context.WithCancel(ctx)
				cancel()
				_, err = c.Next(cancelCtx)
			default:
				newer := (*objectRequest)(nil)
				f.f.callback = func(path string) { f.f.callback = nil; newer = f.e.beginRequest() }
				fetcher := f.e.fetcher
				f.e.fetcher = matchFetchFunc(func(ctx context.Context, path string, limit int64) ([]byte, error) {
					b, e := fetcher.Fetch(ctx, path, limit)
					if kind == "stale-error" {
						return nil, errors.New("late failure")
					}
					return b, e
				})
				_, err = c.run(ctx)
				var typed *Error
				if !errors.As(err, &typed) || typed.Code != CodeInconsistent {
					t.Fatalf("reentrant error=%v", err)
				}
				if newer == nil || !newer.live || f.e.request != newer {
					t.Fatal("old matcher destroyed its successor")
				}
				newer.abort()
			}
			if err == nil || q.live || f.e.CacheStats().PendingObjects != 0 {
				t.Fatalf("partial failure retained work: %v", err)
			}
			s, e := c.Next(ctx)
			if e == nil || len(s.Units) != 0 {
				t.Fatalf("partial output after failure %+v %v", s, e)
			}
		})
	}
}
func TestFieldMatchingCrossClauseLengths(t *testing.T) {
	ctx := context.Background()
	// Deliberately forge different lengths for two individually valid terms.
	col := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "body"}}
	var items []tree.Item
	for i, key := range []string{"blue", "red"} {
		item, err := col.Item(format.Term{Key: key, DF: 1, Body: format.PostingBody{Postings: []format.Posting{{DocDelta: 7, WordCount: uint32(i + 2), Surfaces: []string{key}, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}}})
		if err != nil {
			t.Fatal(err)
		}
		items = append(items, item)
	}
	built, err := tree.Build(ctx, col, items)
	if err != nil {
		t.Fatal(err)
	}
	f := reviewedMatchFixture(t)
	for _, o := range built.Objects {
		f.f.files[o.Descriptor.Path()] = o.Stored
	}
	f.field.Terms = built.Root
	q := f.e.beginRequest()
	words := map[uint32]uint32{}
	for i, key := range []string{"blue", "red"} {
		c, e := newFieldMatcher(ctx, q, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord(key)}}, words)
		if e != nil {
			t.Fatal(e)
		}
		units, e := driveField(t, c, true)
		if i == 0 {
			if e != nil || len(units) != 1 {
				t.Fatal(e)
			}
			if f.e.CacheStats().ResidentObjects != 0 {
				t.Fatal("child admitted early")
			}
		} else {
			var typed *Error
			if !errors.As(e, &typed) || typed.Code != CodeInconsistent || len(units) != 0 {
				t.Fatalf("cross-clause conflict=%v", e)
			}
		}
	}
	if f.e.CacheStats().PendingObjects != 0 {
		t.Fatal("failed later clause retained first clause objects")
	}
}
func TestFieldMatchingInverseLengths(t *testing.T) {
	f := reviewedMatchFixture(t)
	q := f.e.beginRequest()
	// The ru/rust posting cannot match rush*, but its consumed length still counts.
	c, err := newFieldMatcher(context.Background(), q, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord("rush")}, prefix: "rush"}, map[uint32]uint32{7: 9})
	if err != nil {
		t.Fatal(err)
	}
	units, err := driveField(t, c, true)
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != CodeInconsistent || len(units) != 0 || q.live {
		t.Fatalf("inverse length conflict: %v", err)
	}
}

func TestFieldMatchingIsolatedFields(t *testing.T) {
	ctx := context.Background()
	f := matchFixtureFor(t, "en", "body", []index.FieldDocument{{ID: 7, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 1, Terms: []analysis.Term{matchTerm("red", "red", 0, 24, false)}}}})
	title := matchFixtureFor(t, "en", "title", []index.FieldDocument{{ID: 7, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 2, Terms: []analysis.Term{matchTerm("blue", "blue", 1, 168, false)}}}})
	for path, raw := range title.f.files {
		if path != "head.json" {
			f.f.files[path] = raw
		}
	}
	q := f.e.beginRequest()
	for _, field := range []format.Field{f.field, title.field} {
		words := map[uint32]uint32{}
		c, err := newFieldMatcher(ctx, q, "en", field, matchClause{words: []analysis.QueryWord{matchWord("red"), matchWord("blue")}}, words)
		if err != nil {
			t.Fatal(err)
		}
		units, err := driveField(t, c, true)
		if err != nil || len(units) != 2 || len(units[0].docs) != 0 || len(units[1].docs) != 0 {
			t.Fatalf("cross-field phrase: %v %+v", err, units)
		}
	}
	if err := q.finish(ctx); err != nil {
		t.Fatal(err)
	}
}

func TestFieldMatchingDuplicateKeys(t *testing.T) {
	f := reviewedMatchFixture(t)
	w := matchWord("run")
	w.Terms[0].Variant = true
	primary := w.Terms[0]
	primary.Variant = false
	w.Terms = append(w.Terms, primary, primary)
	out, _ := matching(t, f, matchClause{words: []analysis.QueryWord{w}}, true)
	wantOccurrences(t, out[0], map[uint32][]occurrence{0: {expected(0, 24, false)}, 7: {expected(1, 24, false), expected(2, 24, true)}})
}

func FuzzFieldMatching(f *testing.F) {
	f.Add([]byte{1, 2, 3, 4, 5, 6})
	f.Add([]byte{255, 0, 7, 0, 2, 1, 255, 1})
	f.Fuzz(func(t *testing.T, raw []byte) {
		if len(raw) > 80 {
			raw = raw[:80]
		}
		var docs []index.FieldDocument
		for doc := range 3 {
			a := analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 8}
			for pos := range 8 {
				var b byte
				if len(raw) > 0 {
					b = raw[(doc*8+pos)%len(raw)]
				}
				key := []string{"red", "blue", "green"}[int(b)%3]
				a.Terms = append(a.Terms, matchTerm(key, key, uint32(pos), 24, false))
			}
			docs = append(docs, index.FieldDocument{ID: []uint32{0, 19, sparseID}[doc], Analysis: a})
		}
		fixture := matchFixtureFor(t, "en", "body", docs)
		for _, budget := range []int64{-1, 1, 0} {
			fixture.e.options.CacheBytes = budget
			for _, keys := range [][]string{{"red"}, {"red", "blue"}, {"red", "red", "red"}} {
				cl := matchClause{}
				for _, key := range keys {
					cl.words = append(cl.words, matchWord(key))
				}
				units, _ := matching(t, fixture, cl, true)
				for i := range keys {
					want := map[uint32][]occurrence{}
					for _, d := range docs {
						for start := 0; start <= 8-len(keys); start++ {
							ok := true
							for word, term := range keys {
								if d.Analysis.Terms[start+word].Key != term {
									ok = false
								}
							}
							if ok {
								want[d.ID] = append(want[d.ID], expected(uint32(start+i), 24, false))
							}
						}
					}
					if len(units) != len(keys) {
						t.Fatal("wrong unit count")
					}
					wantOccurrences(t, units[i], want)
				}
			}
		}
	})
}
