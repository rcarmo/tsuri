package search

import (
	"context"
	"errors"
	"math"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// Matching is outside the measurement: these fixtures exercise the canonical
// intersection, field-local scoring and selected-result materialisation path.
func rankingStorageFixture(mode string, sparse bool) *QueryCursor {
	const count = 10000
	ids := make([]uint32, count)
	for i := range ids {
		ids[i] = uint32(i)
	}
	if sparse {
		ids[count-1] = 4_000_000_000
	}
	unit := func(ids []uint32, position uint32, weight float64) matchUnit {
		raw := make([]occurrence, len(ids))
		for i, id := range ids {
			raw[i] = occurrence{doc: id, position: position, value: weight}
		}
		return unitViews(raw)
	}
	body := queryField{index: 0, field: format.Field{Name: "body", Documents: count, TotalWords: 200000}}
	title := queryField{index: 1, field: format.Field{Name: "title", Documents: count, TotalWords: 200000}}
	pages := make([]format.Page, count)
	for i, id := range ids {
		pages[i] = format.Page{DocDelta: id, Words: []uint32{20, 20}}
	}
	e := &Engine{head: format.Head{Manifest: format.FileRef{Path: "manifest.json", Digest: format.Digest(strings.Repeat("a", 64))}}}
	c := &QueryCursor{e: e, q: e.startRequest(), profile: format.ProfileIndex{Name: "en", Documents: count}, pages: pages, fields: []queryField{body, title}}
	e.query = c
	switch mode {
	case "dense":
		c.matches = []queryClause{{{unit(ids, 0, 24)}, {unit(ids, 0, 24)}}}
	case "conjunction":
		c.fields = c.fields[:1]
		c.matches = []queryClause{{{unit(ids, 0, 24)}}, {{unit(ids[count-1:], 0, 24)}}}
	case "cross-field":
		pages[count-1].Words[1] = 10
		c.matches = []queryClause{{{unit(ids, 2, 24)}, nil}, {nil, {unit(ids[count-1:], 0, 48)}}}
	default:
		panic("unknown ranking fixture")
	}
	return c
}

func rankingStorageRun(c *QueryCursor) (Response, error) {
	ctx := context.Background()
	ids, err := c.matchingIDs(ctx)
	if err != nil {
		return Response{}, err
	}
	selection := newSelection(c, ids)
	step, err := selection.Next(ctx)
	if err != nil || !step.Done || step.Need != nil {
		if err == nil {
			err = errors.New("ranking-only fixture requested a selection dependency")
		}
		return Response{}, err
	}
	return c.materialise(ctx, ids, selection.selected, nil)
}

// Independent BM25 vector: constants and full pre-intersection DF are explicit.
func rankingStorageScore(mode string) float64 {
	body := math.Log(1 + .5/10000.5)
	rare := math.Log(1 + 9999.5/1.5)
	switch mode {
	case "dense":
		return 2 * body
	case "conjunction":
		return body + rare
	case "cross-field":
		return body + rare*2*2.2/(2+1.2*(.25+.75*.5))
	default:
		panic("unknown ranking fixture")
	}
}

func checkRankingStorage(mode string, sparse bool, out Response) error {
	id := "A-SC029-062"
	count := 10000
	if mode == "conjunction" {
		id, count = "A-SC029-063", 1
	}
	if mode == "cross-field" {
		id, count = "A-SC029-064", 1
	}
	fail := func() error { return errors.New(id + " exact ranking vector or ownership shape differs") }
	if out.Total != count || len(out.Results) != count {
		return fail()
	}
	for i, result := range out.Results {
		wantID := uint32(i)
		if count == 1 {
			wantID = 9999
		}
		if sparse && (count == 1 || i == 9999) {
			wantID = 4_000_000_000
		}
		wantScore := rankingStorageScore(mode)
		tolerance := 1e-12
		if mode == "dense" {
			tolerance = 1e-15
		}
		if result.DocID != wantID || math.IsNaN(result.Score) || math.IsInf(result.Score, 0) || math.Abs(result.Score-wantScore) > tolerance {
			return fail()
		}
		locations := 2
		if mode == "conjunction" {
			locations = 1
		}
		if len(result.Locations) != locations || cap(result.Locations) != locations {
			return fail()
		}
		for field, location := range result.Locations {
			name, words, position, weight := "body", uint32(20), uint32(0), 24.0
			if field == 1 {
				name = "title"
			}
			if mode == "cross-field" {
				position = 2
				if field == 1 {
					words, position, weight = 10, 0, 48
				}
			}
			if location.Field != name || location.WordCount != words || len(location.Positions) != 1 || cap(location.Positions) != 1 || len(location.Weights) != 1 || cap(location.Weights) != 1 || location.Positions[0] != position || location.Weights[0] != weight {
				return fail()
			}
		}
		wantPosition := uint32(0)
		if mode == "cross-field" {
			wantPosition = 2
		}
		if len(result.Positions) != 1 || cap(result.Positions) != 1 || result.Positions[0] != wantPosition || len(result.Weights) != 1 || cap(result.Weights) != 1 || result.Weights[0] != 24 {
			return fail()
		}
	}
	return nil
}

func measureRankingStorage(t *testing.T, mode string, maxAllocs, maxBytes int64) {
	t.Helper()
	c := rankingStorageFixture(mode, false)
	var out Response
	measurement := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			var err error
			out, err = rankingStorageRun(c)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	if err := checkRankingStorage(mode, false, out); err != nil {
		t.Fatal(err)
	}
	if maxAllocs > 0 && measurement.AllocsPerOp() > maxAllocs || maxBytes > 0 && measurement.AllocedBytesPerOp() > maxBytes {
		id := map[string]string{"dense": "A-SC029-062", "conjunction": "A-SC029-063", "cross-field": "A-SC029-064"}[mode]
		t.Fatalf("%s %s ranking allocations%d bytes%d exceed allocations%d bytes%d", id, mode, measurement.AllocsPerOp(), measurement.AllocedBytesPerOp(), maxAllocs, maxBytes)
	}
	t.Logf("%s ranking %d allocations/%d bytes", mode, measurement.AllocsPerOp(), measurement.AllocedBytesPerOp())
}

func TestFieldRankSingleClauseBorrowsScratchCost(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	measureRankingStorage(t, "dense", 11000, 0)
}
func TestRankSparseConjunctionStorage(t *testing.T) { measureRankingStorage(t, "conjunction", 100, 0) }
func TestFieldSparseCrossClauseStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	measureRankingStorage(t, "cross-field", 0, 512<<10)
}

func TestRankingStorageOwnership(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"dense", "conjunction", "cross-field"} {
		t.Run(mode, func(t *testing.T) {
			c := rankingStorageFixture(mode, true)
			before := make([][]occurrence, 0)
			for _, clause := range c.matches {
				for _, field := range clause {
					for _, unit := range field {
						before = append(before, append([]occurrence(nil), unit.occurrences...))
					}
				}
			}
			out, err := rankingStorageRun(c)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkRankingStorage(mode, true, out); err != nil {
				t.Fatal(err)
			}
			out.Results[0].Positions[0] = 19
			out.Results[0].Weights[0] = 9
			if out.Results[0].Locations[0].Positions[0] == 19 || out.Results[0].Locations[0].Weights[0] == 9 {
				t.Fatal("body convenience aliases location")
			}
			out.Results[0].Locations[0].Positions[0] = 18
			out.Results[0].Locations[0].Weights[0] = 8
			out.Results[0].Locations = append(out.Results[0].Locations, FieldLocation{Field: "bad"})
			out.Results[0].Locations[0].Positions = append(out.Results[0].Locations[0].Positions, 100)
			again, err := rankingStorageRun(c)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkRankingStorage(mode, true, again); err != nil {
				t.Fatal(err)
			}
			if len(out.Results) > 1 {
				if err := checkRankingStorage(mode, true, Response{Total: 10000, Results: append([]Result{again.Results[0]}, out.Results[1:]...)}); err != nil {
					t.Fatal("result segments alias siblings", err)
				}
			}
			i := 0
			for _, clause := range c.matches {
				for _, field := range clause {
					for _, unit := range field {
						if !reflect.DeepEqual(before[i], unit.occurrences) {
							t.Fatal("ranking mutated matching input")
						}
						i++
					}
				}
			}
		})
	}
}

func TestRankingStorageReviewedMismatches(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"dense", "conjunction", "cross-field"} {
		c := rankingStorageFixture(mode, false)
		for _, fault := range []string{"total", "id", "score", "nan", "position", "weight", "field", "length", "capacity", "missing"} {
			t.Run(mode+"/"+fault, func(t *testing.T) {
				out, err := rankingStorageRun(c)
				if err != nil {
					t.Fatal(err)
				}
				switch fault {
				case "total":
					out.Total++
				case "id":
					out.Results[0].DocID++
				case "score":
					out.Results[0].Score *= 2
				case "nan":
					out.Results[0].Score = math.NaN()
				case "position":
					out.Results[0].Locations[0].Positions[0]++
				case "weight":
					out.Results[0].Locations[0].Weights[0]++
				case "field":
					out.Results[0].Locations[0].Field = "bad"
				case "length":
					out.Results[0].Locations[0].WordCount++
				case "capacity":
					out.Results[0].Locations[0].Positions = make([]uint32, 1, 2)
				case "missing":
					out.Results = nil
				}
				if err := checkRankingStorage(mode, false, out); err == nil {
					t.Fatalf("accepted %s/%s", mode, fault)
				}
			})
		}
	}
}

func TestRankingStorageInvalidStatistics(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, fault := range []string{"full-df-before-intersection", "zero-total", "missing-length", "zero-length", "cancelled"} {
		t.Run(fault, func(t *testing.T) {
			c := rankingStorageFixture("cross-field", false)
			ctx := context.Background()
			switch fault {
			case "full-df-before-intersection":
				c.fields[0].field.Documents = 9999
				c.matches[1][1] = nil
			case "zero-total":
				c.fields[0].field.TotalWords = 0
			case "missing-length":
				c.pages = c.pages[:9999]
			case "zero-length":
				c.pages[9999].Words[0] = 0
			case "cancelled":
				var cancel context.CancelFunc
				ctx, cancel = context.WithCancel(ctx)
				cancel()
			}
			_, err := c.matchingIDs(ctx)
			if err == nil {
				_, err = c.score(ctx, 9999)
			}
			if fault == "cancelled" {
				if !errors.Is(err, context.Canceled) {
					t.Fatal(err)
				}
			} else if CodeOf(err) != CodeInconsistent {
				t.Fatalf("invalid statistics accepted: %v", err)
			}
		})
	}
}
