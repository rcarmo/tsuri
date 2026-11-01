package search

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math"
	"reflect"
	"sort"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func mixedHotGeneration(t *testing.T, leafBytes int) map[string][]byte {
	t.Helper()
	pages := []string{
		"running runs salmon silver " + strings.Repeat("running ", 64),
		"runs running salmon " + strings.Repeat("running ", 64),
		"running runs boat silver " + strings.Repeat("running ", 64),
		"salmon boat",
	}
	var changes []build.Change
	for i, body := range pages {
		key := string(rune('a' + i))
		e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body>`+body+`</body></html>`))
		if err != nil {
			t.Fatal(err)
		}
		changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key, Extraction: e}})
	}
	sink := build.MemorySink{}
	plan, err := build.Prepare(context.Background(), state.New("mixed", state.Options{LeafBytes: leafBytes, DocsPerLeaf: 1, Fanout: 2}), changes, sink)
	if err != nil {
		t.Fatal(err)
	}
	files := map[string][]byte{"head.json": plan.Head}
	for path, data := range sink {
		files[path] = data
	}
	// The inherited hot-root contract is schema v3. Current query/field
	// generations have separate schema gates and must not admit these roots.
	head, err := format.DecodeHead(plan.Head)
	if err != nil {
		t.Fatal(err)
	}
	manifest, err := format.DecodeManifest(head.Manifest, files[head.Manifest.Path])
	if err != nil {
		t.Fatal(err)
	}
	manifest.Schema = format.HotManifestSchema
	for i := range manifest.Languages {
		manifest.Languages[i].QueryStats = nil
	}
	if err := manifest.Validate(); err != nil {
		t.Fatal(err)
	}
	raw, err := format.EncodeJSON(manifest)
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256(raw)
	head.Manifest = format.FileRef{Digest: hex.EncodeToString(digest[:]), Size: uint32(len(raw))}
	head.Manifest.Path = format.ManifestPath(head.Manifest.Digest)
	files[head.Manifest.Path] = raw
	files["head.json"], err = format.EncodeJSON(head)
	if err != nil {
		t.Fatal(err)
	}
	return files
}

// A-SC026-015: one request mixes ordinary/exact, hot/prefix and hot/phrase
// units. The large-leaf generation supplies the ordinary-only comparison.
func TestMixedHotQuery(t *testing.T) {
	const text = `salmon run "silver running" ru*`
	ctx := context.Background()
	ordinary := mixedHotGeneration(t, 1<<20)
	mixed := mixedHotGeneration(t, 256)
	var blocks []string
	ordinaryLeaves, roots := 0, 0
	inspect, err := Open(ctx, &MapFetcher{Files: mixed})
	if err != nil {
		t.Fatal(err)
	}
	var visit func(format.Descriptor, bool)
	visit = func(d format.Descriptor, hot bool) {
		r, err := format.DecodeRecord(d, mixed[d.Path()])
		if err != nil {
			t.Fatal(err)
		}
		switch r := r.(type) {
		case *format.Directory:
			for _, entry := range r.Entries {
				visit(entry.Descriptor(), hot)
			}
		case *format.PostingsRoot:
			roots++
			visit(r.Blocks.Descriptor(), true)
		case *format.PostingsLeaf:
			if hot {
				blocks = append(blocks, d.Path())
			} else {
				ordinaryLeaves++
			}
		}
	}
	visit(inspect.manifest.Languages[0].Postings, false)
	if roots == 0 || len(blocks) < 2 || ordinaryLeaves == 0 {
		t.Fatalf("mixed fixture: roots=%d blocks=%d ordinary=%d", roots, len(blocks), ordinaryLeaves)
	}
	sort.Strings(blocks)
	openEngine := func(files map[string][]byte, budget int64) *Engine {
		t.Helper()
		e, err := OpenWith(ctx, &MapFetcher{Files: files}, Options{CacheBytes: budget})
		if err != nil {
			t.Fatal(err)
		}
		return e
	}
	baseline, err := openEngine(ordinary, -1).Query(ctx, Request{Text: text, Profile: "en"})
	if err != nil || baseline.Total != 1 || len(baseline.Results) != 1 || baseline.Results[0].DocID != 0 {
		t.Fatalf("A-SC026-015 ordinary mixed query: %+v %v", baseline, err)
	}
	positions, weights := make([]uint32, 68), make([]float64, 68)
	for i := range positions {
		positions[i], weights[i] = uint32(i), 24
	}
	want := baseline.Results[0]
	if !reflect.DeepEqual(want.Positions, positions) || !reflect.DeepEqual(want.Weights, weights) {
		t.Fatalf("A-SC026-015 independent ordinary hits: %v / %v", want.Positions, want.Weights)
	}
	for _, mode := range []struct {
		name   string
		budget int64
	}{{"disabled", -1}, {"one-byte", 1}, {"retained", 0}} {
		t.Run(mode.name, func(t *testing.T) {
			budget := mode.budget
			fetch := &MapFetcher{Files: mixed}
			e, err := OpenWith(ctx, fetch, Options{CacheBytes: budget})
			if err != nil {
				t.Fatal(err)
			}
			for i, temperature := range []string{"cold", "repeat"} {
				beforeRequests := len(fetch.Requests)
				got, err := e.Query(ctx, Request{Text: text, Profile: "en"})
				if err != nil || got.Total != 1 || len(got.Results) != 1 {
					t.Fatalf("A-SC026-015 %s query: %+v %v", temperature, got, err)
				}
				r := got.Results[0]
				if r.DocID != want.DocID || math.IsNaN(r.Score) || math.IsInf(r.Score, 0) || math.Abs(r.Score-want.Score) > 1e-12 || !reflect.DeepEqual(r.Positions, positions) || !reflect.DeepEqual(r.Weights, weights) {
					t.Fatalf("A-SC026-015 %s disagrees with ordinary units: %+v", temperature, r)
				}
				requests := len(fetch.Requests) - beforeRequests
				if i == 1 && budget == 0 {
					if requests != 0 {
						t.Fatalf("A-SC026-015 retained warm query fetched %d objects", requests)
					}
				} else if requests == 0 {
					t.Fatalf("A-SC026-015 %s query did not fetch required objects", temperature)
				}
				t.Logf("%s query requests=%d", temperature, requests)
			}
			before := e.CacheStats()
			cancelled, cancel := context.WithCancel(ctx)
			cancel()
			got, err := e.Query(cancelled, Request{Text: text, Profile: "en"})
			if !errors.Is(err, context.Canceled) || len(got.Results) != 0 || e.CacheStats().ResidentBytes > before.ResidentBytes || e.CacheStats().PendingObjects != 0 {
				t.Fatalf("A-SC026-015 cancellation retained work: %+v %v %+v", got, err, e.CacheStats())
			}
			files := make(map[string][]byte, len(mixed))
			for path, data := range mixed {
				files[path] = data
			}
			e = openEngine(files, budget)
			if _, err := e.Query(ctx, Request{Text: "salmon", Profile: "en"}); err != nil {
				t.Fatal(err)
			}
			before = e.CacheStats()
			bad := append([]byte(nil), files[blocks[len(blocks)-1]]...)
			bad[len(bad)-1] ^= 1
			files[blocks[len(blocks)-1]] = bad
			got, err = e.Query(ctx, Request{Text: text, Profile: "en"})
			if CodeOf(err) != format.CodeDigest || len(got.Results) != 0 || e.CacheStats().ResidentBytes > before.ResidentBytes || e.CacheStats().PendingObjects != 0 {
				t.Fatalf("A-SC026-015 corruption retained work: %+v %v %+v", got, err, e.CacheStats())
			}
		})
	}
}
