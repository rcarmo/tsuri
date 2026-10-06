package search

import (
	"context"
	"reflect"
	"strings"
	"testing"
	"time"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
)

func fieldQueryFixture(t *testing.T) (*Engine, *MapFetcher) {
	t.Helper()
	ctx := context.Background()
	sink := build.MemorySink{}
	var changes []build.Change
	for i, parts := range [][2]string{{"heron marsh", "gull"}, {"heron", "marsh"}, {"gull", "heron marsh"}} {
		name := string(rune('a' + i))
		e, err := analysis.ExtractHTML(name, []byte(`<html lang="en"><body data-tsuri-filter="tag:bird" data-tsuri-sort="rank:`+name+`">`+parts[0]+`</body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: name, URL: "/" + name, Title: parts[1], Extraction: e}})
	}
	p, err := build.Prepare(ctx, state.New("field-query", state.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}), changes, sink, build.WithSearchableFields(nil))
	if err != nil {
		t.Fatal(err)
	}
	m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	head, err := format.DecodeHead(p.Head)
	if err != nil {
		t.Fatal(err)
	}
	f := &MapFetcher{Files: sink}
	e := &Engine{fetcher: f, manifest: m, head: head, cache: map[string]*cached{}}
	e.opt.SnapshotLifetime = 1 << 62
	e.opened = time.Now()
	if m.Analyser != analysis.AnalyserVersion || m.Ranking != index.RankingVersion {
		t.Fatal("fixture identity")
	}
	return e, f
}

func TestFieldQueryCoordinatorFailureAndOwnership(t *testing.T) {
	e, f := fieldQueryFixture(t)
	root := e.manifest.Languages[0].Fields[1].Postings
	original := f.Files[root.Path()]
	delete(f.Files, root.Path())
	response, err := e.Query(context.Background(), Request{Text: "heron marsh", Profile: "en"})
	if err == nil || response.Results != nil {
		t.Fatalf("A-SC029-024 partial field query: %+v %v", response, err)
	}
	f.Files[root.Path()] = original
	response, err = e.Query(context.Background(), Request{Text: "heron marsh", Profile: "en"})
	if err != nil || len(response.Results) != 3 {
		t.Fatal("field query poisoned", err)
	}
	copy := copyDataResult(response.Results[0])
	copy.Locations[0].Positions[0] = 99
	if response.Results[0].Locations[0].Positions[0] == 99 {
		t.Fatal("A-SC029-024 field result copy aliases")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	response, err = e.Query(ctx, Request{Text: "heron", Profile: "en"})
	if err == nil || response.Results != nil {
		t.Fatal("cancel returned partial field results")
	}
}

func TestFieldQueryCoordinatorCompactAndPaging(t *testing.T) {
	e, f := fieldQueryFixture(t)
	for _, tc := range []struct {
		text string
		ids  []uint32
	}{{`"heron marsh"`, []uint32{0, 2}}, {"heron marsh", []uint32{0, 1, 2}}, {"hero*", []uint32{0, 1, 2}}} {
		response, err := e.Query(context.Background(), Request{Text: tc.text, Profile: "en", Sort: &Sort{Field: "rank"}})
		if err != nil {
			t.Fatal(err)
		}
		var ids []uint32
		for _, r := range response.Results {
			ids = append(ids, r.DocID)
			if r.URL != "" {
				t.Fatal("eager URL")
			}
			if len(r.Locations) == 0 {
				t.Fatal("A-SC029-023 missing field locations")
			}
		}
		if !reflect.DeepEqual(ids, tc.ids) {
			t.Fatalf("A-SC029-023 %q ids=%v want=%v", tc.text, ids, tc.ids)
		}
	}
	response, err := e.Query(context.Background(), Request{Text: "heron marsh", Profile: "en", Filters: []Filter{{Field: "tag", All: []string{"bird"}}}, Sort: &Sort{Field: "rank"}, Facets: true, Page: &Page{Offset: 1, Limit: 1}})
	if err != nil || response.Total != 3 || len(response.Results) != 1 || response.Results[0].DocID != 1 || response.Facets["tag"]["bird"] != 3 {
		t.Fatalf("field page/facet: %+v %v", response, err)
	}
	if len(response.Results[0].Locations) != 2 || response.Results[0].Locations[0].Field != "body" || response.Results[0].Locations[1].Field != "title" {
		t.Fatalf("field page locations: %+v", response.Results[0].Locations)
	}
	for _, path := range f.Requests {
		for _, l := range e.manifest.Languages {
			if path == l.QueryValues.Path() || path == l.FragmentRefs.Path() {
				t.Fatal("eager display root", path)
			}
		}
		if strings.HasPrefix(path, "fragments/") {
			t.Fatal("eager fragment", path)
		}
	}
}
