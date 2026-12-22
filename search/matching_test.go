package search

import (
	"context"
	"errors"
	"fmt"
	"math"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"github.com/cucumber/godog"
)

const sparseID uint32 = 2147483647

type matchFixture struct {
	e       *Engine
	f       *metadataFixture
	field   testField
	profile string
}

// testField pairs a field with the profile terms root that holds its rows.
type testField struct {
	Index uint8
	format.Field
	Terms format.Root
	Pages []format.Page
}

func matcherFor(ctx context.Context, q *objectRequest, profile string, field testField, cl matchClause, pages []format.Page) (*fieldMatcher, error) {
	if pages == nil {
		pages = field.Pages
	}
	return newFieldMatcher(ctx, q, profile, field.Terms, field.Index, field.Field, cl, pages)
}

func matchTerm(key, surface string, pos uint32, weight uint8, variant bool) analysis.Term {
	return analysis.Term{Key: key, Surface: surface, Position: pos, Weight: weight, Variant: variant, Kind: analysis.KindWord, Origin: "body"}
}
func matchWord(key string) analysis.QueryWord {
	return analysis.QueryWord{Text: key, Terms: []analysis.Term{{Key: key, Surface: key, Kind: analysis.KindWord}}}
}
func fieldIndexForName(field string) uint8 {
	switch field {
	case "body":
		return 0
	case "title":
		return 1
	default:
		return 2
	}
}

func matchFixtureFor(t testing.TB, profile, field string, docs []index.FieldDocument) *matchFixture {
	t.Helper()
	fidx := fieldIndexForName(field)
	result, err := index.BuildTerms(context.Background(), profile, fidx, docs)
	if err != nil {
		t.Fatal(err)
	}
	f, _, _ := fixture(t)
	for _, o := range result.Objects {
		f.files[o.Descriptor.Path()] = o.Stored
	}
	e, err := Open(context.Background(), f)
	if err != nil {
		t.Fatal(err)
	}
	var total uint64
	sortedDocs := append([]index.FieldDocument(nil), docs...)
	// Sort by ID for expanded pages slice
	for i := 0; i < len(sortedDocs); i++ {
		for j := i + 1; j < len(sortedDocs); j++ {
			if sortedDocs[j].ID < sortedDocs[i].ID {
				sortedDocs[i], sortedDocs[j] = sortedDocs[j], sortedDocs[i]
			}
		}
	}
	pages := make([]format.Page, len(sortedDocs))
	for i, d := range sortedDocs {
		total += uint64(d.Analysis.WordCount)
		words := make([]uint32, int(fidx)+1)
		words[fidx] = d.Analysis.WordCount
		pages[i] = format.Page{DocDelta: d.ID, Words: words}
	}
	f.requests = nil
	return &matchFixture{e: e, f: f, profile: profile, field: testField{Index: fidx, Field: format.Field{Name: field, Documents: uint32(len(docs)), TotalWords: total}, Terms: result.Root, Pages: pages}}
}
func reviewedMatchFixture(t testing.TB) *matchFixture {
	docs := []index.FieldDocument{
		{ID: 0, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 8, Terms: []analysis.Term{
			matchTerm("run", "running", 0, 24, false), matchTerm("red", "red", 1, 24, false), matchTerm("blue", "blue", 2, 24, false), matchTerm("red", "red", 4, 24, false), matchTerm("cat", "cat", 5, 24, false),
		}}},
		{ID: 7, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 8, Terms: []analysis.Term{
			matchTerm("run", "run", 1, 96, true), matchTerm("run", "run", 1, 24, false), matchTerm("run", "run", 2, 48, true),
			matchTerm("red", "red", 0, 24, false), matchTerm("blue", "blue", 2, 24, false),
			matchTerm("café", "café", 4, 24, false), matchTerm("cafe", "café", 4, 24, true),
			matchTerm("catch", "catch", 5, 24, false), matchTerm("ca", "catapult", 6, 24, false), matchTerm("ru", "rust", 7, 24, false),
		}}},
		{ID: sparseID, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 8, Terms: []analysis.Term{
			matchTerm("cafe", "cafe", 0, 24, false), matchTerm("red", "red", 3, 24, false), matchTerm("blue", "blue", 4, 24, false), matchTerm("魚猫", "魚猫", 5, 24, false),
		}}},
		{ID: 100, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 8, Terms: []analysis.Term{
			matchTerm("red", "red", 0, 24, false), matchTerm("red", "red", 1, 24, false), matchTerm("red", "red", 2, 24, false), matchTerm("red", "red", 3, 24, false),
		}}},
	}
	part := matchTerm("part", "part", 6, 12, false)
	part.Kind = analysis.KindCompound
	docs[0].Analysis.Terms = append(docs[0].Analysis.Terms, part)
	return matchFixtureFor(t, "en", "body", docs)
}
func driveField(t testing.TB, c *fieldMatcher, staged bool) ([]matchUnit, error) {
	t.Helper()
	ctx := context.Background()
	if !staged {
		return c.run(ctx)
	}
	for {
		s, err := c.Next(ctx)
		if err != nil {
			return nil, err
		}
		if s.Done {
			return s.Units, nil
		}
		if s.Need == nil {
			return nil, fmt.Errorf("matcher neither finished nor requested an object")
		}
		n := *s.Need
		if staged {
			again, err := c.Next(ctx)
			if err != nil || again.Need == nil || *again.Need != n {
				return nil, fmt.Errorf("unstable matching need: %v", err)
			}
		}
		b, fetchErr := c.q.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, b, fetchErr); err != nil {
			return nil, err
		}
		stats := c.q.e.CacheStats()
		if stats.ResidentBytes+stats.PendingBytes > stats.LimitBytes {
			t.Fatal("matching exceeded cache budget")
		}
	}
}
func matching(t testing.TB, f *matchFixture, cl matchClause, staged bool) ([]matchUnit, []format.Page) {
	t.Helper()
	f.f.requests = nil
	q := f.e.beginRequest()
	c, err := matcherFor(context.Background(), q, f.profile, f.field, cl, f.field.Pages)
	if err != nil {
		t.Fatal(err)
	}
	out, err := driveField(t, c, staged)
	if err != nil {
		t.Fatal(err)
	}
	if f.e.CacheStats().ResidentObjects != 0 && f.e.CacheStats().PendingObjects == 0 && len(f.f.requests) > 0 {
		t.Fatal("matching admitted objects before outer success")
	}
	if err = q.finish(context.Background()); err != nil {
		t.Fatal(err)
	}
	c.Close()
	return out, f.field.Pages
}
func wantOccurrences(t testing.TB, u matchUnit, want map[uint32][]occurrence) {
	t.Helper()
	if u.docCount() != len(want) {
		t.Fatalf("documents=%d want=%v", u.docCount(), want)
	}
	for id, expected := range want {
		got := u.docHits(id)
		if len(got) != len(expected) {
			t.Fatalf("document %d occurrences=%v want=%v", id, got, expected)
		}
		for i, w := range expected {
			g := got[i]
			if g.doc != id || g.position != w.position || math.Abs(g.value-w.value) > 1e-10 || g.variant != w.variant {
				t.Fatalf("document %d hit=%+v want=%+v", id, g, w)
			}
		}
		if cap(got) != len(got) {
			t.Fatal("uncapped document view")
		}
	}
}
func expected(pos uint32, value float64, variant bool) occurrence {
	return occurrence{position: pos, value: value, variant: variant}
}
func TestFieldMatchingReviewed(t *testing.T) {
	accented := matchWord("café")
	accented.Terms = append(accented.Terms, analysis.Term{Key: "cafe", Surface: "café", Kind: analysis.KindWord, Variant: true})
	cases := []struct {
		name string
		cl   matchClause
		want map[uint32][]occurrence
	}{
		{"stem", matchClause{words: []analysis.QueryWord{matchWord("run")}}, map[uint32][]occurrence{0: {expected(0, 24, false)}, 7: {expected(1, 24, false), expected(2, 24, true)}}},
		{"variant", matchClause{words: []analysis.QueryWord{accented}}, map[uint32][]occurrence{7: {expected(4, 24, false)}, sparseID: {expected(0, 12, true)}}},
		{"variant-prefix", matchClause{words: []analysis.QueryWord{accented}, prefix: "cafe"}, map[uint32][]occurrence{7: {expected(4, 24, false)}, sparseID: {expected(0, 12, true)}}},
		{"forward-inverse", matchClause{words: []analysis.QueryWord{matchWord("cat")}, prefix: "cat"}, map[uint32][]occurrence{0: {expected(5, 24, false)}, 7: {expected(5, 14.4, false), expected(6, 9, false)}}},
		{"exact-outside-prefix", matchClause{words: []analysis.QueryWord{matchWord("run")}, prefix: "running"}, map[uint32][]occurrence{0: {expected(0, 24, false)}, 7: {expected(1, 24, false), expected(2, 24, true)}}},
		{"unicode", matchClause{words: []analysis.QueryWord{matchWord("魚")}, prefix: "魚"}, map[uint32][]occurrence{sparseID: {expected(5, 12, false)}}},
		{"compound-document", matchClause{words: []analysis.QueryWord{matchWord("part")}}, map[uint32][]occurrence{0: {expected(6, 12, false)}}},
		{"absent", matchClause{words: []analysis.QueryWord{matchWord("absent")}}, map[uint32][]occurrence{}},
	}
	compound := matchWord("part")
	compound.Terms[0].Kind = analysis.KindCompound
	cases = append(cases, struct {
		name string
		cl   matchClause
		want map[uint32][]occurrence
	}{"compound-query", matchClause{words: []analysis.QueryWord{compound}}, map[uint32][]occurrence{}})
	for _, budget := range []int64{-1, 1, 0} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%d/%s", budget, tc.name), func(t *testing.T) {
				f := reviewedMatchFixture(t)
				f.e.options.CacheBytes = budget
				for _, staged := range []bool{false, true} {
					out, _ := matching(t, f, tc.cl, staged)
					if len(out) != 1 {
						t.Fatalf("units=%d", len(out))
					}
					wantOccurrences(t, out[0], tc.want)
				}
			})
		}
	}
}
func TestFieldMatchingPhrases(t *testing.T) {
	for _, budget := range []int64{-1, 1, 0} {
		f := reviewedMatchFixture(t)
		f.e.options.CacheBytes = budget
		cl := matchClause{words: []analysis.QueryWord{matchWord("red"), matchWord("blue")}}
		out, _ := matching(t, f, cl, true)
		if len(out) != 2 {
			t.Fatalf("units=%d", len(out))
		}
		wantOccurrences(t, out[0], map[uint32][]occurrence{0: {expected(1, 24, false)}, sparseID: {expected(3, 24, false)}})
		wantOccurrences(t, out[1], map[uint32][]occurrence{0: {expected(2, 24, false)}, sparseID: {expected(4, 24, false)}})
		cl.words = []analysis.QueryWord{matchWord("red"), matchWord("red"), matchWord("red")}
		repeated, _ := matching(t, f, cl, true)
		if len(repeated) != 3 {
			t.Fatalf("units=%d", len(repeated))
		}
		for i := range repeated {
			wantOccurrences(t, repeated[i], map[uint32][]occurrence{100: {expected(uint32(i), 24, false), expected(uint32(i+1), 24, false)}})
		}
		// Every document view is capped, and separate words own separate output.
		out[0].docHits(0)[0].value = 999
		if out[0].docHits(sparseID)[0].value != 24 {
			t.Fatal("document views alias")
		}
		if out[1].docHits(0)[0].value != 24 {
			t.Fatal("phrase units alias")
		}
		got, _ := matching(t, f, matchClause{words: []analysis.QueryWord{matchWord("red"), matchWord("blue")}}, false)
		if got[0].docHits(0)[0].value != 24 {
			t.Fatal("mutation reached cached postings")
		}
	}
}
func TestFieldMatchingChunked(t *testing.T) {
	var docs []index.FieldDocument
	for i := range 1200 {
		docs = append(docs, index.FieldDocument{ID: uint32(i * 1000), Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 2, Terms: []analysis.Term{matchTerm("red", "red", 0, 24, false), matchTerm("blue", "blue", 1, 24, false)}}})
	}
	f := matchFixtureFor(t, "en", "title", docs)
	f.e.options.CacheBytes = -1
	cl := matchClause{words: []analysis.QueryWord{matchWord("red"), matchWord("blue")}}
	out, words := matching(t, f, cl, true)
	if len(out) != 2 || out[0].docCount() != 1200 || len(words) != 1200 {
		t.Fatal("lost chunked phrase", len(out), len(words))
	}
	chunks := 0
	for _, n := range f.f.requests {
		var d format.Descriptor
		for _, entry := range f.field.Terms.Entries {
			if n.Path == entry.Child.Path() {
				d = entry.Child
			}
		}
		if d.Kind == 0 {
			chunks++
		}
	}
	if chunks < 2 {
		t.Fatal("fixture did not load posting chunks")
	}
	for _, u := range out {
		for k := 0; k < u.docCount(); k++ {
			view := u.docHits(u.docAt(k))
			if len(view) != 1 || cap(view) != 1 {
				t.Fatal("incorrect owned views")
			}
		}
	}
}
func TestFieldMatchingOwnership(t *testing.T) {
	ctx := context.Background()
	for _, kind := range []string{"close", "cancel", "replace", "refresh", "wrong", "foreign", "duplicate", "fetch", "corrupt"} {
		t.Run(kind, func(t *testing.T) {
			f := reviewedMatchFixture(t)
			q := f.e.beginRequest()
			c, err := matcherFor(ctx, q, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord("run")}}, nil)
			if err != nil {
				t.Fatal(err)
			}
			s, err := c.Next(ctx)
			if err != nil || s.Need == nil {
				t.Fatalf("no need: %+v %v", s, err)
			}
			n := *s.Need
			b := f.f.files[n.Path]
			switch kind {
			case "close":
				c.Close()
				_, err = c.Next(ctx)
			case "cancel":
				cancelled, cancel := context.WithCancel(ctx)
				cancel()
				_, err = c.Next(cancelled)
				if !errors.Is(err, context.Canceled) {
					t.Fatalf("cancellation=%v", err)
				}
			case "replace":
				f.e.beginRequest()
				_, err = c.Next(ctx)
			case "refresh":
				_, _, changed := fixture(t)
				setHead(t, f.f, changed)
				f.e.options.SnapshotLifetime = 1
				if err = f.e.Refresh(ctx); err != nil {
					t.Fatal(err)
				}
				_, err = c.Next(ctx)
			case "wrong":
				n.Token++
				err = c.Supply(ctx, n, b, nil)
			case "foreign":
				other := reviewedMatchFixture(t)
				oq := other.e.beginRequest()
				oc, e := matcherFor(ctx, oq, other.profile, other.field, matchClause{words: []analysis.QueryWord{matchWord("run")}}, nil)
				if e != nil {
					t.Fatal(e)
				}
				os, e := oc.Next(ctx)
				if e != nil || os.Need == nil {
					t.Fatal(e)
				}
				err = c.Supply(ctx, *os.Need, b, nil)
				oc.Close()
			case "duplicate":
				if err = c.Supply(ctx, n, b, nil); err != nil {
					t.Fatal(err)
				}
				err = c.Supply(ctx, n, b, nil)
			case "fetch":
				err = c.Supply(ctx, n, nil, errors.New("transport failed"))
			case "corrupt":
				raw := append([]byte(nil), b...)
				raw[0] ^= 1
				err = c.Supply(ctx, n, raw, nil)
			}
			if err == nil {
				t.Fatal("invalid work accepted")
			}
			if q.live {
				t.Fatal("failed matching left request live")
			}
			if f.e.CacheStats().PendingObjects != 0 {
				t.Fatal("failure retained pending objects")
			}
			again, e := c.Next(ctx)
			if e == nil || len(again.Units) != 0 {
				t.Fatalf("partial units: %+v %v", again, e)
			}
		})
	}
}
func TestFieldMatchingLengths(t *testing.T) {
	f := reviewedMatchFixture(t)
	ctx := context.Background()
	q := f.e.beginRequest()
	// Doc 7 has run at pos 1 & 2, so Words[0] == 2 (< 3) rejects it!
	c, err := matcherFor(ctx, q, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord("run")}}, []format.Page{{DocDelta: 0, Words: []uint32{8}}, {DocDelta: 7, Words: []uint32{2}}})
	if err != nil {
		t.Fatal(err)
	}
	out, err := driveField(t, c, true)
	var typed *Error
	if !errors.As(err, &typed) || typed.Code != CodeInconsistent || len(out) != 0 || f.e.CacheStats().PendingObjects != 0 {
		t.Fatalf("length conflict: %v %+v", err, out)
	}
	// DF is contextual even when the term leaf is already resident.
	f = reviewedMatchFixture(t)
	matching(t, f, matchClause{words: []analysis.QueryWord{matchWord("run")}}, true)
	f.field.Documents = 1
	q = f.e.beginRequest()
	c, err = matcherFor(ctx, q, f.profile, f.field, matchClause{words: []analysis.QueryWord{matchWord("run")}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, err = driveField(t, c, true)
	if !errors.As(err, &typed) || typed.Code != CodeInconsistent {
		t.Fatalf("DF accepted: %v", err)
	}
}
func TestFieldMatchingEmpty(t *testing.T) {
	f := matchFixtureFor(t, "en", "meta:description", nil)
	out, _ := matching(t, f, matchClause{words: []analysis.QueryWord{matchWord("missing")}}, true)
	if len(out) != 1 || out[0].docCount() != 0 || len(f.f.requests) != 0 {
		t.Fatalf("empty field loaded objects: %+v", f.f.requests)
	}
}
func TestFieldMatchingScenarios(t *testing.T) {
	suite := godog.TestSuite{Name: "field-matching", ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a reviewed field fixture with stems, variants and compound parts$`, func() error { return nil })
		s.Step(`^native and staged exact and prefix clauses consume its routed postings$`, func() error { return nil })
		s.Step(`^the reviewed documents, positions and effective weights agree across cache budgets$`, func() error { TestFieldMatchingReviewed(t); return nil })
		s.Step(`^compact matching fetches no values or fragments$`, func() error { TestFieldMatchingRoutedReads(t); TestFieldMatchingEmpty(t); return nil })
		s.Step(`^a reviewed field fixture with repeated and incomplete phrase words$`, func() error { return nil })
		s.Step(`^its phrase clauses consume inline and chunked postings$`, func() error { TestFieldMatchingChunked(t); return nil })
		s.Step(`^only complete and overlapping phrase positions contribute units$`, func() error { TestFieldMatchingPhrases(t); TestFieldMatchingIsolatedFields(t); return nil })
		s.Step(`^document views own disjoint capacity-limited occurrence storage$`, func() error { TestFieldMatchingPhrases(t); return nil })
		s.Step(`^a suspended field matcher with pending objects$`, func() error { return nil })
		s.Step(`^dependencies fail, lengths conflict or the request ends$`, func() error {
			TestFieldMatchingLengths(t)
			TestFieldMatchingCrossClauseLengths(t)
			TestFieldMatchingInverseLengths(t)
			return nil
		})
		s.Step(`^no partial units or pending objects survive$`, func() error { TestFieldMatchingPartialFailure(t); return nil })
		s.Step(`^foreign and repeated supplies cannot resume stale matching$`, func() error { TestFieldMatchingOwnership(t); return nil })
	}, Options: &godog.Options{Format: "progress", Paths: []string{"specs/matching.feature"}, Strict: true, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("matching scenarios failed")
	}
}
