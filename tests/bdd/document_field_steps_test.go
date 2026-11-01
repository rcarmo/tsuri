//go:build bdd

package bdd

import (
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/publish"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

func initializeDocumentFieldSteps(ctx *godog.ScenarioContext) {
	var derived index.FieldDocument
	fieldManifest := func() format.Manifest {
		root := func(digit string) format.Descriptor {
			return format.Descriptor{Kind: format.KindDirectory, Digest: strings.Repeat(digit, 64), StoredSize: 1, DecodedSize: 1}
		}
		stats, values, refs := root("a"), root("b"), root("c")
		return format.Manifest{Schema: format.FieldManifestSchema, Format: format.Version{Major: format.Major}, Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: "field-contract", Revision: 1, Languages: []format.LanguageRoot{{Profile: "en", Documents: 2, TotalWords: 4, QueryStats: &stats, QueryValues: &values, FragmentRefs: &refs, Fields: []format.FieldRoot{{Name: "body", Documents: 2, TotalWords: 4, Postings: root("d"), QueryStats: root("e")}, {Name: "meta:description", Documents: 1, QueryStats: root("f")}, {Name: "title", Documents: 2, TotalWords: 2, Postings: root("1"), QueryStats: root("2")}}}}}
	}
	ctx.Step(`^the v5 field manifest preserves independent roots and rejects invalid field membership$`, func() error {
		m := fieldManifest()
		if err := m.Validate(); err != nil {
			return err
		}
		b, err := format.EncodeJSON(m)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		ref := format.FileRef{Path: "manifests/fields.json", Digest: hex.EncodeToString(sum[:]), Size: uint32(len(b))}
		got, err := format.DecodeManifest(ref, b)
		if err != nil || !reflect.DeepEqual(got, &m) {
			return fmt.Errorf("A-SC029-007 roundtrip: %+v %v", got, err)
		}
		for i, expected := range []struct{ name, postings, stats string }{{"body", "d", "e"}, {"meta:description", "", "f"}, {"title", "1", "2"}} {
			field := got.Languages[0].Fields[i]
			if field.Name != expected.name || field.Postings.Digest != strings.Repeat(expected.postings, 64) || field.QueryStats.Digest != strings.Repeat(expected.stats, 64) {
				return fmt.Errorf("A-SC029-007 field association: %+v", field)
			}
		}
		for _, mode := range []string{"duplicate", "body-count", "metadata-count", "stats", "name"} {
			bad := fieldManifest()
			fields := bad.Languages[0].Fields
			switch mode {
			case "duplicate":
				fields[1].Name = "body"
			case "body-count":
				fields[0].Documents = 1
			case "metadata-count":
				fields[1].Documents = 3
			case "stats":
				fields[1].QueryStats = format.Descriptor{}
			case "name":
				fields[1].Name = "meta:title"
			}
			if err := bad.Validate(); err == nil {
				return fmt.Errorf("A-SC029-008 admitted %s", mode)
			}
		}
		return nil
	})
	ctx.Step(`^earlier schemas reject field roots and the field-aware reader admits v5$`, func() error {
		for _, schema := range []string{format.ManifestSchema, format.ColumnManifestSchema, format.HotManifestSchema, format.QueryManifestSchema} {
			m := fieldManifest()
			m.Schema = schema
			if err := m.Validate(); err == nil {
				return fmt.Errorf("A-SC029-009 old schema %s accepted fields", schema)
			}
		}
		m := fieldManifest()
		b, err := format.EncodeJSON(m)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		digest := hex.EncodeToString(sum[:])
		ref := format.FileRef{Path: "manifests/" + digest + ".json", Digest: digest, Size: uint32(len(b))}
		head, err := format.EncodeJSON(format.Head{Schema: format.HeadSchema, FormatMajor: format.Major, Manifest: ref})
		if err != nil {
			return err
		}
		e, err := search.Open(context.Background(), &search.MapFetcher{Files: map[string][]byte{"head.json": head, ref.Path: b}})
		if err != nil || e == nil {
			return fmt.Errorf("A-SC029-009 field-aware reader: %+v %v", e, err)
		}
		return nil
	})
	ctx.Step(`^field tree emission preserves local postings and URL-free sparse lengths$`, func() error {
		roots, files, err := index.BuildFieldTrees([]index.FieldDocument{derived}, index.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2})
		if err != nil || len(roots) != 3 {
			return fmt.Errorf("A-SC029-010 emit: %+v %v", roots, err)
		}
		seen := map[string]bool{}
		heronOccurrences := make([]int, len(roots))
		var walk func(format.Descriptor, int, bool) error
		walk = func(d format.Descriptor, field int, stats bool) error {
			seen[d.Path()] = true
			record, err := format.DecodeRecord(d, files[d.Path()])
			if err != nil {
				return err
			}
			switch r := record.(type) {
			case *format.Directory:
				for _, e := range r.Entries {
					if err := walk(e.Descriptor(), field, stats); err != nil {
						return err
					}
				}
			case *format.QueryStats:
				if !stats || r.Profile != "en" || !reflect.DeepEqual(r.Docs, []uint32{8}) || !reflect.DeepEqual(r.WordCounts, []uint32{2}) {
					return fmt.Errorf("A-SC029-010 lengths: %+v", r)
				}
			case *format.PostingsRoot:
				if stats {
					return fmt.Errorf("postings in stats")
				}
				return walk(r.Blocks.Descriptor(), field, false)
			case *format.PostingsLeaf:
				if stats {
					return fmt.Errorf("postings leaf in stats")
				}
				for _, term := range r.Terms {
					if term.Key == "heron" {
						for _, occ := range term.Occurrences() {
							heronOccurrences[field]++
							position, weight := uint32(0), uint8(24)
							if roots[field].Name == "title" {
								position, weight = 1, 48
							}
							if occ.DocID != 8 || occ.Position != position || occ.Weight != weight {
								return fmt.Errorf("A-SC029-010 local occurrence: %+v", occ)
							}
						}
					}
				}
			default:
				return fmt.Errorf("unexpected field object %T", record)
			}
			return nil
		}
		for i, root := range roots {
			if root.Name != derived.Fields[i].Name || root.Documents != 1 || root.TotalWords != 2 {
				return fmt.Errorf("A-SC029-010 totals: %+v", root)
			}
			if err := walk(root.QueryStats, i, true); err != nil {
				return err
			}
			if err := walk(root.Postings, i, false); err != nil {
				return err
			}
			if heronOccurrences[i] != 1 {
				return fmt.Errorf("A-SC029-010 field %s visited %d heron occurrences; want 1", root.Name, heronOccurrences[i])
			}
		}
		if len(seen) != len(files) {
			return fmt.Errorf("A-SC029-010 incomplete closure %d/%d", len(seen), len(files))
		}
		return nil
	})
	ctx.Step(`^private field checkpoints reconstruct exact roots and reject corrupted closure without changing v4 inventory$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
		if err != nil {
			return err
		}
		p, err := build.Prepare(context.Background(), state.New("fields", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}}}, build.MemorySink{})
		if err != nil {
			return err
		}
		checkpoint, files, err := build.PrepareFieldTrees(p.Candidate, []string{"description"})
		if err != nil {
			return err
		}
		if p.Candidate.FieldTrees != nil || !reflect.DeepEqual(checkpoint.Inventory, p.Candidate.Inventory) || !reflect.DeepEqual(checkpoint.Head, p.Candidate.Head) {
			return fmt.Errorf("A-SC029-012 v4 state modified")
		}
		checked, err := build.CheckFieldTrees(checkpoint.Clone())
		if err != nil || !reflect.DeepEqual(checked, files) {
			return fmt.Errorf("A-SC029-012 checkpoint clone/reconstruction: %v", err)
		}
		if checkpoint.FieldTrees == nil || len(checkpoint.FieldTrees.Roots["en"]) == 0 || len(checkpoint.FieldTrees.Objects) == 0 {
			return fmt.Errorf("A-SC029-013 missing checkpoint mutation targets")
		}
		corruptions := 0
		for _, mode := range []string{"false-words", "extra-object", "missing-object", "selection"} {
			bad := checkpoint.Clone()
			switch mode {
			case "false-words":
				bad.FieldTrees.Roots["en"][0].TotalWords++
			case "extra-object":
				bad.FieldTrees.Objects["objects/"+strings.Repeat("a", 64)+".cbor.gz"] = 1
			case "missing-object":
				for path := range bad.FieldTrees.Objects {
					delete(bad.FieldTrees.Objects, path)
					break
				}
			case "selection":
				bad.FieldTrees.Metadata = []string{"other"}
			}
			if reflect.DeepEqual(bad, checkpoint) {
				return fmt.Errorf("A-SC029-013 %s did not mutate the checkpoint", mode)
			}
			corruptions++
			if got, err := build.CheckFieldTrees(bad); err == nil || got != nil {
				return fmt.Errorf("A-SC029-013 admitted %s", mode)
			}
		}
		if corruptions != 4 {
			return fmt.Errorf("A-SC029-013 visited %d corruptions; want 4", corruptions)
		}
		doc := checkpoint.Docs[checkpoint.IDs["a"]]
		changed, err := build.Prepare(context.Background(), checkpoint, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "changed title", Extraction: doc.Extraction}}}, build.MemorySink{})
		if err != nil {
			return err
		}
		if changed.Candidate.FieldTrees != nil || checkpoint.FieldTrees == nil {
			return fmt.Errorf("A-SC029-014 stale checkpoint lifecycle")
		}
		return nil
	})
	ctx.Step(`^explicit field emission migrates v4 once and preserves selection across no-op and changed batches$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
		if err != nil {
			return err
		}
		sink := build.MemorySink{}
		p, err := build.Prepare(context.Background(), state.New("field-migration", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}}}, sink)
		if err != nil {
			return err
		}
		candidate, err := build.Prepare(context.Background(), p.Candidate, nil, sink, build.WithSearchableFields([]string{"description"}))
		if err != nil {
			return err
		}
		m, err := format.DecodeManifest(candidate.Manifest, sink[candidate.Manifest.Path])
		if err != nil {
			return err
		}
		if candidate.Unchanged || m.Schema != format.FieldManifestSchema || len(m.Languages[0].Fields) != 3 || m.Languages[0].Postings != (format.Descriptor{}) || !reflect.DeepEqual(candidate.Candidate.QueryValues, p.Candidate.QueryValues) {
			return fmt.Errorf("A-SC029-015 migration contract")
		}
		validation, err := build.CheckWithColumns(candidate.Candidate)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(validation.Fields["en"], m.Languages[0].Fields) {
			return fmt.Errorf("A-SC029-015 validated fields differ")
		}
		for path, size := range candidate.Candidate.FieldTrees.Objects {
			if candidate.Candidate.Inventory[path] != size {
				return fmt.Errorf("A-SC029-015 missing public field object %s", path)
			}
		}
		checkSelection := func(plan *build.Plan, snapshot *state.State) error {
			manifest, err := format.DecodeManifest(plan.Manifest, sink[plan.Manifest.Path])
			if err != nil {
				return err
			}
			if manifest.Schema != format.FieldManifestSchema || len(manifest.Languages) != 1 || snapshot == nil || snapshot.FieldTrees == nil || !reflect.DeepEqual(snapshot.FieldTrees.Metadata, []string{"description"}) {
				return fmt.Errorf("A-SC029-015 lost description selection")
			}
			var names []string
			for _, field := range manifest.Languages[0].Fields {
				names = append(names, field.Name)
			}
			if !reflect.DeepEqual(names, []string{"body", "meta:description", "title"}) {
				return fmt.Errorf("A-SC029-015 field membership: %v", names)
			}
			return nil
		}
		if err := checkSelection(candidate, candidate.Candidate); err != nil {
			return err
		}
		same, err := build.Prepare(context.Background(), candidate.Candidate, nil, sink)
		if err != nil || !same.Unchanged {
			return fmt.Errorf("A-SC029-015 repeated no-op: %v", err)
		}
		if err := checkSelection(same, candidate.Candidate); err != nil {
			return err
		}
		changed, err := build.Prepare(context.Background(), candidate.Candidate, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "changed title", Extraction: e}}}, sink)
		if err != nil {
			return err
		}
		return checkSelection(changed, changed.Candidate)
	})
	ctx.Step(`^candidate field pages preserve all-match facets and materialise only selected local locations$`, func() error {
		sink := build.MemorySink{}
		var changes []build.Change
		for i := 0; i < 3; i++ {
			name := string(rune('a' + i))
			e, err := analysis.ExtractHTML(name, []byte(`<html lang="en"><body data-tsuri-filter="tag:bird">heron marsh</body></html>`))
			if err != nil {
				return err
			}
			changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: name, URL: "/" + name, Title: "heron title", Extraction: e}})
		}
		p, err := build.Prepare(context.Background(), state.New("field-page", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), changes, sink, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
		if err != nil {
			return err
		}
		b, err := format.EncodeJSON(m)
		if err != nil {
			return err
		}
		sum := sha256.Sum256(b)
		ref := format.FileRef{Path: format.ManifestPath(hex.EncodeToString(sum[:])), Digest: hex.EncodeToString(sum[:]), Size: uint32(len(b))}
		sink[ref.Path] = b
		h, err := format.DecodeHead(p.Head)
		if err != nil {
			return err
		}
		h.Manifest = ref
		sink["head.json"], err = format.EncodeJSON(h)
		if err != nil {
			return err
		}
		e, err := search.Open(context.Background(), &search.MapFetcher{Files: sink})
		if err != nil {
			return err
		}
		r, err := e.Query(context.Background(), search.Request{Text: "heron", Profile: "en", Facets: true, Page: &search.Page{Offset: 1, Limit: 1}})
		if err != nil {
			return err
		}
		if r.Total != 3 || len(r.Results) != 1 || r.Results[0].DocID != 1 || len(r.Results[0].Locations) != 2 || r.Facets["tag"]["bird"] != 3 {
			return fmt.Errorf("A-SC029-030 candidate field page: %+v", r)
		}
		if paths, err := search.Verify(context.Background(), &search.MapFetcher{Files: sink}); err != nil || len(paths) == 0 {
			return fmt.Errorf("A-SC029-035 public field closure: %v", err)
		}
		return nil
	})
	ctx.Step(`^a disposable host publishes and verifies the complete field generation$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body data-tsuri-meta="description:heron marsh">body only</body></html>`))
		if err != nil {
			return err
		}
		sink := build.MemorySink{}
		p, err := build.Prepare(context.Background(), state.New("field-host", state.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron title", Extraction: e}}}, sink, build.WithSearchableFields([]string{"description"}))
		if err != nil {
			return err
		}
		dir, err := os.MkdirTemp("", "field-host-")
		if err != nil {
			return err
		}
		defer os.RemoveAll(dir)
		store := state.DirStore{Dir: filepath.Join(dir, "private")}
		host := &publish.LocalHost{Dir: filepath.Join(dir, "public")}
		r, _, err := publish.Publish(context.Background(), store, host, p, sink, publish.Options{})
		if err != nil || !r.Verified {
			return fmt.Errorf("A-SC029-040 field host publication: %v", err)
		}
		if err := store.Commit(r); err != nil {
			return err
		}
		paths, err := search.Verify(context.Background(), search.DirFetcher(host.Dir))
		if err != nil || len(paths) != len(p.Candidate.Inventory)+1 {
			return fmt.Errorf("A-SC029-040 field host closure: %d %v", len(paths), err)
		}
		return nil
	})
	ctx.Step(`^an English edit reuses Portuguese field roots and rebuilds only the English profile$`, func() error {
		change := func(key, language, body string) (build.Change, error) {
			e, err := analysis.ExtractHTML(key, []byte(`<html lang="`+language+`"><body>`+body+`</body></html>`))
			return build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key, Title: "title", Extraction: e}}, err
		}
		a, err := change("a", "en", "heron")
		if err != nil {
			return err
		}
		b, err := change("b", "pt", "garça")
		if err != nil {
			return err
		}
		sink := build.MemorySink{}
		p, err := build.Prepare(context.Background(), state.New("field-profile-reuse", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), []build.Change{a, b}, sink, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		before := p.Candidate.Clone()
		a, err = change("a", "en", "heron marsh")
		if err != nil {
			return err
		}
		next, err := build.Prepare(context.Background(), p.Candidate, []build.Change{a}, sink)
		if err != nil {
			return err
		}
		if next.Counters.FieldDocumentsAnalysed != 1 || next.Counters.FieldProfilesRebuilt != 1 || next.Counters.LegacyPostingsProfilesRebuilt != 0 || !reflect.DeepEqual(p.Candidate, before) || !reflect.DeepEqual(next.Candidate.FieldTrees.Roots["pt"], before.FieldTrees.Roots["pt"]) {
			return fmt.Errorf("A-SC029-044 profile reuse/counters: %+v", next.Counters)
		}
		if _, err := build.CheckWithColumns(next.Candidate); err != nil {
			return err
		}
		return nil
	})
	ctx.Step(`^a title edit within one profile analyses only the changed document$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
		if err != nil {
			return err
		}
		sink := build.MemorySink{}
		changes := []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron", Extraction: e}}, {Upsert: &build.Upsert{SourceKey: "b", URL: "/b", Title: "heron", Extraction: e}}}
		p, err := build.Prepare(context.Background(), state.New("same-profile-bdd", state.Options{}), changes, sink, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		before := p.Candidate.Clone()
		changed := *changes[0].Upsert
		changed.Title = "heron title"
		next, err := build.Prepare(context.Background(), p.Candidate, []build.Change{{Upsert: &changed}}, sink)
		if err != nil {
			return err
		}
		if next.Counters.FieldDocumentsAnalysed != 1 || next.Counters.FieldProfilesRebuilt != 1 || !reflect.DeepEqual(before, p.Candidate) {
			return fmt.Errorf("A-SC029-046 changed-document analysis: %+v", next.Counters)
		}
		_, err = build.CheckWithColumns(next.Candidate)
		return err
	})
	ctx.Step(`^a title-only edit reuses body field roots without encoding the body tree$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
		if err != nil {
			return err
		}
		sink := build.MemorySink{}
		u := build.Upsert{SourceKey: "a", URL: "/a", Title: "heron", Extraction: e}
		p, err := build.Prepare(context.Background(), state.New("field-routing-bdd", state.Options{}), []build.Change{{Upsert: &u}}, sink, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		u.Title = "heron title"
		next, err := build.Prepare(context.Background(), p.Candidate, []build.Change{{Upsert: &u}}, sink)
		if err != nil {
			return err
		}
		if next.Counters.FieldTreesRebuilt != 1 || !reflect.DeepEqual(next.Candidate.FieldTrees.Roots["en"][0], p.Candidate.FieldTrees.Roots["en"][0]) {
			return fmt.Errorf("A-SC029-047 body tree emitted: %+v", next.Counters)
		}
		_, err = build.CheckWithColumns(next.Candidate)
		return err
	})
	ctx.Step(`^field length statistics encode only changed document buckets$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron</body></html>`))
		if err != nil {
			return err
		}
		sink := build.MemorySink{}
		changes := []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron", Extraction: e}}, {Upsert: &build.Upsert{SourceKey: "b", URL: "/b", Title: "heron", Extraction: e}}}
		p, err := build.Prepare(context.Background(), state.New("stats-routing-bdd", state.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}), changes, sink, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		changed := *changes[0].Upsert
		changed.Title = "heron marsh"
		next, err := build.Prepare(context.Background(), p.Candidate, []build.Change{{Upsert: &changed}}, sink)
		if err != nil {
			return err
		}
		if next.Counters.FieldStatsBucketsEncoded != 1 || next.Candidate.FieldTrees.StatsBuckets["en"]["title"][1] != p.Candidate.FieldTrees.StatsBuckets["en"]["title"][1] {
			return fmt.Errorf("A-SC029-048 stats buckets: %+v", next.Counters)
		}
		_, err = build.CheckWithColumns(next.Candidate)
		return err
	})
	ctx.Step(`^hot posting assembly encodes only changed canonical blocks$`, func() error {
		term := format.TermPostings{Key: "heron", Surfaces: []string{"heron"}, Docs: []format.DocPosting{{DocDelta: 0, WordCount: 3, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}, {DocDelta: 1, WordCount: 3, Runs: []format.Run{{Weight: 24, Positions: []uint32{0}}}}}}
		opt := index.Options{LeafBytes: 64, DocsPerLeaf: 1, Fanout: 2}
		first, err := index.AssemblePostingsIncremental("analysis-v1", "en", term, opt, nil)
		if err != nil {
			return err
		}
		term.Docs[0].Runs[0].Positions = []uint32{1}
		next, err := index.AssemblePostingsIncremental("analysis-v1", "en", term, opt, &first)
		if err != nil {
			return err
		}
		if next.BlocksEncoded != 1 || next.Blocks[1].Descriptor != first.Blocks[1].Descriptor {
			return fmt.Errorf("A-SC029-049 hot blocks encoded %d", next.BlocksEncoded)
		}
		if _, ok := next.Tree.Files[first.Blocks[1].Descriptor.Path()]; ok {
			return fmt.Errorf("A-SC029-049 untouched block emitted")
		}
		full, err := index.AssemblePostingsIncremental("analysis-v1", "en", term, opt, nil)
		if err != nil {
			return err
		}
		if full.Tree.Root != next.Tree.Root {
			return fmt.Errorf("A-SC029-049 full root differs")
		}
		return nil
	})
	ctx.Step(`^public field preparation reuses untouched hot posting blocks$`, func() error {
		ctx := context.Background()
		sink := build.MemorySink{}
		var changes []build.Change
		for _, key := range []string{"a", "b", "c"} {
			e, err := analysis.ExtractHTML(key, []byte(`<html lang="en"><body>heron marsh</body></html>`))
			if err != nil {
				return err
			}
			changes = append(changes, build.Change{Upsert: &build.Upsert{SourceKey: key, URL: "/" + key, Title: "title", Extraction: e}})
		}
		p, err := build.Prepare(ctx, state.New("hot-routing-bdd", state.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2}), changes, sink, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		before := p.Candidate.Clone()
		u := *changes[1].Upsert
		u.Extraction, err = analysis.ExtractHTML(u.SourceKey, []byte(`<html lang="en"><body>marsh heron</body></html>`))
		if err != nil {
			return err
		}
		next, err := build.Prepare(ctx, p.Candidate, []build.Change{{Upsert: &u}}, sink)
		if err != nil {
			return err
		}
		if next.Counters.FieldPostingBlocksEncoded != 2 || !reflect.DeepEqual(before, p.Candidate) {
			return fmt.Errorf("A-SC029-050 hot routing: %+v", next.Counters)
		}
		previous := before.FieldTrees.HotBlocks["en"]["body"]
		current := next.Candidate.FieldTrees.HotBlocks["en"]["body"]
		if len(previous) != 2 || len(current) != 2 {
			return fmt.Errorf("A-SC029-050 hot maps have %d/%d keys; want 2/2", len(previous), len(current))
		}
		for _, key := range []string{"heron", "marsh"} {
			blocks := current[key]
			if len(blocks) != 3 || len(previous[key]) != 3 {
				return fmt.Errorf("A-SC029-050 %s blocks have %d/%d entries; want 3/3", key, len(previous[key]), len(blocks))
			}
			for _, i := range []int{0, 2} {
				if blocks[i].Descriptor != previous[key][i].Descriptor {
					return fmt.Errorf("A-SC029-050 untouched block changed")
				}
			}
		}
		_, err = build.CheckWithColumns(next.Candidate)
		return err
	})
	ctx.Step(`^ordinary lexical posting leaves reuse unchanged canonical ranges$`, func() error {
		ctx := context.Background()
		sink := build.MemorySink{}
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>albatross barracuda crocodile dinosaur</body></html>`))
		if err != nil {
			return err
		}
		u := build.Upsert{SourceKey: "a", URL: "/a", Title: "title", Extraction: e}
		p, err := build.Prepare(ctx, state.New("lexical-routing-bdd", state.Options{LeafBytes: 70, DocsPerLeaf: 1, Fanout: 2}), []build.Change{{Upsert: &u}}, sink, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		before := p.Candidate.Clone()
		u.Extraction, err = analysis.ExtractHTML("a", []byte(`<html lang="en"><body>barracuda albatross crocodile dinosaur</body></html>`))
		if err != nil {
			return err
		}
		next, err := build.Prepare(ctx, p.Candidate, []build.Change{{Upsert: &u}}, sink)
		if err != nil {
			return err
		}
		if next.Counters.FieldLexicalLeavesEncoded != 1 || len(next.Candidate.FieldTrees.LexicalLeaves["en"]["body"]) != 2 || !reflect.DeepEqual(before, p.Candidate) {
			return fmt.Errorf("A-SC029-051 lexical routing: %+v", next.Counters)
		}
		_, err = build.CheckWithColumns(next.Candidate)
		return err
	})
	ctx.Step(`^private field state clones own nested document and checkpoint storage$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
		if err != nil {
			return err
		}
		p, err := build.Prepare(context.Background(), state.New("clone-bdd", state.Options{}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron", Extraction: e}}}, build.MemorySink{}, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		before, err := json.Marshal(p.Candidate)
		if err != nil {
			return err
		}
		copy := p.Candidate.Clone()
		documents, fields := 0, 0
		for _, doc := range copy.Docs {
			if len(doc.Extraction.Tokens) == 0 || len(doc.Analysis.Terms) == 0 {
				return fmt.Errorf("A-SC029-052 missing document mutation targets")
			}
			doc.Extraction.Tokens[0].Text = "altered"
			doc.Analysis.Terms[0].Key = "altered"
			documents++
		}
		if copy.FieldTrees == nil {
			return fmt.Errorf("A-SC029-052 missing field mutation targets")
		}
		for id, record := range copy.FieldTrees.Documents {
			for i := range record.Fields {
				if len(record.Fields[i].Analysis.Terms) == 0 {
					return fmt.Errorf("A-SC029-052 missing field terms")
				}
				record.Fields[i].Analysis.Terms[0].Key = "altered"
				fields++
			}
			copy.FieldTrees.Documents[id] = record
		}
		mutated, err := json.Marshal(copy)
		if err != nil {
			return err
		}
		if documents != 1 || fields != 2 || bytes.Equal(mutated, before) {
			return fmt.Errorf("A-SC029-052 mutated %d documents/%d fields; want 1/2", documents, fields)
		}
		after, err := json.Marshal(p.Candidate)
		if err != nil || !bytes.Equal(before, after) {
			return fmt.Errorf("A-SC029-052 clone aliases parent: %v", err)
		}
		_, err = build.CheckWithColumns(p.Candidate)
		return err
	})
	ctx.Step(`^browser query dependencies exclude runtime regular expressions$`, func() error {
		command := exec.Command("go", "test", "./client", "-count=1", "-run", "^TestCoreHasNoHTTP$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-066 core dependency driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^dense field clause tracking stays within four million bytes without losing field matches$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldClauseTrackingStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-067 clause tracking driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^single-unit field ranking stays within two and a half million bytes$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldSingleUnitDirectStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-068 direct field ranking driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^first-block word-count recording stays within two hundred thousand bytes and rejects conflicting lengths$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestMatcherWordCountReservation$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-069 word-count driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^forward-prefix matching packs ten thousand documents within eleven thousand allocations$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestForwardPrefixPackedStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-070 forward-prefix driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^prefix surface factors preserve Unicode and variant rules within two hundred and fifty allocations$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestPrefixSurfaceFactorReuse$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-071 prefix factor driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^overlapping phrase output packs ten thousand documents within five hundred allocations$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^Test(PhrasePackedOutputStorage|PhrasePositionOverflow)$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-072 phrase output driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^multi-unit ranking packs ten thousand documents within two hundred and fifty allocations$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestRankPackedMultiUnitStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-073 multi-unit rank driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^multi-unit field ranking stays within one million nine hundred thousand bytes$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldMultiUnitDirectStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-074 multi-unit field driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^field candidate handoff uses at most one hundred allocations for ten thousand documents$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldCandidateRecordStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-075 candidate handoff driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^lazy title display extraction skips term analysis$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldDisplaySkipsTermAnalysis$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-065 lazy display driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^sparse cross-field clause ranking preserves full field frequencies within 512 KiB$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldSparseCrossClauseStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-064 field clause driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^sparse multi-unit ranking allocates only for the document intersection$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestRankSparseConjunctionStorage$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-063 sparse rank driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^private field ranking uses at most eleven thousand allocations for ten thousand documents$`, func() error {
		command := exec.Command("go", "test", "./search", "-count=1", "-run", "^TestFieldRankSingleClauseBorrowsScratchCost$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-062 field rank allocation driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^differential, cross-build and asset gates execute their declared checks$`, func() error {
		for _, target := range []string{"differential", "cross-build", "assets"} {
			command := exec.Command("make", target)
			command.Dir = "../.."
			output, err := command.CombinedOutput()
			if err != nil {
				return fmt.Errorf("A-SC029-061 %s gate: %w\n%s", target, err, output)
			}
		}
		return nil
	})
	ctx.Step(`^the active fuzz gate exercises record decoding and plain-text analysis$`, func() error {
		command := exec.Command("make", "fuzz", "FUZZ_TIME=1x")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-060 active fuzz gate: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^private scalar slice cloning uses at most one hundred allocations$`, func() error {
		command := exec.Command("go", "test", "./state", "-count=1", "-run", "^TestCloneScalarSliceCost$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-059 scalar clone driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^exact field membership comparison allocates no temporary maps$`, func() error {
		command := exec.Command("go", "test", "./build", "-count=1", "-run", "^TestFieldMembershipComparison$")
		command.Dir = "../.."
		output, err := command.CombinedOutput()
		if err != nil {
			return fmt.Errorf("A-SC029-058 membership driver: %w\n%s", err, output)
		}
		return nil
	})
	ctx.Step(`^title-only updates construct postings only for the changed field$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
		if err != nil {
			return err
		}
		u := build.Upsert{SourceKey: "a", URL: "/a", Title: "old title", Extraction: e}
		sink := build.MemorySink{}
		p, err := build.Prepare(context.Background(), state.New("posting-routing-bdd", state.Options{}), []build.Change{{Upsert: &u}}, sink, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		before := p.Candidate.Clone()
		u.Title = "new title"
		next, err := build.Prepare(context.Background(), p.Candidate, []build.Change{{Upsert: &u}}, sink)
		if err != nil {
			return err
		}
		if next.Counters.FieldPostingsConstructed != 1 || !reflect.DeepEqual(before, p.Candidate) {
			return fmt.Errorf("A-SC029-057 postings constructed%d;want1", next.Counters.FieldPostingsConstructed)
		}
		_, err = build.CheckWithColumns(next.Candidate)
		return err
	})
	ctx.Step(`^posting document storage reserves distinct documents rather than occurrences$`, func() error {
		var docs []index.Analysed
		for _, id := range []uint32{9, 3, 20} {
			e, err := analysis.ExtractHTML("capacity", []byte(`<html lang="en"><body>heron heron heron</body></html>`))
			if err != nil {
				return err
			}
			docs = append(docs, index.Analysed{ID: id, Analysis: analysis.AnalyseDocument(e)})
		}
		terms, err := index.Postings(docs)
		if err != nil {
			return err
		}
		if len(terms) != 1 || terms[0].Key != "heron" {
			return fmt.Errorf("A-SC029-056 expected one heron term; got %+v", terms)
		}
		for _, term := range terms {
			if len(term.Docs) != 3 || cap(term.Docs) != 3 {
				return fmt.Errorf("A-SC029-056 document storage len%d cap%d;want3/3", len(term.Docs), cap(term.Docs))
			}
		}
		return nil
	})
	ctx.Step(`^document analysis uses at most 96 KiB for 300 plain-word tokens$`, func() error {
		e := analysis.Extraction{Language: "en"}
		for i := 0; i < 300; i++ {
			e.Tokens = append(e.Tokens, analysis.Token{Text: fmt.Sprintf("word%d", i), Position: uint32(i), Weight: 24, Origin: "body"})
		}
		var analysed analysis.Analysis
		result := testing.Benchmark(func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				analysed = analysis.AnalyseDocument(e)
			}
		})
		if analysed.WordCount != 300 || len(analysed.Terms) != 300 || analysed.Profile != "en" || analysed.Version != analysis.AnalyserVersion {
			return fmt.Errorf("A-SC029-055 analysis lost words/terms: %+v", analysed)
		}
		if result.AllocedBytesPerOp() > 96<<10 {
			return fmt.Errorf("A-SC029-055 analysis allocated%d;want<=96KiB", result.AllocedBytesPerOp())
		}
		return nil
	})
	ctx.Step(`^dense posting construction uses at most four MiB for ten thousand occurrences$`, func() error {
		docs := make([]index.Analysed, 100)
		for i := range docs {
			docs[i] = index.Analysed{ID: uint32(i), Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 100}}
			for j := 0; j < 100; j++ {
				key := fmt.Sprintf("word%d", (i+j)%200)
				docs[i].Analysis.Terms = append(docs[i].Analysis.Terms, analysis.Term{Key: key, Surface: key, Position: uint32(j), Weight: 24, Origin: "body", Kind: analysis.KindWord})
			}
		}
		var postings []format.TermPostings
		result := testing.Benchmark(func(b *testing.B) {
			for i := 0; i < b.N; i++ {
				var err error
				postings, err = index.Postings(docs)
				if err != nil {
					b.Fatal(err)
				}
			}
		})
		occurrences := 0
		for _, term := range postings {
			occurrences += len(term.Occurrences())
		}
		if len(postings) != 199 || occurrences != 10000 {
			return fmt.Errorf("A-SC029-054 produced %d terms/%d occurrences; want 199/10000", len(postings), occurrences)
		}
		if result.AllocedBytesPerOp() > 4<<20 {
			return fmt.Errorf("A-SC029-054 postings allocated%d;want<=4MiB", result.AllocedBytesPerOp())
		}
		return nil
	})
	ctx.Step(`^streamed private snapshots preserve state and canonical JSON$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
		if err != nil {
			return err
		}
		p, err := build.Prepare(context.Background(), state.New("snapshot-bdd", state.Options{}), []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "heron", Extraction: e}}}, build.MemorySink{}, build.WithSearchableFields(nil))
		if err != nil {
			return err
		}
		expectedJSON, err := json.Marshal(p.Candidate)
		if err != nil {
			return err
		}
		stored, err := state.Marshal(p.Candidate)
		if err != nil {
			return err
		}
		afterJSON, err := json.Marshal(p.Candidate)
		if err != nil || !bytes.Equal(afterJSON, expectedJSON) {
			return fmt.Errorf("A-SC029-053 encoding mutated input: %v", err)
		}
		zr, err := gzip.NewReader(bytes.NewReader(stored))
		if err != nil {
			return err
		}
		actualJSON, readErr := io.ReadAll(zr)
		closeErr := zr.Close()
		if readErr != nil || closeErr != nil || !bytes.Equal(actualJSON, expectedJSON) {
			return fmt.Errorf("A-SC029-053 canonical JSON differs: read %v, close %v", readErr, closeErr)
		}
		decoded, err := state.Unmarshal(stored)
		if err != nil {
			return err
		}
		if !reflect.DeepEqual(decoded, p.Candidate) {
			return fmt.Errorf("A-SC029-053 snapshot differs")
		}
		_, err = build.CheckWithColumns(decoded)
		return err
	})
	ctx.Step(`^I derive document fields with selected description metadata$`, func() error {
		e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body>heron marsh</body></html>`))
		if err != nil {
			return err
		}
		e.Fields = &analysis.Fields{Meta: map[string]string{"title": "Metadata heron", "description": "heron <tag>", "secret": "hidden"}}
		derived, err = index.AnalyseDocumentFields(index.Document{ID: 8, Title: "Consumer gull", Extraction: e}, []string{"description", "absent"})
		return err
	})
	ctx.Step(`^body, metadata title and selected metadata have independent weighted positions$`, func() error {
		if derived.ID != 8 || len(derived.Fields) != 3 {
			return fmt.Errorf("A-SC029-005 fields: %+v", derived)
		}
		for i, name := range []string{"body", "meta:description", "title"} {
			f := derived.Fields[i]
			if f.Name != name || f.Analysis.WordCount != 2 || f.Analysis.Profile != "en" {
				return fmt.Errorf("A-SC029-005 field: %+v", f)
			}
			position, weight := uint32(0), uint8(24)
			if name == "title" {
				position, weight = 1, 48
			}
			found := false
			for _, term := range f.Analysis.Terms {
				if term.Surface == "heron" {
					found = true
					if term.Position != position || term.Weight != weight {
						return fmt.Errorf("A-SC029-005 term: %+v", term)
					}
				}
			}
			if !found {
				return fmt.Errorf("A-SC029-005 missing heron: %s", name)
			}
		}
		return nil
	})
	ctx.Step(`^absent or unselected metadata creates no searchable field$`, func() error {
		for _, f := range derived.Fields {
			if f.Name == "meta:secret" || f.Name == "meta:absent" {
				return fmt.Errorf("A-SC029-005 unexpected field %s", f.Name)
			}
		}
		return nil
	})
	ctx.Step(`^invalid selections and malformed selected text fail without partial fields$`, func() error {
		for _, selection := range [][]string{{""}, {"title"}, {"description", "description"}, {"bad\x00name"}, {string([]byte{255})}} {
			got, err := index.AnalyseDocumentFields(index.Document{}, selection)
			if err == nil || !reflect.DeepEqual(got, index.FieldDocument{}) {
				return fmt.Errorf("A-SC029-006 selection %q: %+v %v", selection, got, err)
			}
		}
		for _, name := range []string{"title", "description"} {
			e := analysis.Extraction{Language: "en", Fields: &analysis.Fields{Meta: map[string]string{name: string([]byte{255})}}}
			got, err := index.AnalyseDocumentFields(index.Document{Extraction: e}, []string{"description"})
			if err == nil || !reflect.DeepEqual(got, index.FieldDocument{}) {
				return fmt.Errorf("A-SC029-006 text %s: %+v %v", name, got, err)
			}
		}
		return nil
	})
}
