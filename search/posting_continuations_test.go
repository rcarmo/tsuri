package search

import (
	"context"
	"errors"
	"fmt"
	"math"
	"reflect"
	"sort"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/tree"
)

func mixedPostingFixture(t testing.TB) *queryFixture {
	t.Helper()
	docs := make([]index.Document, 2400)
	for i := range docs {
		id := uint32(i * 1000)
		body := "red blue"
		if i == 1 {
			id, body = 7, "red blue rare"
		}
		if i == len(docs)-1 {
			id, body = ^uint32(0), "red blue rare"
		}
		docs[i] = queryDocument(t, id, body, "", nil)
	}
	f := queryFixtureFor(t, docs, nil)
	terms := map[string]bool{}
	c := tree.Collection{Role: format.RoleTerms, Context: format.Context{Profile: "en"}}
	for _, row := range auditRows(t, f, c, profileIndexOf(t, f, 0).Terms) {
		term := row.(format.Term)
		if term.Field != 0 {
			continue
		}
		terms[term.Key] = term.Body.Chunked
	}
	if !terms["red"] || terms["rare"] || len(terms) != 3 {
		t.Fatalf("fixture is not mixed inline/chunked: %v", terms)
	}
	f.f.requests = nil
	return f
}

func TestMixedPostingQuery(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	f := mixedPostingFixture(t)
	kinds := map[string]format.Kind{}
	for _, o := range f.generation.Objects {
		kinds[o.Descriptor.Path()] = o.Descriptor.Kind
	}
	for _, budget := range []int64{-1, 1, 0} {
		for _, staged := range []bool{false, true} {
			for _, tc := range []struct {
				text      string
				positions []uint32
				weights   []float64
				dfs       []float64
				tfs       []float64
			}{
				{"red rare", []uint32{0, 2}, []float64{24, 24}, []float64{2400, 2}, []float64{1, 1}},
				{"red rar*", []uint32{0, 2}, []float64{24, 18}, []float64{2400, 2}, []float64{1, .75}},
				{`"blue rare"`, []uint32{1, 2}, []float64{24, 24}, []float64{2, 2}, []float64{1, 1}},
			} {
				t.Run(fmt.Sprintf("%d/%v/%s", budget, staged, tc.text), func(t *testing.T) {
					f.e.resetObjects()
					f.e.options.CacheBytes = budget
					f.f.requests = nil
					req := Request{Text: tc.text, Profile: "en"}
					var out Response
					var err error
					if staged {
						out, err = driveQuery(t, f.e.BeginQuery(req))
					} else {
						out, err = f.e.Query(context.Background(), req)
					}
					if err != nil || out.Total != 2 || !reflect.DeepEqual(queryIDs(out), []uint32{^uint32(0), 7}) {
						t.Fatalf("A-SC026-015: query=%+v err=%v", out, err)
					}
					// Independent complete-unit DF and input-derived average, before conjunction.
					score := 0.0
					for i, df := range tc.dfs {
						tf := tc.tfs[i]
						score += math.Log(1+(2400-df+.5)/(df+.5)) * tf * 2.2 / (tf + 1.2*(.25+.75*3/(4802.0/2400)))
					}
					for _, r := range out.Results {
						if math.Abs(r.Score-score) > 1e-10 || !reflect.DeepEqual(r.Positions, tc.positions) || !reflect.DeepEqual(r.Weights, tc.weights) || r.Reference().WordCount != 3 || len(r.Locations) != 1 || r.Locations[0].Field != "body" {
							t.Fatalf("A-SC026-015: result=%+v score=%g", r, score)
						}
					}
					chunks := 0
					for _, n := range f.f.requests {
						switch kinds[n.Path] {
						case format.KindProfileIndex, format.KindNode, format.KindTermLeaf:
						case format.KindPostingChunk:
							chunks++
						default:
							t.Fatalf("compact query fetched %s kind%d", n.Path, kinds[n.Path])
						}
					}
					if chunks < 2 || f.e.CacheStats().PendingObjects != 0 {
						t.Fatal("chunk traversal/admission was not exercised")
					}
					if budget < 0 && f.e.CacheStats().ResidentObjects != 0 {
						t.Fatal("disabled cache retained objects")
					}
				})
			}
		}
	}
}

type postingRouteFixture struct {
	e       *Engine
	f       *metadataFixture
	c       tree.Collection
	root    format.Root
	records map[format.Digest]format.Record
	rows    []format.Posting
}

func canonicalPostingFixture(t *testing.T) *postingRouteFixture {
	t.Helper()
	e, f, _ := objectFixture(t)
	c := tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: "0", Key: "common"}}
	var items []tree.Item
	var rows []format.Posting
	for i := range 4000 {
		id := uint32(i * 1000000)
		if i == 1 {
			id = 7
		}
		if i == 3999 {
			id = ^uint32(0)
		}
		positions := make([]uint32, 64)
		for p := range positions {
			if p > 0 {
				positions[p] = 1
			}
		}
		dp := format.DocPosting{DocID: id, Runs: []format.DocRun{{Weight: 24, Surface: "common", Positions: positions}}}
		item, err := c.Item(dp)
		if err != nil {
			t.Fatal(err)
		}
		absPos := make([]uint32, 64)
		for p := range absPos {
			absPos[p] = uint32(p)
		}
		rows = append(rows, format.Posting{DocDelta: id, Runs: []format.Run{{Weight: 24, Positions: absPos}}})
		items = append(items, item)
	}
	built, err := tree.Build(context.Background(), c, items)
	if err != nil {
		t.Fatal(err)
	}
	records := map[format.Digest]format.Record{}
	chunks := 0
	for _, o := range built.Objects {
		f.files[o.Descriptor.Path()] = o.Stored
		r, err := format.DecodeRecord(o.Stored, o.Descriptor, c.Context)
		if err != nil {
			t.Fatal(err)
		}
		records[o.Descriptor.Digest] = r
		if o.Descriptor.Kind == format.KindPostingChunk {
			chunks++
		}
	}
	if chunks < 3 {
		t.Fatalf("fixture needs at least three canonical posting chunks: %d", chunks)
	}
	f.requests = nil
	return &postingRouteFixture{e: e, f: f, c: c, root: built.Root, records: records, rows: rows}
}

func postingRouteOracle(f *postingRouteFixture, low, high uint32) (paths []string) {
	var walk func([]format.Entry)
	walk = func(entries []format.Entry) {
		for _, entry := range entries {
			if entry.High.ID < low || entry.Low.ID > high {
				continue
			}
			paths = append(paths, entry.Child.Path())
			if node, ok := f.records[entry.Child.Digest].(*format.Node); ok {
				walk(node.Entries)
			}
		}
	}
	walk(f.root.Entries)
	return
}

func TestPostingRouteContinuation(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	f := canonicalPostingFixture(t)
	for _, budget := range []int64{-1, 1, 0} {
		for _, staged := range []bool{false, true} {
			for _, bounds := range [][2]uint32{{0, ^uint32(0)}, {7, 7}, {^uint32(0), ^uint32(0)}, {8, 9}, {7, 5000000}} {
				t.Run(fmt.Sprintf("%d/%v/%d-%d", budget, staged, bounds[0], bounds[1]), func(t *testing.T) {
					f.e.resetObjects()
					f.e.options.CacheBytes = budget
					f.f.requests = nil
					low, high := format.IDKey(bounds[0]), format.IDKey(bounds[1])
					q := f.e.beginRequest()
					cursor, err := newRoute(context.Background(), q, f.c, f.root, routeSpan{Low: &low, High: &high})
					if err != nil {
						t.Fatal(err)
					}
					wantPaths := postingRouteOracle(f, bounds[0], bounds[1])
					var want []format.Posting
					for _, row := range f.rows {
						if row.DocDelta >= bounds[0] && row.DocDelta <= bounds[1] {
							want = append(want, row)
						}
					}
					var got []format.Posting
					var token uint64
					for {
						var s routeStep
						if staged {
							s, err = cursor.Next(context.Background())
						} else {
							s, err = cursor.runNext(context.Background())
						}
						if err != nil {
							t.Fatal(err)
						}
						if s.Need != nil {
							n := *s.Need
							again, e := cursor.Next(context.Background())
							if e != nil || again.Need == nil || *again.Need != n || n.Token <= token {
								t.Fatal("unstable or nonmonotonic need")
							}
							token = n.Token
							raw, e := f.f.Fetch(context.Background(), n.Path, n.Limit)
							if err = cursor.Supply(context.Background(), n, raw, e); err != nil {
								t.Fatal(err)
							}
							continue
						}
						if s.Done {
							break
						}
						chunk, ok := s.Leaf.(*format.PostingChunk)
						if !ok {
							t.Fatalf("not posting chunk: %T", s.Leaf)
						}
						var id uint32
						for _, row := range chunk.Postings {
							id += row.DocDelta
							if id < bounds[0] || id > bounds[1] {
								continue
							}
							row.DocDelta = id
							row.Runs = append([]format.Run(nil), row.Runs...)
							for j := range row.Runs {
								row.Runs[j].Positions = append([]uint32(nil), row.Runs[j].Positions...)
								var p uint32
								for k, d := range row.Runs[j].Positions {
									p += d
									row.Runs[j].Positions[k] = p
								}
							}
							got = append(got, row)
						}
						bounded(t, f.e)
					}
					var paths []string
					for _, n := range f.f.requests {
						paths = append(paths, n.Path)
					}
					if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(paths, wantPaths) {
						t.Fatalf("A-SC026-019: rows%d/%d paths%v/%v", len(got), len(want), paths, wantPaths)
					}
					if cursor.loading != nil || cursor.stack != nil || len(q.routes) != 0 {
						t.Fatal("completed route retained scratch")
					}
					if err = q.finish(context.Background()); err != nil {
						t.Fatal(err)
					}
					if budget < 0 && f.e.CacheStats().ResidentObjects != 0 {
						t.Fatal("disabled cache retained postings")
					}
				})
			}
		}
	}
}

func TestPostingCachedContext(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	f := canonicalPostingFixture(t)
	var descriptor format.Descriptor
	var parent format.Entry
	var level uint8
	var find func([]format.Entry, uint8)
	find = func(entries []format.Entry, l uint8) {
		for _, entry := range entries {
			if entry.Child.Kind == format.KindPostingChunk {
				descriptor, parent, level = entry.Child, entry, l
				return
			}
			find(f.records[entry.Child.Digest].(*format.Node).Entries, l-1)
			if descriptor.Kind != 0 {
				return
			}
		}
	}
	find(f.root.Entries, f.root.Level-1)
	for _, resident := range []bool{false, true} {
		for _, mode := range []string{"analyser", "profile", "field", "key", "descriptor", "count", "low", "high", "level"} {
			t.Run(fmt.Sprintf("resident-%v/%s", resident, mode), func(t *testing.T) {
				f.e.resetObjects()
				q := f.e.beginRequest()
				cursor := q.recordCursor(descriptor, f.c.Context, nil)
				if _, err := cursor.run(context.Background()); err != nil {
					t.Fatal(err)
				}
				if resident {
					if err := q.finish(context.Background()); err != nil {
						t.Fatal(err)
					}
					q = f.e.beginRequest()
				}
				f.f.requests = nil
				before := f.e.CacheStats()
				d, contextual, entry, l := descriptor, f.c.Context, parent, level
				want := format.CodeInvalid
				switch mode {
				case "analyser":
					contextual.Analyser = "wrong"
					want = format.CodeAnalyser
				case "profile":
					contextual.Profile = "pt"
					want = format.CodeAnalyser
				case "field":
					contextual.Field = "title"
					want = format.CodeAnalyser
				case "key":
					contextual.Key = "other"
				case "descriptor":
					d.DecodedSize++
					want = format.CodeDescriptor
				case "count":
					entry.Count++
				case "low":
					entry.Low = format.IDKey(entry.Low.ID + 1)
				case "high":
					entry.High = format.IDKey(entry.High.ID - 1)
				case "level":
					l++
				}
				got, err := q.recordCursor(d, contextual, func(r format.Record) error { return tree.CheckChild(f.c, entry, l, r) }).run(context.Background())
				after := f.e.CacheStats()
				if got != nil || CodeOf(err) != want || len(f.f.requests) != 0 || q.live || after.PendingObjects != 0 {
					t.Fatalf("A-SC026-018: record%T err%v cache%+v", got, err, after)
				}
				if resident && (after.ResidentObjects != before.ResidentObjects || after.ResidentBytes != before.ResidentBytes) {
					t.Fatal("context failure damaged admitted chunks")
				}
			})
		}
	}
}

func TestPostingMatcherLateFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, staged := range []bool{false, true} {
		f := canonicalPostingFixture(t)
		paths := postingRouteOracle(f, 0, ^uint32(0))
		last := paths[len(paths)-1]
		collection := tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en"}}
		sDocs := make([]uint32, 4000)
		sPrim := make([]uint32, 4000)
		var prevID uint32
		for i, r := range f.rows {
			d := r.DocDelta
			if i > 0 {
				d -= prevID
			}
			prevID = r.DocDelta
			sDocs[i] = d
			sPrim[i] = 24 * 64
		}
		item, err := collection.Item(format.Term{Key: "common", Field: 0, DF: 4000, Body: format.PostingBody{Chunked: true, Root: f.root, SummaryDocs: sDocs, SummaryPrimary: sPrim, SummaryVariant: make([]uint32, 4000)}})
		if err != nil {
			t.Fatal(err)
		}
		built, err := tree.Build(context.Background(), collection, []tree.Item{item})
		if err != nil {
			t.Fatal(err)
		}
		for _, o := range built.Objects {
			f.f.files[o.Descriptor.Path()] = o.Stored
		}
		raw := append([]byte(nil), f.f.files[last]...)
		raw[len(raw)-1] ^= 1
		f.f.files[last] = raw
		f.e.options.CacheBytes = -1
		q := f.e.beginRequest()
		c, err := matcherFor(context.Background(), q, "en", testField{Field: format.Field{Name: "body", Documents: 4000, TotalWords: 4000 * 64}, Terms: built.Root}, matchClause{words: []analysis.QueryWord{matchWord("common")}}, nil)
		if err != nil {
			t.Fatal(err)
		}
		units, err := driveField(t, c, staged)
		var typed *Error
		if !errors.As(err, &typed) || typed.Code != format.CodeDigest || typed.Path != last || units != nil || q.live || len(q.seen) != 0 {
			t.Fatalf("A-SC026-020: late failure=%v", err)
		}
		var got []string
		for _, n := range f.f.requests {
			if _, ok := f.records[format.Digest(n.Path[len("objects/"):len(n.Path)-len(".cbor.gz")])]; ok {
				got = append(got, n.Path)
			}
		}
		if !reflect.DeepEqual(got, paths) || c.terms != nil || c.postings != nil || c.leaf != nil || c.current != nil || len(q.routes) != 0 || len(q.matchers) != 0 || f.e.CacheStats().PendingObjects != 0 || f.e.CacheStats().ResidentObjects != 0 {
			t.Fatal("failed matcher retained partial posting work")
		}
	}
}

func TestVerifyPostingLateFailure(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	f := mixedPostingFixture(t)
	var chunks []string
	for _, o := range f.generation.Objects {
		if o.Descriptor.Kind == format.KindPostingChunk {
			chunks = append(chunks, o.Descriptor.Path())
		}
	}
	sort.Strings(chunks)
	if len(chunks) < 2 {
		t.Fatal("no late posting dependency")
	}
	// Observe the actual complete audit order, then damage its final posting chunk.
	if _, err := Verify(context.Background(), f.f); err != nil {
		t.Fatal(err)
	}
	last := ""
	for _, n := range f.f.requests {
		for _, p := range chunks {
			if n.Path == p {
				last = p
			}
		}
	}
	if last == "" {
		t.Fatal("audit did not visit posting chunks")
	}
	saved := append([]byte(nil), f.f.files[last]...)
	for _, mode := range []string{"missing", "corrupt"} {
		t.Run(mode, func(t *testing.T) {
			if mode == "missing" {
				delete(f.f.files, last)
			} else {
				raw := append([]byte(nil), saved...)
				raw[len(raw)-1] ^= 1
				f.f.files[last] = raw
			}
			f.f.requests = nil
			paths, err := Verify(context.Background(), f.f)
			var typed *Error
			want := CodeFetch
			if mode == "corrupt" {
				want = format.CodeDigest
			}
			if !errors.As(err, &typed) || typed.Code != want || typed.Path != last || len(paths) != 0 {
				t.Fatalf("A-SC026-021: late failure paths%d err%v", len(paths), err)
			}
			visited := 0
			for _, n := range f.f.requests {
				for _, p := range chunks {
					if n.Path == p {
						visited++
					}
				}
			}
			if visited < 2 {
				t.Fatal("failure occurred before earlier posting chunks")
			}
			f.f.files[last] = saved
			paths, err = Verify(context.Background(), f.f)
			if err != nil || len(paths) != len(f.generation.Objects)+1 {
				t.Fatalf("repaired closure paths%d err%v", len(paths), err)
			}
		})
	}
}
