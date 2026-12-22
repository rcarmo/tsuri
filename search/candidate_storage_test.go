package search

import (
	"context"
	"errors"
	"math"
	"reflect"
	"testing"
)

func candidateStorageFixture(mode string) *QueryCursor {
	c := rankingStorageFixture("dense", true)
	switch mode {
	case "dense":
	case "single":
		c.fields = c.fields[:1]
		c.matches = []queryClause{{c.matches[0][0]}}
	case "multi":
		c.fields = c.fields[:1]
		first := c.matches[0][0][0]
		raw := append([]occurrence(nil), first.occurrences...)
		for i := range raw {
			raw[i].value = 48
		}
		c.matches = []queryClause{{{first}}, {{unitViews(raw)}}}
	default:
		panic("unknown candidate fixture")
	}
	return c
}

func candidateStorageRun(c *QueryCursor) (*selectionCursor, error) {
	ids, err := c.matchingIDs(context.Background())
	if err != nil {
		return nil, err
	}
	selection := newSelection(c, ids)
	step, err := selection.Next(context.Background())
	if err != nil {
		return nil, err
	}
	if !step.Done || step.Need != nil {
		return nil, errors.New("candidate-only fixture requested I/O")
	}
	return selection, nil
}

func checkCandidateStorage(mode string, selection *selectionCursor) error {
	fail := func() error { return errors.New("candidate IDs, scores, field matches or storage differ") }
	if selection == nil || len(selection.ids) != 10000 || len(selection.selected) != 10000 || cap(selection.selected) != 10000 || selection.c.peakCandidates != 10000 {
		return fail()
	}
	idf := math.Log(1 + .5/10000.5)
	wantScore := idf
	if mode == "dense" {
		wantScore *= 2
	}
	if mode == "multi" {
		wantScore *= 1 + 2*2.2/(2+1.2)
	}
	for i, candidate := range selection.selected {
		id := uint32(i)
		if i == 9999 {
			id = 4_000_000_000
		}
		if candidate.id != id || selection.ids[i] != id || math.IsNaN(candidate.score) || math.IsInf(candidate.score, 0) || math.Abs(candidate.score-wantScore) > 1e-15 {
			return fail()
		}
		for _, clause := range selection.c.matches {
			for _, units := range clause {
				if !completeField(units, id) {
					return fail()
				}
			}
		}
	}
	return nil
}

func measureCandidateStorage(t *testing.T, id, mode string, maxAllocs, maxBytes int64) {
	t.Helper()
	c := candidateStorageFixture(mode)
	var selection *selectionCursor
	measurement := testing.Benchmark(func(b *testing.B) {
		for range b.N {
			var err error
			selection, err = candidateStorageRun(c)
			if err != nil {
				b.Fatal(err)
			}
		}
	})
	if err := checkCandidateStorage(mode, selection); err != nil {
		t.Fatalf("%s %v", id, err)
	}
	if maxAllocs > 0 && measurement.AllocsPerOp() > maxAllocs || maxBytes > 0 && measurement.AllocedBytesPerOp() > maxBytes {
		t.Fatalf("%s candidate allocations%d bytes%d exceed allocations%d bytes%d", id, measurement.AllocsPerOp(), measurement.AllocedBytesPerOp(), maxAllocs, maxBytes)
	}
	t.Logf("%s %s candidate %d allocations/%d bytes", id, mode, measurement.AllocsPerOp(), measurement.AllocedBytesPerOp())
}

func TestFieldClauseTrackingStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	measureCandidateStorage(t, "A-SC029-067", "dense", 0, 4000000)
}
func TestFieldSingleUnitDirectStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	measureCandidateStorage(t, "A-SC029-068", "single", 0, 2500000)
}
func TestRankPackedMultiUnitStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	measureCandidateStorage(t, "A-SC029-073", "multi", 250, 0)
}
func TestFieldMultiUnitDirectStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	measureCandidateStorage(t, "A-SC029-074", "multi", 0, 1900000)
}
func TestFieldCandidateRecordStorage(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	measureCandidateStorage(t, "A-SC029-075", "dense", 100, 0)
}

func TestCandidateStorageOwnership(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"dense", "single", "multi"} {
		t.Run(mode, func(t *testing.T) {
			c := candidateStorageFixture(mode)
			var before [][]occurrence
			for _, clause := range c.matches {
				for _, field := range clause {
					for _, unit := range field {
						before = append(before, append([]occurrence(nil), unit.occurrences...))
					}
				}
			}
			selection, err := candidateStorageRun(c)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkCandidateStorage(mode, selection); err != nil {
				t.Fatal(err)
			}
			out, err := c.materialise(context.Background(), selection.ids, selection.selected, nil)
			if err != nil || len(out.Results) != 10000 {
				t.Fatalf("materialisation: %v", err)
			}
			for i, result := range out.Results {
				fields, weight := 1, 24.0
				if mode == "dense" {
					fields = 2
				}
				if mode == "multi" {
					weight = 48
				}
				if len(result.Locations) != fields || cap(result.Locations) != fields || len(result.Positions) != 1 || cap(result.Positions) != 1 || result.Positions[0] != 0 || len(result.Weights) != 1 || cap(result.Weights) != 1 || result.Weights[0] != weight {
					t.Fatalf("%s public merged shape at%d", mode, i)
				}
				for j, location := range result.Locations {
					name := "body"
					if j == 1 {
						name = "title"
					}
					if location.Field != name || location.WordCount != 20 || len(location.Positions) != 1 || cap(location.Positions) != 1 || location.Positions[0] != 0 || len(location.Weights) != 1 || cap(location.Weights) != 1 || location.Weights[0] != weight {
						t.Fatalf("%s local merged vector at%d/%d", mode, i, j)
					}
				}
			}
			selection.selected[0].id = 19
			selection.selected[0].score = -1
			selection.ids[0] = 18
			out.Results[0].Locations[0].Positions[0] = 17
			out.Results[0].Locations[0].Weights[0] = 7
			if out.Results[1].Locations[0].Positions[0] != 0 || out.Results[1].Locations[0].Weights[0] != out.Results[1].Weights[0] {
				t.Fatal("public output aliases sibling")
			}
			again, err := candidateStorageRun(c)
			if err != nil {
				t.Fatal(err)
			}
			if err := checkCandidateStorage(mode, again); err != nil {
				t.Fatal("candidate handoff aliases scratch", err)
			}
			i := 0
			for _, clause := range c.matches {
				for _, field := range clause {
					for _, unit := range field {
						if !reflect.DeepEqual(before[i], unit.occurrences) {
							t.Fatal("candidate work mutates matching input")
						}
						i++
					}
				}
			}
		})
	}
}

func TestCandidateStorageReviewedMismatches(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, mode := range []string{"dense", "single", "multi"} {
		for _, fault := range []string{"missing", "id", "score", "nan", "capacity", "ids", "field-hit"} {
			t.Run(mode+"/"+fault, func(t *testing.T) {
				c := candidateStorageFixture(mode)
				selection, err := candidateStorageRun(c)
				if err != nil {
					t.Fatal(err)
				}
				switch fault {
				case "missing":
					selection.selected = nil
				case "id":
					selection.selected[0].id++
				case "score":
					selection.selected[0].score *= 2
				case "nan":
					selection.selected[0].score = math.NaN()
				case "capacity":
					selection.selected = append(selection.selected, rankedDocument{})[:10000]
				case "ids":
					selection.ids[0]++
				case "field-hit":
					c.matches[0][0][0].spans = c.matches[0][0][0].spans[1:]
				}
				if checkCandidateStorage(mode, selection) == nil {
					t.Fatalf("accepted%s/%s", mode, fault)
				}
			})
		}
	}
}
