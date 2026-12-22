package browsercore

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"slices"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	layout "gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"github.com/cucumber/godog"
)

func layoutFixture(t reactorTB) map[string][]byte {
	t.Helper()
	x, err := analysis.ExtractText("heron", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	g, err := index.BuildGeneration(context.Background(), index.GenerationOptions{Lineage: "browser-reactor", Revision: 1}, []index.Document{{ID: 0, URL: "/a", Title: "Title", Extraction: x}})
	if err != nil {
		t.Fatal(err)
	}
	files, err := generationFiles(g)
	if err != nil {
		t.Fatal(err)
	}
	return files
}
func generationFiles(g index.GenerationResult) (map[string][]byte, error) {
	files := map[string][]byte{}
	for _, o := range g.Objects {
		files[o.Descriptor.Path()] = o.Stored
	}
	files[g.ManifestObject.Descriptor.Path()] = g.ManifestObject.Stored
	d := g.ManifestObject.Descriptor
	head, err := layout.EncodeHead(layout.Head{Schema: layout.HeadSchema, FormatMajor: layout.Major, Manifest: layout.FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}})
	if err != nil {
		return nil, err
	}
	files["head.json"] = head
	return files, nil
}

type browserMapFetcher struct {
	Files    map[string][]byte
	Requests []string
}

func (f *browserMapFetcher) Fetch(ctx context.Context, path string, limit int64) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	f.Requests = append(f.Requests, path)
	b, ok := f.Files[path]
	if !ok {
		return nil, fs.ErrNotExist
	}
	if int64(len(b)) > limit {
		return nil, &layout.Error{Code: layout.CodeSize, Message: "fixture fetch limit"}
	}
	return append([]byte(nil), b...), nil
}
func reactorFragmentPath(tb reactorTB) string {
	tb.Helper()
	x, err := analysis.ExtractText("heron", "en", 24)
	if err != nil {
		tb.Fatal(err)
	}
	a, err := index.AnalyseDocument(context.Background(), "en", nil, index.Document{ID: 0, URL: "/a", Title: "Title", Extraction: x})
	if err != nil {
		tb.Fatal(err)
	}
	return a.Fragment.Descriptor.Path()
}
func TestReactorContentAddressedGeneration(t *testing.T) {
	files := layoutFixture(t)
	r := reactorOpen(t, files)
	op, status := reactorBegin(t, r, QueryKind, []string{"heron", `{"profile":"en"}`})
	if status != OK {
		t.Fatal(status)
	}
	raw, paths := reactorDrive(t, r, op, files)
	var q QueryResponse
	if err := json.Unmarshal(raw, &q); err != nil {
		t.Fatal(err)
	}
	if q.Total != 1 || len(q.Results) != 1 || q.Results[0].URL != "" {
		t.Fatal("compact query", string(raw))
	}
	for _, path := range paths {
		if !strings.HasPrefix(path, "objects/") && !strings.HasPrefix(path, "manifests/") {
			t.Fatal("non-object query path", path)
		}
	}
	b, err := json.Marshal(q.Results[0].Ref)
	if err != nil {
		t.Fatal(err)
	}
	op, status = reactorBegin(t, r, DataKind, []string{string(b)})
	if status != OK {
		t.Fatal(status)
	}
	raw, paths = reactorDrive(t, r, op, files)
	if !slices.Contains(paths, reactorFragmentPath(t)) {
		t.Fatal("lazy fragment paths", paths)
	}
	var data ResultData
	if err = json.Unmarshal(raw, &data); err != nil {
		t.Fatal(err)
	}
	if data.URL != "/a" || data.Excerpt != "heron" || len(data.Fields) != 1 || data.Fields[0].Field != "body" || len(data.Highlights) != 1 || data.Highlights[0].End != 5 {
		t.Fatal("field data", string(raw))
	}
}
func TestReactorFilterValueCounts(t *testing.T) {
	ctx := context.Background()
	docs := make([]index.Document, 2)
	for i := range docs {
		x, err := analysis.ExtractText("heron", "en", 24)
		if err != nil {
			t.Fatal(err)
		}
		x.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"water"}}}
		docs[i] = index.Document{ID: uint32(i), URL: fmt.Sprintf("/counts/%d", i), Extraction: x}
	}
	g, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "counts", Revision: 1}, docs)
	if err != nil {
		t.Fatal(err)
	}
	files, err := generationFiles(g)
	if err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{}
	for _, o := range g.Objects {
		if o.Descriptor.Kind == layout.KindProfileIndex || o.Descriptor.Kind == layout.KindFilterLeaf || o.Descriptor.Kind == layout.KindNode {
			allowed[o.Descriptor.Path()] = true
		}
	}
	r := reactorOpen(t, files)
	op, status := reactorBegin(t, r, FilterValues, []string{"en"})
	if status != OK {
		t.Fatal(status)
	}
	raw, paths := reactorDrive(t, r, op, files)
	var q QueryResponse
	if err := json.Unmarshal(raw, &q); err != nil {
		t.Fatal(err)
	}
	if q.Total != 0 || len(q.Results) != 0 || q.Facets["tag"]["water"] != 2 {
		t.Fatal("profile counts", string(raw))
	}
	for _, path := range paths {
		if !allowed[path] {
			t.Fatal("non-filter listing read", path)
		}
	}
}

type reactorTB interface {
	Helper()
	Fatal(...any)
	Fatalf(string, ...any)
}
type reactorScenarioTB struct{ godog.TestingT }

func (reactorScenarioTB) Helper() {}

type reactorScenario struct {
	files     map[string][]byte
	allowed   map[string]bool
	r         *Reactor
	response  QueryResponse
	paths     []string
	ref       []byte
	recovered int
}

func (s *reactorScenario) query(tb reactorTB, kind uint32, args []string) {
	op, status := reactorBegin(tb, s.r, kind, args)
	if status != OK {
		tb.Fatalf("begin: %d: %s", status, s.r.Output(s.r.OutputHandle()))
	}
	raw, paths := reactorDrive(tb, s.r, op, s.files)
	s.paths = paths
	s.response = QueryResponse{}
	if err := json.Unmarshal(raw, &s.response); err != nil {
		tb.Fatal(err)
	}
}
func TestLayoutReactorScenarios(t *testing.T) {
	suite := godog.TestSuite{Name: "layout-reactor", ScenarioInitializer: func(sc *godog.ScenarioContext) {
		var s reactorScenario
		sc.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			s = reactorScenario{}
			return ctx, nil
		})
		sc.Step(`^a canonical generation with body and title fields$`, func(ctx context.Context) {
			tb := reactorScenarioTB{godog.T(ctx)}
			s.files = layoutFixture(tb)
			s.r = reactorOpen(tb, s.files)
		})
		sc.Step(`^the reactor opens and searches through borrowed supplies$`, func(ctx context.Context) {
			s.query(reactorScenarioTB{godog.T(ctx)}, QueryKind, []string{"heron", `{"profile":"en"}`})
		})
		sc.Step(`^compact references are independent and fragments remain lazy$`, func(ctx context.Context) {
			tb := reactorScenarioTB{godog.T(ctx)}
			if s.response.Total != 1 || len(s.response.Results) != 1 || s.response.Results[0].URL != "" {
				tb.Fatal("compact response", s.response)
			}
			if slices.Contains(s.paths, reactorFragmentPath(tb)) {
				tb.Fatal("eager fragment", s.paths)
			}
			old := s.response.Results[0].Ref
			old.Positions[0] = 999
			old.Weights[0] = 999
			old.Locations[0].Positions[0] = 888
			s.query(tb, QueryKind, []string{"heron", `{"profile":"en"}`})
			ref := s.response.Results[0].Ref
			if len(s.paths) != 0 || ref.Positions[0] != 0 || ref.Weights[0] != 24 || ref.Locations[0].Positions[0] != 0 || old.Positions[0] != 999 || old.Locations[0].Positions[0] != 888 {
				tb.Fatal("reference isolation or cache", s.paths, ref)
			}
			var err error
			s.ref, err = json.Marshal(ref)
			if err != nil {
				tb.Fatal(err)
			}
		})
		sc.Step(`^result data contains the owned field display and UTF-16 highlights$`, func(ctx context.Context) {
			tb := reactorScenarioTB{godog.T(ctx)}
			op, status := reactorBegin(tb, s.r, DataKind, []string{string(s.ref)})
			if status != OK {
				tb.Fatal(status)
			}
			raw, paths := reactorDrive(tb, s.r, op, s.files)
			var data ResultData
			if err := json.Unmarshal(raw, &data); err != nil {
				tb.Fatal(err)
			}
			if !slices.Contains(paths, reactorFragmentPath(tb)) || data.URL != "/a" || data.Title != "Title" || data.Excerpt != "heron" || len(data.Fields) != 1 || data.Fields[0].Field != "body" || len(data.Highlights) != 1 || data.Highlights[0].Start != 0 || data.Highlights[0].End != 5 {
				tb.Fatal("field data", string(raw), paths)
			}
		})
		sc.Step(`^a reactor waiting for a routed public object$`, func(ctx context.Context) {
			tb := reactorScenarioTB{godog.T(ctx)}
			s.files = layoutFixture(tb)
			s.r = reactorOpen(tb, s.files)
		})
		sc.Step(`^its supply fails or the operation is cancelled$`, func(ctx context.Context) {
			tb := reactorScenarioTB{godog.T(ctx)}
			for _, mode := range []string{"digest", "fetch", "cancel"} {
				s.r = reactorOpen(tb, s.files)
				op, status := reactorBegin(tb, s.r, QueryKind, []string{"heron", `{"profile":"en"}`})
				if status != OK || s.r.Next(op) != Need {
					tb.Fatal("query need")
				}
				var n reactorNeed
				if err := json.Unmarshal(reactorCopyOutput(tb, s.r), &n); err != nil {
					tb.Fatal(err)
				}
				if mode == "cancel" {
					s.r.Cancel(op)
					status = s.r.Next(op)
				} else {
					bytes := append([]byte(nil), s.files[n.Path]...)
					supplyMode := uint32(0)
					if mode == "fetch" {
						bytes = []byte(`{"code":"offline","message":"fixture offline"}`)
						supplyMode = 1
					} else {
						bytes[len(bytes)/2] ^= 0xff
					}
					h := reactorInput(tb, s.r, bytes)
					status = s.r.Supply(op, n.Kind, n.TokenLow, n.TokenHigh, h, supplyMode)
					s.r.InputRelease(h)
				}
				if status != Error {
					tb.Fatal("failure accepted", mode, status)
				}
				first := string(reactorCopyOutput(tb, s.r))
				if s.r.Next(op) != Error || string(reactorCopyOutput(tb, s.r)) != first {
					tb.Fatal("first failure changed")
				}
				cache := s.r.engine.CacheStats()
				if cache.PendingObjects != 0 || cache.ResidentBytes != 0 {
					tb.Fatal("failed query admitted objects", cache)
				}
				s.r.Close(op)
				s.query(tb, QueryKind, []string{"heron", `{"profile":"en"}`})
				if s.response.Total != 1 || !slices.Contains(s.paths, n.Path) {
					tb.Fatal("retry", s.response, s.paths)
				}
				s.recovered++
			}
		})
		sc.Step(`^the operation retains its first error without admitting partial objects$`, func() error {
			if s.recovered != 3 {
				return fmt.Errorf("only %d failure/recovery paths checked", s.recovered)
			}
			return nil
		})
		sc.Step(`^a following query retries the dependencies and succeeds$`, func() error {
			if s.response.Total != 1 || len(s.response.Results) != 1 {
				return fmt.Errorf("recovery response: %+v", s.response)
			}
			return nil
		})
		sc.Step(`^a canonical generation with named filter memberships$`, func(ctx context.Context) {
			tb := reactorScenarioTB{godog.T(ctx)}
			docs := make([]index.Document, 2)
			for i := range docs {
				x, err := analysis.ExtractText("heron", "en", 24)
				if err != nil {
					tb.Fatal(err)
				}
				x.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"water"}}}
				docs[i] = index.Document{ID: uint32(i), URL: fmt.Sprintf("/counts/%d", i), Extraction: x}
			}
			g, err := index.BuildGeneration(ctx, index.GenerationOptions{Lineage: "counts", Revision: 1}, docs)
			if err != nil {
				tb.Fatal(err)
			}
			s.files, err = generationFiles(g)
			if err != nil {
				tb.Fatal(err)
			}
			pi := g.ProfileIndexes["en"]
			s.allowed = map[string]bool{g.Manifest.Profiles[0].Index.Path(): true}
			for _, entry := range pi.Filters.Entries {
				s.allowed[entry.Child.Path()] = true
			}
			s.r = reactorOpen(tb, s.files)
		})
		sc.Step(`^the reactor lists filter values through borrowed supplies$`, func(ctx context.Context) { s.query(reactorScenarioTB{godog.T(ctx)}, FilterValues, []string{"en"}) })
		sc.Step(`^complete profile counts are returned without member or document payloads$`, func() error {
			if s.response.Total != 0 || len(s.response.Results) != 0 || s.response.Facets["tag"]["water"] != 2 {
				return fmt.Errorf("profile counts: %+v", s.response)
			}
			for _, path := range s.paths {
				if !s.allowed[path] {
					return fmt.Errorf("non-filter read: %s", path)
				}
			}
			return nil
		})
	}, Options: &godog.Options{Format: "progress", Paths: []string{"specs/reactor.feature"}, Strict: true, TestingT: t}}
	if suite.Run() != 0 {
		t.Fatal("reactor scenarios failed")
	}
}
