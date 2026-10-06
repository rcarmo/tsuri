package search

import (
	"context"
	"reflect"
	"testing"
)

func TestResultOccurrenceStorageIsolation(t *testing.T) {
	e, _ := queryCursorFixture(t)
	for _, text := range []string{"salmon", "salmon swim", `"salmon swim" salmon*`} {
		first, err := e.Query(context.Background(), Request{Text: text, Profile: "en"})
		if err != nil || len(first.Results) != 3 {
			t.Fatalf("%s: %+v %v", text, first, err)
		}
		second, err := e.Query(context.Background(), Request{Text: text, Profile: "en"})
		if err != nil {
			t.Fatal(err)
		}
		for i := range first.Results {
			r := &first.Results[i]
			if cap(r.Positions) != len(r.Positions) || cap(r.Weights) != len(r.Weights) {
				t.Fatal("capacity exposes neighbour")
			}
			_ = append(r.Positions, 999)
			_ = append(r.Weights, -1)
			if !reflect.DeepEqual(first.Results, second.Results) {
				t.Fatal("append changed public result")
			}
		}
		first.Results[0].Positions[0], first.Results[0].Weights[0] = 999, -1
		if first.Results[1].Positions[0] == 999 || first.Results[1].Weights[0] == -1 {
			t.Fatal("adjacent result alias")
		}
		third, err := e.Query(context.Background(), Request{Text: text, Profile: "en"})
		if err != nil || !reflect.DeepEqual(second, third) {
			t.Fatal("cross-query alias", err)
		}
	}
}

func TestRankedOccurrenceCount(t *testing.T) {
	if n, ok := rankedOccurrenceCount(nil); n != 0 || !ok {
		t.Fatal(n, ok)
	}
	r := map[uint32]*scored{0: {positions: positionHits{{position: 1}, {position: 7}}}, ^uint32(0): {positions: positionHits{{position: 99}}}}
	if n, ok := rankedOccurrenceCount(r); n != 3 || !ok {
		t.Fatal(n, ok)
	}
}
