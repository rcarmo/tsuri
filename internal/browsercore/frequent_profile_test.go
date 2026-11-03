//go:build !wasm

package browsercore

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/index"
	"gitea.local/rcarmo/tsuri/internal/rewrite/search"
)

const frequentRepeats = 8

// Only the latest measured output survives; cleanup drops it after each case.
var frequentSearchSink search.Response
var frequentWireSink QueryResponse
var frequentJSONSink []byte
var frequentBytesSink int

// This uniform native corpus is independent of the browser Zipf fixture.
// Return public bytes only: plans, sources and private state stay in setup.
func frequentFiles(ctx context.Context, n int) (map[string][]byte, error) {
	if n <= 0 {
		return nil, fmt.Errorf("invalid document count %d", n)
	}
	html := []byte(`<html lang="en"><body><p>` + strings.Repeat("heron salmon river ", frequentRepeats) + `</p></body></html>`)
	docs := make([]index.Document, n)
	for i := range docs {
		key := fmt.Sprintf("frequent-%05d", i)
		ex, err := analysis.ExtractHTML(key, html)
		if err != nil {
			return nil, err
		}
		docs[i] = index.Document{ID: uint32(i), URL: frequentURL(uint32(i)), Extraction: ex}
	}
	generation, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "native-frequent", Revision: 1}, docs)
	if err != nil {
		return nil, err
	}
	files, err := generationFiles(generation)
	if err != nil {
		return nil, err
	}
	return files, nil
}

func frequentURL(id uint32) string { return fmt.Sprintf("/native-frequent/%05d", id) }

type frequentFixture struct {
	engine   *search.Engine
	fetch    *browserMapFetcher
	reactor  *Reactor
	response search.Response
	wire     QueryResponse
	args     []byte
	request  search.Request
}

func frequentWarm(tb testing.TB, n int) *frequentFixture {
	tb.Helper()
	ctx := context.Background()
	files, err := frequentFiles(ctx, n)
	if err != nil {
		tb.Fatal(err)
	}
	f := &frequentFixture{fetch: &browserMapFetcher{Files: files}, request: search.Request{Text: "heron", Profile: "en"}}
	f.engine, err = search.Open(ctx, f.fetch)
	if err != nil {
		tb.Fatal(err)
	}
	f.response, err = f.engine.Query(ctx, f.request)
	if err != nil {
		tb.Fatal(err)
	}
	f.wire = Query(f.response)
	frequentOracle(tb, f.wire, n)
	f.args, err = json.Marshal([]string{"heron", `{"profile":"en"}`})
	if err != nil {
		tb.Fatal(err)
	}
	f.reactor = reactorOpen(tb, files)
	op, status := reactorBegin(tb, f.reactor, QueryKind, []string{"heron", `{"profile":"en"}`})
	if status != OK {
		tb.Fatalf("warm begin: %d", status)
	}
	out, _ := reactorDrive(tb, f.reactor, op, files)
	frequentJSONOracle(tb, out, n)
	// Drop the full published closure after both caches have been warmed.
	f.fetch.Files, f.fetch.Requests = nil, nil
	tb.Cleanup(func() {
		f.reactor.InputRelease(f.reactor.inputHandle)
		f.reactor.OutputRelease(f.reactor.outputHandle)
		f.reactor.Close(f.reactor.Handle())
		f.reactor.engine = nil
		f.engine, f.response, f.wire = nil, search.Response{}, QueryResponse{}
		frequentSearchSink, frequentWireSink, frequentJSONSink = search.Response{}, QueryResponse{}, nil
	})
	return f
}

// Equal-score documents rank by document ID.
// Check every URL, occurrence and BM25 score against the source recipe.
func frequentOracle(tb testing.TB, q QueryResponse, n int) {
	tb.Helper()
	if q.Total != n || len(q.Results) != n {
		tb.Fatalf("counts: total=%d hits=%d want=%d", q.Total, len(q.Results), n)
	}
	// All documents contain the term: N=df=n, tf=8, length=average=24.
	// TSURI-009 uses k1=1.2, b=0.75; equal lengths reduce norm to k1.
	wantScore := math.Log(1+0.5/(float64(n)+0.5)) * 8 * 2.2 / 9.2
	for i, h := range q.Results {
		if math.IsNaN(h.Score) || math.IsInf(h.Score, 0) || math.Abs(h.Score-wantScore) > wantScore*1e-12 {
			tb.Fatalf("hit %d score %.17g, want %.17g", i, h.Score, wantScore)
		}
		id := uint32(i)
		if h.DocID != id || h.URL != "" || h.Ref.DocID != id || h.Ref.Profile != "en" || h.Ref.Generation == "" || h.Ref.WordCount != 3*frequentRepeats || h.Score <= 0 {
			tb.Fatalf("hit %d: %+v", i, h)
		}
		if len(h.Ref.Positions) != frequentRepeats || len(h.Ref.Weights) != frequentRepeats {
			tb.Fatalf("hit %d occurrence counts", i)
		}
		for j, pos := range h.Ref.Positions {
			if pos != uint32(3*j) || h.Ref.Weights[j] != search.BodyWeight {
				tb.Fatalf("hit %d occurrence %d: %d/%g", i, j, pos, h.Ref.Weights[j])
			}
		}
	}
}

func frequentJSONOracle(tb testing.TB, b []byte, n int) {
	tb.Helper()
	var q QueryResponse
	if err := json.Unmarshal(b, &q); err != nil {
		tb.Fatal(err)
	}
	frequentOracle(tb, q, n)
}

func (f *frequentFixture) query() (search.Response, error) {
	resp, err := f.engine.Query(context.Background(), f.request)
	if len(f.fetch.Requests) != 0 {
		return search.Response{}, fmt.Errorf("warm query requested I/O: %v", f.fetch.Requests)
	}
	return resp, err
}

// Consume the borrowed reactor output before releasing it. No result copy or
// JSON decoding belongs in the measured reactor round trip.
func frequentReactor(r *Reactor, args []byte, consume func([]byte)) error {
	h := r.InputAlloc(uint32(len(args)))
	if h == 0 {
		return fmt.Errorf("input allocation rejected")
	}
	copy(r.Input(h), args)
	defer r.InputRelease(h)
	defer func() { r.OutputRelease(r.OutputHandle()); r.Close(r.Handle()) }()
	status := r.Begin(QueryKind, h)
	r.InputRelease(h)
	op := r.Handle()
	if status != OK {
		return fmt.Errorf("begin status %d", status)
	}
	status = r.Next(op)
	if status == Need {
		return fmt.Errorf("warm reactor requested I/O: %s", r.Output(r.OutputHandle()))
	}
	if status != Result {
		return fmt.Errorf("result status %d: %s", status, r.Output(r.OutputHandle()))
	}
	out := r.OutputHandle()
	if out == 0 || len(r.Output(out)) == 0 {
		return fmt.Errorf("missing result")
	}
	if consume != nil {
		consume(r.Output(out))
	}
	r.OutputRelease(out)
	if r.Next(op) != Done {
		return fmt.Errorf("missing Done")
	}
	r.Close(op)
	if r.input != nil || r.output != nil || r.hasCursor() || r.Handle() != 0 {
		return fmt.Errorf("retained reactor slots")
	}
	return nil
}

func BenchmarkFrequentQuery(b *testing.B) {
	// Share one warmed immutable fixture across sequential sub-benchmarks.
	// Building it inside each calibration would dominate maintainer turnaround.
	f := frequentWarm(b, 10000)
	for _, name := range []string{"Search", "Page20", "Conversion", "JSON", "Reactor"} {
		b.Run(name, func(b *testing.B) {
			frequentSearchSink, frequentWireSink, frequentJSONSink = search.Response{}, QueryResponse{}, nil
			consume := func(out []byte) { frequentBytesSink = len(out) }
			b.ReportAllocs()
			b.ResetTimer()
			for i := 0; i < b.N; i++ {
				switch name {
				case "Search":
					resp, err := f.query()
					if err != nil {
						b.Fatal(err)
					}
					frequentSearchSink = resp
				case "Page20":
					req := f.request
					req.Page = &search.Page{Limit: 20}
					resp, err := f.engine.Query(context.Background(), req)
					if err != nil {
						b.Fatal(err)
					}
					frequentSearchSink = resp
				case "Conversion":
					frequentWireSink = Query(f.response)
				case "JSON":
					out, err := json.Marshal(f.wire)
					if err != nil {
						b.Fatal(err)
					}
					frequentJSONSink = out
				case "Reactor":
					if err := frequentReactor(f.reactor, f.args, consume); err != nil {
						b.Fatal(err)
					}
				}
			}
			b.StopTimer()
			switch name {
			case "Search":
				frequentOracle(b, Query(frequentSearchSink), 10000)
			case "Page20":
				if frequentSearchSink.Total != 10000 || len(frequentSearchSink.Results) != 20 {
					b.Fatal("incorrect page count")
				}
			case "Conversion":
				frequentOracle(b, frequentWireSink, 10000)
			case "JSON":
				frequentJSONOracle(b, frequentJSONSink, 10000)
			case "Reactor":
				if err := frequentReactor(f.reactor, f.args, func(out []byte) { frequentJSONOracle(b, out, 10000) }); err != nil {
					b.Fatal(err)
				}
			}
			if len(f.fetch.Requests) != 0 {
				b.Fatal("warm fetch requests")
			}
		})
	}
}

func TestFrequentQueryPageStorageIsolation(t *testing.T) {
	f := frequentWarm(t, 128)
	a, b := &f.response.Results[0], &f.response.Results[1]
	loc := &a.Locations[0]
	if cap(a.Positions) != len(a.Positions) || cap(a.Weights) != len(a.Weights) || cap(a.Locations) != len(a.Locations) || cap(loc.Positions) != len(loc.Positions) || cap(loc.Weights) != len(loc.Weights) {
		t.Fatal("public page storage has append slack")
	}
	a.Positions[0], a.Weights[0] = 99, 99
	loc.Positions[1], loc.Weights[1] = 88, 88
	if loc.Positions[0] != 0 || loc.Weights[0] != 24 || a.Positions[1] != 3 || a.Weights[1] != 24 || b.Positions[0] != 0 || b.Locations[0].Positions[1] != 3 || b.Weights[0] != 24 {
		t.Fatal("page arrays alias")
	}
	a.Positions = append(a.Positions, 100)
	a.Weights = append(a.Weights, 100)
	a.Locations = append(a.Locations, search.FieldLocation{Field: "modified"})
	if b.Positions[0] != 0 || b.Weights[0] != 24 || b.Locations[0].Field != "body" {
		t.Fatal("append changed adjacent result")
	}
	response, err := f.query()
	if err != nil {
		t.Fatal(err)
	}
	frequentOracle(t, Query(response), 128)
}

func BenchmarkFrequentSmallQuery(b *testing.B) {
	f := frequentWarm(b, 128)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		response, err := f.query()
		if err != nil {
			b.Fatal(err)
		}
		frequentSearchSink = response
	}
}

func TestFrequentQueryOwnership(t *testing.T) {
	f := frequentWarm(t, 128)
	first, second := Query(f.response), Query(f.response)
	first.Results[0].Ref.Positions[0] = 999
	first.Results[0].Ref.Weights[0] = -1
	frequentOracle(t, second, 128)
	frequentOracle(t, Query(f.response), 128)
	// Capacity-limited references must not overwrite an adjacent result.
	p := second.Results[0].Ref.Positions
	w := second.Results[0].Ref.Weights
	if cap(p) != len(p) || cap(w) != len(w) {
		t.Fatal("reference capacity exposes adjacent results")
	}
	_ = append(p, 999)
	_ = append(w, -1)
	frequentOracle(t, second, 128)
	for _, name := range []string{"Search", "Conversion", "JSON", "Reactor"} {
		t.Run(name, func(t *testing.T) {
			allocs := testing.AllocsPerRun(3, func() {
				switch name {
				case "Search":
					resp, err := f.query()
					if err != nil {
						t.Fatal(err)
					}
					frequentSearchSink = resp
				case "Conversion":
					frequentWireSink = Query(f.response)
				case "JSON":
					out, err := json.Marshal(f.wire)
					if err != nil {
						t.Fatal(err)
					}
					frequentJSONSink = out
				case "Reactor":
					if err := frequentReactor(f.reactor, f.args, func(out []byte) { frequentBytesSink = len(out) }); err != nil {
						t.Fatal(err)
					}
				}
			})
			t.Logf("%s: %.2f allocs/op (128 documents, 3 runs)", name, allocs)
			if name == "Search" && allocs > 150 {
				t.Errorf("warm Search allocations %.0f exceed 150 for 128 documents", allocs)
			}
			switch name {
			case "Search":
				frequentOracle(t, Query(frequentSearchSink), 128)
			case "Conversion":
				frequentOracle(t, frequentWireSink, 128)
			case "JSON":
				frequentJSONOracle(t, frequentJSONSink, 128)
			case "Reactor":
				if err := frequentReactor(f.reactor, f.args, func(out []byte) { frequentJSONOracle(t, out, 128) }); err != nil {
					t.Fatal(err)
				}
			}
		})
	}
}
