package search

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"reflect"
	"sort"
	"strconv"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"github.com/cucumber/godog"
)

type queryFixture struct {
	e          *Engine
	f          *metadataFixture
	generation index.GenerationResult
	now        time.Time
}

func queryDocument(t testing.TB, id uint32, body, title string, meta map[string]string) index.Document {
	t.Helper()
	extraction, err := analysis.ExtractText(body, "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	if meta != nil {
		extraction.Fields = &analysis.Fields{Meta: meta}
	}
	return index.Document{ID: id, URL: fmt.Sprintf("/%d", id), Title: title, Extraction: extraction}
}
func queryFixtureFor(t testing.TB, docs []index.Document, metadata []string) *queryFixture {
	t.Helper()
	g, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "queries", Revision: 1, Metadata: metadata}, docs)
	if err != nil {
		t.Fatal(err)
	}
	f, _, _ := fixture(t)
	for _, o := range g.Objects {
		f.files[o.Descriptor.Path()] = o.Stored
	}
	setHead(t, f, format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: g.ManifestObject.Descriptor.Path(), Digest: g.ManifestObject.Descriptor.Digest, Size: g.ManifestObject.Descriptor.StoredSize}})
	result := &queryFixture{f: f, generation: g, now: time.Unix(100, 0)}
	e, err := OpenWith(context.Background(), f, Options{Now: func() time.Time { return result.now }})
	if err != nil {
		t.Fatal(err)
	}
	result.e = e
	f.requests = nil
	return result
}
func profileIndexOf(t testing.TB, f *queryFixture, idx int) format.ProfileIndex {
	t.Helper()
	pref := f.e.manifest.Profiles[idx]
	raw, ok := f.f.files[pref.Index.Path()]
	if !ok {
		t.Fatalf("missing profile index %s", pref.Index.Path())
	}
	rec, err := format.DecodeRecord(raw, pref.Index, format.Context{Profile: pref.Name})
	if err != nil {
		t.Fatal(err)
	}
	return *rec.(*format.ProfileIndex)
}

func mutateProfileIndex(t testing.TB, f *queryFixture, idx int, edit func(*format.ProfileIndex)) {
	t.Helper()
	pi := profileIndexOf(t, f, idx)
	edit(&pi)
	piRaw, piDesc, err := format.Encode(pi)
	if err != nil {
		t.Fatal(err)
	}
	f.f.files[piDesc.Path()] = piRaw
	f.generation.Manifest.Profiles[idx] = format.ProfileRef{Name: pi.Name, Documents: pi.Documents, Index: piDesc}
	mRaw, mDesc, err := format.Encode(f.generation.Manifest)
	if err != nil {
		t.Fatal(err)
	}
	f.f.files[mDesc.Path()] = mRaw
	h := format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: format.FileRef{Path: mDesc.Path(), Digest: mDesc.Digest, Size: mDesc.StoredSize}}
	setHead(t, f.f, h)
	f.e.head = h
	mCopy := f.generation.Manifest
	f.e.manifest = &mCopy
	f.e.resetObjects()
	f.f.requests = nil
}

func lookupPageRow(t testing.TB, f *queryFixture, idx int, id uint32) (format.PageRow, []string) {
	t.Helper()
	pi := profileIndexOf(t, f, idx)
	c := index.PagesCollection(pi.Name)
	var paths []string
	entries := pi.Pages.Entries
	for len(entries) > 0 {
		var d format.Descriptor
		for _, e := range entries {
			if e.Low.ID <= id && id <= e.High.ID {
				d = e.Child
				break
			}
		}
		if d.Digest == "" {
			t.Fatalf("missing page route for %d", id)
		}
		paths = append(paths, d.Path())
		rec, err := format.DecodeRecord(f.f.files[d.Path()], d, c.Context)
		if err != nil {
			t.Fatal(err)
		}
		if node, ok := rec.(*format.Node); ok {
			entries = node.Entries
			continue
		}
		var abs uint32
		for _, r := range rec.(*format.PageLeaf).Pages {
			abs += r.DocDelta
			if abs == id {
				r.DocDelta = abs
				return r, paths
			}
		}
		break
	}
	t.Fatalf("page row %d not found", id)
	return format.PageRow{}, nil
}

func reviewedQueryFixture(t testing.TB) *queryFixture {
	return queryFixtureFor(t, []index.Document{
		queryDocument(t, 0, "red red blue", "blue", map[string]string{"description": "red blue"}),
		queryDocument(t, 7, "red green", "red blue", nil),
		queryDocument(t, 99, "blue", "blue", map[string]string{"description": "green"}),
		queryDocument(t, sparseID, "green", "red", map[string]string{"description": "blue"}),
	}, []string{"description"})
}
func driveQuery(t testing.TB, c *QueryCursor) (Response, error) {
	t.Helper()
	ctx := context.Background()
	for {
		step, err := c.Next(ctx)
		if err != nil {
			return Response{}, err
		}
		if step.Done {
			return step.Response, nil
		}
		if step.Need == nil {
			return Response{}, errors.New("no query need")
		}
		n := *step.Need
		again, err := c.Next(ctx)
		if err != nil || again.Need == nil || *again.Need != n {
			return Response{}, fmt.Errorf("unstable query need: %v", err)
		}
		raw, fetchErr := c.e.fetcher.Fetch(ctx, n.Path, n.Limit)
		if err = c.Supply(ctx, n, raw, fetchErr); err != nil {
			return Response{}, err
		}
	}
}
func queryIDs(r Response) []uint32 {
	var ids []uint32
	for _, r := range r.Results {
		ids = append(ids, r.DocID)
	}
	return ids
}
func TestQuerySyntax(t *testing.T) {
	cases := []struct {
		text     string
		words    []int
		prefixes []string
		surfaces []string
	}{
		{" red\u2003blue\u00a0green ", []int{1, 1, 1}, []string{"", "", ""}, []string{"red", "blue", "green"}},
		{`red"blue green"tail`, []int{1, 2, 1}, []string{"", "", ""}, []string{"red", "blue", "green", "tail"}},
		{`"red*** blue*`, []int{2}, []string{""}, []string{"red", "blue"}},
		{`"... red"`, []int{1}, []string{""}, []string{"red"}},
		{`"..." ***`, nil, nil, nil},
		{`réd*** blue`, []int{1, 1}, []string{"red", ""}, []string{"réd", "blue"}},
		{`"red" "blue"`, []int{1, 1}, []string{"", ""}, []string{"red", "blue"}},
	}
	for _, tc := range cases {
		t.Run(tc.text, func(t *testing.T) {
			clauses := parseQuery(tc.text, "en")
			var words []int
			var prefixes, surfaces []string
			for _, c := range clauses {
				words = append(words, len(c.words))
				prefixes = append(prefixes, c.prefix)
				for _, w := range c.words {
					surfaces = append(surfaces, w.Terms[0].Surface)
				}
			}
			if !reflect.DeepEqual(words, tc.words) || !reflect.DeepEqual(prefixes, tc.prefixes) || !reflect.DeepEqual(surfaces, tc.surfaces) {
				t.Fatalf("syntax=%v %q %q", words, prefixes, surfaces)
			}
		})
	}
}
func TestQueryEligibility(t *testing.T) {
	cases := []struct {
		text string
		ids  []uint32
	}{
		{"red blue", []uint32{0, 7, sparseID}},
		{`"red blue"`, []uint32{0, 7}},
		{`"red red"`, []uint32{0}},
		{"re* blu*", []uint32{0, 7, sparseID}},
		{"absent red", nil}, {"", nil}, {`"..."`, nil},
	}
	for _, budget := range []int64{-1, 1, 0} {
		for _, tc := range cases {
			t.Run(fmt.Sprintf("%d/%s", budget, tc.text), func(t *testing.T) {
				f := reviewedQueryFixture(t)
				f.e.options.CacheBytes = budget
				var previous Response
				for _, staged := range []bool{false, true} {
					f.f.requests = nil
					var response Response
					var err error
					if staged {
						response, err = driveQuery(t, f.e.BeginQuery(Request{Text: tc.text, Profile: "en"}))
					} else {
						response, err = f.e.Query(context.Background(), Request{Text: tc.text, Profile: "en"})
					}
					if err != nil {
						t.Fatal(err)
					}
					ids := queryIDs(response)
					sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
					if !reflect.DeepEqual(ids, tc.ids) || response.Total != len(tc.ids) {
						t.Fatalf("IDs=%v total=%d want=%v", ids, response.Total, tc.ids)
					}
					if staged && !reflect.DeepEqual(previous, response) {
						t.Fatal("native/staged query mismatch")
					}
					previous = response
					assertCompactQueryReads(t, f)
					if f.e.CacheStats().PendingObjects != 0 {
						t.Fatal("query did not finish admission")
					}
				}
			})
		}
	}
	f := reviewedQueryFixture(t)
	for _, profile := range []string{"", "pt", "en-GB", "absent"} {
		r, err := f.e.Query(context.Background(), Request{Text: "red", Profile: profile})
		if err != nil || len(r.Results) != 0 || r.Total != 0 {
			t.Fatalf("unknown profile=%q %+v %v", profile, r, err)
		}
	}
}
func assertCompactQueryReads(t testing.TB, f *queryFixture) {
	t.Helper()
	kinds := map[string]format.Kind{}
	for _, o := range f.generation.Objects {
		kinds[o.Descriptor.Path()] = o.Descriptor.Kind
	}
	for _, n := range f.f.requests {
		switch kinds[n.Path] {
		case format.KindProfileIndex, format.KindNode, format.KindTermLeaf, format.KindPostingChunk:
		default:
			t.Fatalf("compact query fetched %s kind%d", n.Path, kinds[n.Path])
		}
	}
}

type oracleQuery struct {
	Query, Profile string
	Results        []struct {
		URL       string
		Score     float64
		Positions []uint32
	}
}

func rankingOracle(t testing.TB) []oracleQuery {
	t.Helper()
	raw, err := os.ReadFile("testdata/ranking-expected.json")
	if err != nil {
		t.Fatal(err)
	}
	var result struct {
		Ranking string
		Queries []oracleQuery
	}
	if err = json.Unmarshal(raw, &result); err != nil {
		t.Fatal(err)
	}
	if result.Ranking != format.Ranking {
		t.Fatal("wrong ranking vector")
	}
	return result.Queries
}
func TestQueryRankingOracle(t *testing.T) {
	for _, text := range []string{"red blue", `"red blue"`} {
		f := reviewedQueryFixture(t)
		out, err := f.e.Query(context.Background(), Request{Text: text, Profile: "en"})
		if err != nil {
			t.Fatal(err)
		}
		scores := map[uint32]float64{}
		for _, vector := range rankingOracle(t) {
			use := vector.Query == "red blue"
			if text == "red blue" {
				use = vector.Query == "red" || vector.Query == "blue"
			}
			if !use {
				continue
			}
			for _, r := range vector.Results {
				id, err := strconv.ParseUint(r.URL, 10, 32)
				if err != nil {
					t.Fatal(err)
				}
				scores[uint32(id)] += r.Score
			}
		}
		if len(out.Results) == 0 {
			t.Fatal("ranking returned no results")
		}
		for i, r := range out.Results {
			if math.Abs(r.Score-scores[r.DocID]) > 1e-12 {
				t.Fatalf("%s document%d score %.17g want %.17g", text, r.DocID, r.Score, scores[r.DocID])
			}
			if i > 0 && (r.Score > out.Results[i-1].Score || r.Score == out.Results[i-1].Score && r.DocID < out.Results[i-1].DocID) {
				t.Fatal("incorrect relevance order")
			}
		}
	}
	// Equal scores break by canonical URL (via ProfileIndex.URLRanks, zero extra fetches), then DocID!
	dA := queryDocument(t, 99, "red", "", nil)
	dA.URL = "/a-first"
	dB := queryDocument(t, sparseID, "red", "", nil)
	dB.URL = "/b-middle"
	dC := queryDocument(t, 7, "red", "", nil)
	dC.URL = "/c-last"
	f := queryFixtureFor(t, []index.Document{dC, dA, dB}, nil)
	f.f.requests = nil
	r, err := f.e.Query(context.Background(), Request{Text: "red", Profile: "en"})
	if err != nil || !reflect.DeepEqual(queryIDs(r), []uint32{99, sparseID, 7}) {
		t.Fatalf("URL tie-break order=%v %v", queryIDs(r), err)
	}
	assertCompactQueryReads(t, f)
}
func TestQueryLocations(t *testing.T) {
	f := reviewedQueryFixture(t)
	response, err := f.e.Query(context.Background(), Request{Text: `"red blue" red`, Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	if len(response.Results) != 2 {
		t.Fatal("wrong phrase conjunction", queryIDs(response))
	}
	for _, r := range response.Results {
		if r.Reference().Generation != string(f.e.Generation()) || r.Reference().Profile != "en" || r.Reference().DocID != r.DocID {
			t.Fatal("unbound reference")
		}
		for i, loc := range r.Locations {
			if i > 0 && r.Locations[i-1].Field >= loc.Field {
				t.Fatal("unsorted field identities")
			}
			if len(loc.Positions) != cap(loc.Positions) || len(loc.Weights) != cap(loc.Weights) || len(loc.Positions) != len(loc.Weights) {
				t.Fatal("uncapped locations")
			}
		}
		if r.DocID == 0 {
			if !reflect.DeepEqual(r.Positions, []uint32{0, 1, 2}) || !reflect.DeepEqual(r.Weights, []float64{24, 24, 24}) {
				t.Fatal("body locations", r.Positions, r.Weights)
			}
			want := []FieldLocation{{Field: "body", WordCount: 3, Positions: []uint32{0, 1, 2}, Weights: []float64{24, 24, 24}}, {Field: "meta:description", WordCount: 2, Positions: []uint32{0, 1}, Weights: []float64{24, 24}}}
			if !reflect.DeepEqual(r.Locations, want) {
				t.Fatalf("locations=%+v want=%+v", r.Locations, want)
			}
		}
	}
}
func TestQueryPages(t *testing.T) {
	var docs []index.Document
	for i := range 120 {
		docs = append(docs, queryDocument(t, uint32(i*10000000), "red red blue", "red", nil))
	}
	f := queryFixtureFor(t, docs, nil)
	ctx := context.Background()
	all, err := f.e.Query(ctx, Request{Text: "red", Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	for _, page := range []Page{{}, {Offset: 3, Limit: 2}, {Offset: 119, Limit: 2}, {Offset: 120, Limit: 1}, {Offset: int(^uint(0) >> 1), Limit: 1000}} {
		c := f.e.BeginQuery(Request{Text: "red", Profile: "en", Page: &page})
		out, err := driveQuery(t, c)
		if err != nil {
			t.Fatal(err)
		}
		if out.Total != 120 {
			t.Fatal("wrong total")
		}
		limit := page.Limit
		if limit == 0 {
			limit = 20
		}
		start := min(page.Offset, len(all.Results))
		end := start + min(limit, len(all.Results)-start)
		if !reflect.DeepEqual(out.Results, all.Results[start:end]) && len(out.Results)+end-start != 0 {
			t.Fatalf("page%+v has wrong results", page)
		}
		bound := min(len(docs), min(page.Offset, len(docs))+limit)
		if c.peakCandidates > bound {
			t.Fatalf("retained %d > %d", c.peakCandidates, bound)
		}
		positions := 0
		for _, r := range out.Results {
			for _, l := range r.Locations {
				positions += len(l.Positions)
			}
		}
		if c.materialisedPositions != positions {
			t.Fatalf("materialised %d positions, selected %d", c.materialisedPositions, positions)
		}
	}
}
func TestQueryResultOwnership(t *testing.T) {
	f := reviewedQueryFixture(t)
	req := Request{Text: "red blue", Profile: "en"}
	first, err := f.e.Query(context.Background(), req)
	if err != nil || len(first.Results) < 2 {
		t.Fatalf("no results %v", err)
	}
	original, err := f.e.Query(context.Background(), req)
	if err != nil {
		t.Fatal(err)
	}
	r := &first.Results[0]
	reference := r.Reference()
	if len(reference.Locations) == 0 {
		t.Fatal("reference lost fields")
	}
	reference.Locations[0].Weights[0] = 999
	reference.Locations[0].Positions[0] = 99
	if reflect.DeepEqual(reference.Locations, r.Locations) {
		t.Fatal("reference aliases result")
	}
	for i := range r.Positions {
		r.Positions[i] = 99
		r.Weights[i] = 999
	}
	for i := range r.Locations {
		for j := range r.Locations[i].Positions {
			r.Locations[i].Positions[j] = 99
			r.Locations[i].Weights[j] = 999
		}
	}
	if !reflect.DeepEqual(first.Results[1:], original.Results[1:]) {
		t.Fatal("one result changed another")
	}
	later, err := f.e.Query(context.Background(), req)
	if err != nil || !reflect.DeepEqual(later, original) {
		t.Fatal("mutation reached cache")
	}
}
func TestQueryValidation(t *testing.T) {
	f := reviewedQueryFixture(t)
	for _, req := range []Request{{Text: "red", Profile: "en", Page: &Page{Offset: -1}}, {Text: "red", Profile: "en", Page: &Page{Limit: -1}}, {Text: "red", Profile: "en", Page: &Page{Limit: 1001}}, {Text: string([]byte{255}), Profile: "en"}, {Text: "red", Profile: string([]byte{255})}} {
		f.f.requests = nil
		r, err := f.e.Query(context.Background(), req)
		var typed *Error
		if !errors.As(err, &typed) || typed.Code != format.CodeInvalid || r.Total != 0 || len(r.Results) != 0 || len(f.f.requests) != 0 {
			t.Fatalf("invalid request accepted: %+v %v", r, err)
		}
	}
	var unopened Engine
	if _, err := unopened.Query(context.Background(), Request{Text: "red", Profile: "en"}); err == nil {
		t.Fatal("unopened query accepted")
	}
}
func TestQueryScenarios(t *testing.T) {
	suite := godog.TestSuite{Name: "text-query", ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^reviewed Unicode words, quotes and prefix syntax$`, func() error { TestQuerySyntax(t); return nil })
		s.Step(`^queries match complete clauses across separate field trees$`, func() error { return nil })
		s.Step(`^documents satisfy every clause and phrases stay inside one field$`, func() error { TestQueryEligibility(t); return nil })
		s.Step(`^compact responses fetch no statistics, values or fragments$`, func() error { TestQueryEligibility(t); return nil })
		s.Step(`^hand-counted field lengths and independent ranking vectors$`, func() error { return nil })
		s.Step(`^native and staged queries rank conjunctions and phrases$`, func() error { return nil })
		s.Step(`^scores match the vectors before intersection and ties use canonical URLs$`, func() error { TestQueryRankingOracle(t); return nil })
		s.Step(`^fields keep local lengths, positions and maximum effective weights$`, func() error { TestQueryLocations(t); return nil })
		s.Step(`^a sparse-ID corpus with matching documents outside a page$`, func() error { return nil })
		s.Step(`^relevance pages select their exact totals and bounds$`, func() error { TestQueryPages(t); return nil })
		s.Step(`^only selected results own capped independent slices and references$`, func() error { TestQueryResultOwnership(t); return nil })
		s.Step(`^changing results cannot affect cached postings or another query$`, func() error { TestQueryResultOwnership(t); return nil })
		s.Step(`^an expired snapshot and a suspended query$`, func() error { return nil })
		s.Step(`^refresh or later dependencies fail, cancel or replace that query$`, func() error { TestQueryLifecycle(t); return nil })
		s.Step(`^the query returns no partial response or pending objects$`, func() error { TestQueryLifecycle(t); return nil })
		s.Step(`^invalid page bounds and foreign supplies cannot begin or resume matching$`, func() error { TestQueryValidation(t); return nil })
	}, Options: &godog.Options{Format: "progress", Paths: []string{"specs/query.feature"}, Strict: true, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("query scenarios failed")
	}
}

func TestQueryPrefixModes(t *testing.T) {
	ctx := context.Background()
	enEx, err := analysis.ExtractText("The browser performance benchmark measures latency.", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	enOther, err := analysis.ExtractText("The theory of relativity.", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	ptEx, err := analysis.ExtractText("A arquitetura melhora a performance no navegador.", "pt", 24)
	if err != nil {
		t.Fatal(err)
	}
	f := queryFixtureFor(t, []index.Document{
		{ID: 0, URL: "/en-perf", Extraction: enEx},
		{ID: 1, URL: "/en-theory", Extraction: enOther},
		{ID: 2, URL: "/pt-perf", Extraction: ptEx},
	}, nil)

	// Explicit mode: "perfor" does not match "performance" without '*'.
	resp, err := f.e.Run(ctx, Request{Text: "perfor", Profile: "en"})
	if err != nil || resp.Total != 0 {
		t.Fatalf("explicit mode unexpectedly matched partial stem: %+v %v", resp, err)
	}

	// Auto mode: "pe", "perfor", "performan", "perfor " (trailing space) and "perfor bench" all match doc 0!
	for _, q := range []string{"pe", "per", "perfor", "perform", "performa", "performan", "performanc", "performance", "perfor ", "perfor bench", "the perfor"} {
		resp, err := f.e.Run(ctx, Request{Text: q, Profile: "en", Prefix: PrefixAuto})
		if err != nil || resp.Total != 1 || resp.Results[0].DocID != 0 {
			t.Fatalf("PrefixAuto query %q: got total=%d results=%+v err=%v, want doc 0", q, resp.Total, resp.Results, err)
		}
	}

	// Quoted "perfor" stays exact even in PrefixAuto!
	resp, err = f.e.Run(ctx, Request{Text: `"perfor"`, Profile: "en", Prefix: PrefixAuto})
	if err != nil || resp.Total != 0 {
		t.Fatalf("PrefixAuto quoted query matched non-exact prefix: %+v %v", resp, err)
	}

	// "the" in PrefixAuto keeps exact matching (matches doc 0 & 1, does not require expanding "the" when exact matches exist).
	resp, err = f.e.Run(ctx, Request{Text: "the ", Profile: "en", Prefix: PrefixAuto})
	if err != nil || resp.Total != 2 {
		t.Fatalf("PrefixAuto 'the ': got total=%d err=%v, want 2", resp.Total, err)
	}

	// Multi-profile (en + pt) with PrefixAuto matches both English doc 0 and Portuguese doc 2 for "perfor" and "perfor "!
	for _, q := range []string{"perfor", "perfor "} {
		mpResp, err := f.e.Run(ctx, Request{Text: q, Profiles: []string{"en", "pt"}, Prefix: PrefixAuto})
		if err != nil || mpResp.Total != 2 {
			t.Fatalf("multi-profile PrefixAuto %q: got total=%d err=%v, want 2", q, mpResp.Total, err)
		}
	}

	// Invalid prefix mode is rejected with CodeInvalid.
	if _, err := f.e.Run(ctx, Request{Text: "perfor", Profile: "en", Prefix: "bogus"}); CodeOf(err) != format.CodeInvalid {
		t.Fatalf("expected invalid prefix mode error, got %v", err)
	}
}
