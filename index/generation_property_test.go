package index

import (
	"context"
	"crypto/sha256"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

func TestBuildGenerationStoredManifestLimit(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	for _, count := range []int{24000, 40000} {
		t.Run(fmt.Sprint(count), func(t *testing.T) {
			assets := make([]format.Asset, count)
			for i := range assets {
				name := fmt.Sprintf("client/%05d.js", i)
				digest := sha256.Sum256([]byte(name))
				assets[i] = format.Asset{Path: name, Digest: format.Digest(fmt.Sprintf("%x", digest)), Size: 1}
			}
			options := GenerationOptions{Lineage: "budget", Revision: 1, Assets: assets}
			_, descriptor, err := format.Encode(format.Manifest{Lineage: options.Lineage, Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking, Assets: assets, Profiles: []format.ProfileRef{}})
			if err != nil {
				t.Fatal(err)
			}
			result, err := BuildGeneration(context.Background(), options, nil)
			if count == 24000 {
				if descriptor.DecodedSize <= format.MaxManifestStoredSize || descriptor.StoredSize > format.MaxManifestStoredSize {
					t.Fatalf("fixture does not distinguish stored/decoded limits: %+v", descriptor)
				}
				if err != nil || result.ManifestObject.Descriptor != descriptor {
					t.Fatal("valid stored manifest rejected", err)
				}
			} else {
				if descriptor.StoredSize <= format.MaxManifestStoredSize {
					t.Fatal("fixture does not exceed stored limit")
				}
				if format.CodeOf(err) != format.CodeSize || !reflect.DeepEqual(result, GenerationResult{}) {
					t.Fatal("oversized stored manifest accepted", err)
				}
			}
		})
	}
}

func TestBuildGenerationChunkedClosure(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	extraction, err := analysis.ExtractText("common", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	extraction.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"all"}}}
	docs := make([]Document, 4200)
	for i := range docs {
		ex := extraction
		ex.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"all", fmt.Sprintf("u%04d-%s", i, strings.Repeat("x", 200))}}}
		docs[i] = Document{ID: uint32(i), URL: fmt.Sprintf("/doc/%d", i), Extraction: ex}
	}
	result, err := BuildGeneration(context.Background(), GenerationOptions{Lineage: "chunks", Revision: 1}, docs)
	if err != nil {
		t.Fatal(err)
	}
	kinds := map[format.Kind]bool{}
	for _, object := range result.Objects {
		kinds[object.Descriptor.Kind] = true
	}
	if !kinds[format.KindPostingChunk] || !kinds[format.KindMemberChunk] || !kinds[format.KindNode] {
		t.Fatal("fixture does not exercise nested closure", kinds)
	}
	verifyGenerationClosure(t, result)
	output, err := NewOutput(context.Background(), result, nil, nil)
	if err != nil || output == nil || len(output.files) != len(result.Objects) {
		t.Fatal("chunked generation did not form a complete output", err)
	}
	for _, kind := range []format.Kind{format.KindPostingChunk, format.KindMemberChunk, format.KindNode} {
		incomplete := result
		incomplete.Objects = append([]tree.Object{}, result.Objects...)
		for i, object := range incomplete.Objects {
			if object.Descriptor.Kind == kind {
				incomplete.Objects = append(incomplete.Objects[:i], incomplete.Objects[i+1:]...)
				break
			}
		}
		if output, err := NewOutput(context.Background(), incomplete, nil, nil); err == nil || output != nil {
			t.Fatalf("missing %d object was accepted", kind)
		}
	}
}

func TestBuildGenerationConcurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	options, docs := generationFixture(t)
	want, err := BuildGeneration(context.Background(), options, docs)
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 3 {
				result, err := BuildGeneration(context.Background(), options, docs)
				if err != nil || !reflect.DeepEqual(result, want) {
					t.Error("concurrent generation differs", err)
					return
				}
				result.ManifestObject.Stored[0] ^= 1
			}
		})
	}
	wg.Wait()
}

func FuzzBuildGeneration(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{0, 1, 2, 3})
	f.Add([]byte("metadata e ação"))
	f.Fuzz(func(t *testing.T, data []byte) {
		if len(data) > 32 {
			t.Skip()
		}
		options := GenerationOptions{Lineage: "fuzz", Revision: 1}
		docs := make([]Document, len(data))
		counts := map[string]uint32{}
		for i, value := range data {
			language := []string{"en", "pt", "ja"}[int(value)%3]
			extraction, err := analysis.ExtractText("word", language, 24)
			if err != nil {
				t.Fatal(err)
			}
			docs[i] = Document{ID: uint32(i) * 17, URL: fmt.Sprintf("/%d", i), Extraction: extraction}
			counts[analysis.ProfileFor(language).Name]++
		}
		result, err := BuildGeneration(context.Background(), options, docs)
		if err != nil {
			t.Fatal(err)
		}
		if len(result.Manifest.Profiles) != len(counts) || len(result.Contributions) != len(docs) {
			t.Fatal("missing live rows")
		}
		for _, profile := range result.Manifest.Profiles {
			if profile.Documents != counts[profile.Name] {
				t.Fatal("profile count differs from language oracle")
			}
		}
		verifyGenerationClosure(t, result)
		slices.Reverse(docs)
		again, err := BuildGeneration(context.Background(), options, docs)
		if err != nil || !reflect.DeepEqual(result, again) {
			t.Fatal("permutation changed generation", err)
		}
	})
}
