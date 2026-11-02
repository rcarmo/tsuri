package index

import (
	"context"
	"errors"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func generationFixture(t testing.TB) (GenerationOptions, []Document) {
	t.Helper()
	options := GenerationOptions{Lineage: "catalogue", Revision: 9, Metadata: []string{"genre"}, Assets: []format.Asset{{Path: "client/worker.js", Digest: format.Digest("0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"), Size: 31}}}
	docs := profileFixture(t)
	portuguese, err := analysis.ExtractText("ação livros", "pt-PT", 24)
	if err != nil {
		t.Fatal(err)
	}
	portuguese.Fields = &analysis.Fields{Meta: map[string]string{"genre": "ficção"}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "3"}}}
	docs = append(docs, Document{ID: 0, URL: "/pt", Title: "Livros", Extraction: portuguese})
	return options, docs
}

// Verify each contextual root and require every emitted object to be reachable.
func verifyGenerationClosure(t testing.TB, result GenerationResult) {
	t.Helper()
	ctx := context.Background()
	objects := map[format.Digest]tree.Object{}
	for i, object := range result.Objects {
		if object.Descriptor.Kind.Private() || i > 0 && result.Objects[i-1].Descriptor.Digest >= object.Descriptor.Digest {
			t.Fatal("non-public or unordered closure")
		}
		objects[object.Descriptor.Digest] = object
	}
	seen := map[format.Digest]bool{}
	fetch := func(ctx context.Context, descriptor format.Descriptor) ([]byte, error) {
		object, ok := objects[descriptor.Digest]
		if !ok || object.Descriptor != descriptor {
			t.Fatal("closure missing exact descriptor", descriptor)
		}
		seen[descriptor.Digest] = true
		return object.Stored, nil
	}
	raw, _ := fetch(ctx, result.ManifestObject.Descriptor)
	record, err := format.DecodeRecord(raw, result.ManifestObject.Descriptor, format.Context{})
	if err != nil {
		t.Fatal(err)
	}
	decoded, err := format.PayloadCBOR(record)
	if err != nil {
		t.Fatal(err)
	}
	want, err := format.PayloadCBOR(result.Manifest)
	if err != nil || !reflect.DeepEqual(decoded, want) {
		t.Fatal("manifest object differs", err)
	}
	if !reflect.DeepEqual(raw, result.ManifestObject.Stored) {
		t.Fatal("manifest bytes differ from closure")
	}
	walk := func(c tree.Collection, root format.Root, visit func(any)) {
		if err := tree.Verify(ctx, fetch, c, root); err != nil {
			t.Fatal(err)
		}
		if err := tree.Walk(ctx, fetch, c, root, nil, func(item tree.Item) (bool, error) {
			value, err := c.Value(item)
			if err == nil && visit != nil {
				visit(value)
			}
			return true, err
		}); err != nil {
			t.Fatal(err)
		}
	}
	for _, p := range result.Manifest.Profiles {
		walk(tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: p.Name}, FieldCount: uint32(len(p.Fields))}, p.Stats, nil)
		walk(tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: p.Name}}, p.Values, func(value any) {
			row := value.(format.ValueRow)
			raw, _ := fetch(ctx, row.Fragment)
			record, err := format.DecodeRecord(raw, row.Fragment, format.Context{})
			if err != nil {
				t.Fatal(err)
			}
			fragment := record.(*format.Fragment)
			if fragment.DocID != row.DocDelta || fragment.URL != row.URL {
				t.Fatal("fragment identity differs")
			}
		})
		for _, field := range p.Fields {
			walk(tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: p.Name, Field: field.Name}}, field.Terms, func(value any) {
				term := value.(format.Term)
				if term.Body.Chunked {
					count := uint32(len(term.Surfaces))
					walk(tree.Collection{Role: format.RolePostings, Context: format.Context{Analyser: format.Analyser, Profile: p.Name, Field: field.Name, Key: term.Key, SurfaceCount: &count}}, term.Body.Root, nil)
				}
			})
		}
		walk(tree.Collection{Role: format.RoleFilters, Context: format.Context{Profile: p.Name}}, p.Filters, func(value any) {
			filter := value.(format.Membership)
			if filter.Body.Chunked {
				walk(tree.Collection{Role: format.RoleMembers, Context: format.Context{Profile: p.Name, Field: filter.Field, Value: filter.Value}}, filter.Body.Root, nil)
			}
		})
		for _, root := range p.Sorts {
			walk(tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: p.Name, Field: root.Field}, SortType: root.Type}, root.Root, nil)
		}
	}
	if len(seen) != len(objects) {
		t.Fatalf("unreachable objects: visited %d of %d", len(seen), len(objects))
	}
}

func TestBuildGenerationProfiles(t *testing.T) {
	options, docs := generationFixture(t)
	result, err := BuildGeneration(context.Background(), options, docs)
	if err != nil {
		t.Fatal(err)
	}
	m := result.Manifest
	if m.Lineage != "catalogue" || m.Revision != 9 || m.Analyser != format.Analyser || m.Ranking != format.Ranking || !reflect.DeepEqual(m.Assets, options.Assets) || len(m.Profiles) != 2 || len(result.Contributions) != 3 {
		t.Fatal("incomplete generation", m)
	}
	if m.Profiles[0].Name != "en" || m.Profiles[0].Documents != 2 || m.Profiles[1].Name != "pt" || m.Profiles[1].Documents != 1 {
		t.Fatal("profile grouping differs", m.Profiles)
	}
	for i, id := range []uint32{0, 2, 7} {
		if result.Contributions[i].DocID != id {
			t.Fatal("contributions not globally ID ordered")
		}
	}
	if result.ManifestObject.Descriptor.Kind != format.KindManifest {
		t.Fatal("manifest kind differs")
	}
	verifyGenerationClosure(t, result)
	slices.Reverse(docs)
	again, err := BuildGeneration(context.Background(), options, docs)
	if err != nil || !reflect.DeepEqual(result, again) {
		t.Fatal("permutation changed generation", err)
	}
	options.Revision++
	next, err := BuildGeneration(context.Background(), options, docs)
	if err != nil || next.ManifestObject.Descriptor == result.ManifestObject.Descriptor {
		t.Fatal("revision did not bind manifest", err)
	}
	if !reflect.DeepEqual(next.Manifest.Profiles, result.Manifest.Profiles) || !reflect.DeepEqual(next.Contributions, result.Contributions) {
		t.Fatal("revision changed data")
	}
}

func TestBuildGenerationRejectsGlobalConflicts(t *testing.T) {
	for _, kind := range []string{"id", "url", "sort"} {
		t.Run(kind, func(t *testing.T) {
			options, docs := generationFixture(t)
			switch kind {
			case "id":
				docs[2].ID = docs[0].ID
			case "url":
				docs[2].URL = docs[0].URL
			case "sort":
				docs[2].Extraction.Fields.Sorts["rank"] = analysis.SortValue{Type: analysis.SortString, Value: "three"}
			}
			result, err := BuildGeneration(context.Background(), options, docs)
			if err == nil || !reflect.DeepEqual(result, GenerationResult{}) {
				t.Fatal("global conflict returned generation", err)
			}
			if kind == "sort" && !errors.Is(err, ErrSortTypeConflict) {
				t.Fatal("wrong sort conflict error", err)
			}
		})
	}
}

func TestBuildGenerationEmptyAndInvalid(t *testing.T) {
	options := GenerationOptions{Lineage: "empty", Revision: 1}
	result, err := BuildGeneration(context.Background(), options, nil)
	if err != nil || len(result.Objects) != 1 || len(result.Manifest.Profiles) != 0 || len(result.Contributions) != 0 {
		t.Fatal("empty generation has data or no manifest", err)
	}
	verifyGenerationClosure(t, result)
	for _, change := range []func(*GenerationOptions){
		func(o *GenerationOptions) { o.Lineage = "" },
		func(o *GenerationOptions) { o.Lineage = string([]byte{255}) },
		func(o *GenerationOptions) { o.Revision = 0 },
		func(o *GenerationOptions) { o.Metadata = []string{"z", "a"} },
		func(o *GenerationOptions) { o.Metadata = []string{"x", "x"} },
		func(o *GenerationOptions) { o.Metadata = make([]string, 255) },
		func(o *GenerationOptions) { o.Assets = []format.Asset{{Path: "../private", Size: 1}} },
	} {
		invalid := options
		change(&invalid)
		if got, err := BuildGeneration(context.Background(), invalid, nil); err == nil || !reflect.DeepEqual(got, GenerationResult{}) {
			t.Fatal("invalid options accepted", invalid, err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if got, err := BuildGeneration(ctx, options, nil); !errors.Is(err, context.Canceled) || !reflect.DeepEqual(got, GenerationResult{}) {
		t.Fatal("cancelled assembly returned generation", err)
	}
}

func TestBuildGenerationOwnership(t *testing.T) {
	options, docs := generationFixture(t)
	wantOptions, wantDocs := generationFixture(t)
	result, err := BuildGeneration(context.Background(), options, docs)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Objects) == 0 || len(result.Manifest.Assets) == 0 || len(result.Contributions) == 0 {
		t.Fatal("missing ownership fixture output")
	}
	result.Objects[0].Stored[0] ^= 1
	result.Manifest.Assets[0].Path = "mutation"
	result.Contributions[0].FieldKeys[0].Keys[0] = "mutation"
	if !reflect.DeepEqual(options, wantOptions) || !reflect.DeepEqual(docs, wantDocs) {
		t.Fatal("generation aliases caller input")
	}
	again, err := BuildGeneration(context.Background(), options, docs)
	clean, cleanErr := BuildGeneration(context.Background(), wantOptions, wantDocs)
	if err != nil || cleanErr != nil || !reflect.DeepEqual(again, clean) {
		t.Fatal("output mutation leaked into later build", err, cleanErr)
	}
}
