package main

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/search"
)

func TestSearchTracePartitionsReaderPhases(t *testing.T) {
	site, private, out := layoutDirs(t)
	writeFiles(t, site, map[string]string{
		"a.html": layoutHTML("Heron", "the blue heron lands"),
		"b.html": layoutHTML("Gull", "the gull lands"),
	})
	layoutSuccess(t, "update", "--state", private, "--index-dir", out, "--site", site, "--complete")

	ctx := context.Background()
	fetcher := &tracingFetcher{source: fileFetcher(out)}
	engine, err := search.Open(ctx, fetcher)
	if err != nil {
		t.Fatal(err)
	}
	openEnd := len(fetcher.fetched)
	response, err := engine.Query(ctx, search.Request{Text: "heron", Profile: "en", Page: &search.Page{Limit: 1}})
	if err != nil || len(response.Results) != 1 {
		t.Fatalf("query fixture: results=%d err=%v", len(response.Results), err)
	}
	queryEnd := len(fetcher.fetched)
	if _, _, err = engine.Data(ctx, response.Results[0].BorrowedReference()); err != nil {
		t.Fatal(err)
	}
	if openEnd != 2 || queryEnd <= openEnd || len(fetcher.fetched) <= queryEnd {
		t.Fatalf("fixture did not exercise each phase: %d %d %d", openEnd, queryEnd, len(fetcher.fetched))
	}

	result := layoutSuccess(t, "search", "--index-dir", out, "--profile", "en", "--limit", "1", "--trace", "heron")
	encoded, err := json.Marshal(result)
	if err != nil {
		t.Fatal(err)
	}
	var trace struct {
		Fetched []fetchedPath `json:"fetched"`
		Phases  struct {
			Open  []fetchedPath   `json:"open"`
			Query []fetchedPath   `json:"query"`
			Data  [][]fetchedPath `json:"data"`
		} `json:"fetch_phases"`
	}
	if err := json.Unmarshal(encoded, &trace); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(trace.Fetched, fetcher.fetched) ||
		!reflect.DeepEqual(trace.Phases.Open, fetcher.fetched[:openEnd]) ||
		!reflect.DeepEqual(trace.Phases.Query, fetcher.fetched[openEnd:queryEnd]) ||
		!reflect.DeepEqual(trace.Phases.Data, [][]fetchedPath{fetcher.fetched[queryEnd:]}) {
		t.Fatalf("trace phases differ from the independently staged reader: %+v, fetched=%+v", trace, fetcher.fetched)
	}

	empty := layoutSuccess(t, "search", "--index-dir", out, "--trace", "auniquenonexistentword")
	phases, ok := empty["fetch_phases"].(map[string]any)
	if !ok {
		t.Fatal("missing phases for empty response")
	}
	if data, ok := phases["data"].([]any); !ok || len(data) != 0 {
		t.Fatalf("empty response must have an empty data phase list: %#v", phases["data"])
	}
	plain := layoutSuccess(t, "search", "--index-dir", out, "heron")
	if _, ok := plain["fetch_phases"]; ok {
		t.Fatal("untraced search exposed fetch phases")
	}
}
