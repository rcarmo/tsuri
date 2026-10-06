//go:build bdd

package bdd

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"reflect"
	"strings"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/search"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/cucumber/godog"
)

func initializeDocumentFieldSteps(ctx *godog.ScenarioContext) {
	var derived index.FieldDocument
	fieldManifest := func() format.Manifest {
		d := format.Descriptor{Kind: format.KindDirectory, Digest: strings.Repeat("a", 64), StoredSize: 1, DecodedSize: 1}
		return format.Manifest{Schema: format.FieldManifestSchema, Format: format.Version{Major: format.Major}, Analyser: analysis.AnalyserVersion, Ranking: index.RankingVersion, Lineage: "field-contract", Revision: 1, Languages: []format.LanguageRoot{{Profile: "en", Documents: 2, TotalWords: 4, QueryStats: &d, QueryValues: &d, FragmentRefs: &d, Fields: []format.FieldRoot{{Name: "body", Documents: 2, TotalWords: 4, Postings: d, QueryStats: d}, {Name: "meta:description", Documents: 1, QueryStats: d}, {Name: "title", Documents: 2, TotalWords: 2, Postings: d, QueryStats: d}}}}}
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
	ctx.Step(`^earlier schemas reject field roots and the body-only reader rejects v5$`, func() error {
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
		if err == nil || e != nil || search.CodeOf(err) != format.CodeUnsupportedSchema {
			return fmt.Errorf("A-SC029-009 body-only reader: %+v %v", e, err)
		}
		return nil
	})
	ctx.Step(`^field tree emission preserves local postings and URL-free sparse lengths$`, func() error {
		roots, files, err := index.BuildFieldTrees([]index.FieldDocument{derived}, index.Options{LeafBytes: 1, DocsPerLeaf: 1, Fanout: 2})
		if err != nil || len(roots) != 3 {
			return fmt.Errorf("A-SC029-010 emit: %+v %v", roots, err)
		}
		seen := map[string]bool{}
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
			if got, err := build.CheckFieldTrees(bad); err == nil || got != nil {
				return fmt.Errorf("A-SC029-013 admitted %s", mode)
			}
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
		same, err := build.Prepare(context.Background(), candidate.Candidate, nil, sink)
		if err != nil || !same.Unchanged {
			return fmt.Errorf("A-SC029-015 repeated no-op: %v", err)
		}
		changed, err := build.Prepare(context.Background(), candidate.Candidate, []build.Change{{Upsert: &build.Upsert{SourceKey: "a", URL: "/a", Title: "changed title", Extraction: e}}}, sink)
		if err != nil {
			return err
		}
		m, err = format.DecodeManifest(changed.Manifest, sink[changed.Manifest.Path])
		if err != nil || m.Schema != format.FieldManifestSchema {
			return fmt.Errorf("A-SC029-015 selection persistence: %v", err)
		}
		return nil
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
		// Open a v4 view, then install the verified candidate field manifest.
		m, err := format.DecodeManifest(p.Manifest, sink[p.Manifest.Path])
		if err != nil {
			return err
		}
		fields := m.Languages[0].Fields
		m.Schema = format.QueryManifestSchema
		m.Languages[0].Fields = nil
		m.Languages[0].Postings = fields[0].Postings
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
		e.Manifest().Schema = format.FieldManifestSchema
		e.Manifest().Languages[0].Fields = fields
		e.Manifest().Languages[0].Postings = format.Descriptor{}
		r, err := e.Query(context.Background(), search.Request{Text: "heron", Profile: "en", Facets: true, Page: &search.Page{Offset: 1, Limit: 1}})
		if err != nil {
			return err
		}
		if r.Total != 3 || len(r.Results) != 1 || r.Results[0].DocID != 1 || len(r.Results[0].Locations) != 2 || r.Facets["tag"]["bird"] != 3 {
			return fmt.Errorf("A-SC029-030 candidate field page: %+v", r)
		}
		return nil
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
