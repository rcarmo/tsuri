package search

import (
	"context"
	"math"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestRankWorkingSet(t *testing.T) {
	const id = ^uint32(0)
	lang := format.LanguageRoot{Documents: 2, TotalWords: 8}
	words := map[uint32]uint32{id: 4, 7: 4}
	one := hits{id: {{position: 2, value: 24}, {position: 3, value: 48}}, 7: {{position: 0, value: 24}}}
	snapshot := hits{id: {{position: 2, value: 24}, {position: 3, value: 48}}, 7: {{position: 0, value: 24}}}
	got := rank([]hits{one}, lang, words)
	idf := math.Log(1 + 0.5/2.5)
	want := idf * 3 * 2.2 / 4.2
	if len(got) != 2 || math.Abs(got[id].score-want) > 1e-15 || !reflect.DeepEqual(got[id].positions, one[id]) {
		t.Fatalf("single unit: %+v", got)
	}
	// Different variant status must not suppress the maximum excerpt weight.
	two := hits{id: {{position: 2, variant: true, value: 168}, {position: 4, value: 24}}, 88: {{position: 0, value: 24}}}
	words[88] = 4
	got = rank([]hits{one, two}, lang, words)
	want += idf * 8 * 2.2 / 9.2
	if len(got) != 1 || math.Abs(got[id].score-want) > 1e-15 || got[id].positions[0].value != 168 || got[id].positions[1].value != 48 || got[id].positions[2].value != 24 {
		t.Fatalf("multiple units: %+v", got[id])
	}
	got[id].positions[0].value = 1
	if !reflect.DeepEqual(one, snapshot) || two[id][0].value != 168 {
		t.Fatal("multi-unit ranking mutated matching scratch")
	}
	if len(rank(nil, lang, words)) != 0 {
		t.Fatal("empty rank")
	}
}

func TestQueryDropsMatchingScratchBeforeValues(t *testing.T) {
	e, f := queryCursorFixture(t)
	c := newQueryCursor(e, Request{Text: "salmon", Profile: "en"}, false)
	resp := queryDrive(t, c, f)
	if c.units != nil || c.ranked != nil || c.ids != nil {
		t.Fatal("completed query retains matching or ranking scratch")
	}
	if len(resp.Results) != 3 {
		t.Fatalf("results: %+v", resp)
	}
	resp.Results[0].Positions[0] = 999
	again, err := e.Query(context.Background(), Request{Text: "salmon", Profile: "en"})
	if err != nil || again.Results[0].Positions[0] == 999 {
		t.Fatalf("public positions alias private scratch: %+v %v", again, err)
	}
}
