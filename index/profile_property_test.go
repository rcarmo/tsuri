package index

import (
	"context"
	"fmt"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

func TestBuildProfileConcurrent(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	docs := profileFixture(t)
	expected, err := BuildProfile(context.Background(), "en", []string{"genre"}, docs)
	if err != nil {
		t.Fatal(err)
	}
	results := make(chan error, 8)
	for range 8 {
		go func() {
			for range 5 {
				got, err := BuildProfile(context.Background(), "en", []string{"genre"}, docs)
				if err != nil || !reflect.DeepEqual(got, expected) {
					results <- fmt.Errorf("concurrent profile differs: %v", err)
					return
				}
			}
			results <- nil
		}()
	}
	for range 8 {
		if err := <-results; err != nil {
			t.Error(err)
		}
	}
	if !reflect.DeepEqual(docs, profileFixture(t)) {
		t.Fatal("profile callers lost ownership")
	}
}
func TestBuildProfileBoundaryAndHTML(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	metadata := make([]string, 254)
	for i := range metadata {
		metadata[i] = fmt.Sprintf("m%03d", i)
	}
	result, err := BuildProfile(context.Background(), "en", metadata, profileFixture(t))
	if err != nil || len(result.ProfileIndex.Fields) != 256 {
		t.Fatal("maximum field indices rejected", err)
	}
	if _, _, err := format.Encode(format.Manifest{Lineage: "test", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking, Profiles: []format.ProfileRef{result.Ref}}); err != nil {
		t.Fatal(err)
	}
	extraction, err := analysis.ExtractHTML("source", []byte(`<html lang="pt"><body><h1 id="sec">Café</h1><p>texto</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	analysed, err := AnalyseDocument(context.Background(), "pt", nil, Document{ID: ^uint32(0), URL: "/pt", Title: "Título", Extraction: extraction})
	if err != nil {
		t.Fatal(err)
	}
	record, err := format.DecodeRecord(analysed.Fragment.Stored, analysed.Fragment.Descriptor, format.Context{})
	if err != nil {
		t.Fatal(err)
	}
	fragment := record.(*format.Fragment)
	if fragment.DocID != ^uint32(0) || len(fragment.Anchors) != 1 || fragment.Anchors[0].ID != "sec" {
		t.Fatal("HTML/maximum-ID fragment lost anchors")
	}
	empty, err := analysis.ExtractText("", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	result, err = BuildProfile(context.Background(), "en", nil, []Document{{ID: ^uint32(0), URL: "/empty", Extraction: empty}})
	if err != nil {
		t.Fatal(err)
	}
	pi := result.ProfileIndex
	if pi.Documents != 1 || pi.Fields[0].Documents != 1 || pi.Fields[0].TotalWords != 0 || pi.Fields[1].Documents != 1 || pi.Fields[1].TotalWords != 0 {
		t.Fatalf("zero-length fields lost document membership: %+v", pi.Fields)
	}
}
func FuzzBuildProfile(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	f.Add([]byte{0, 1, 8, 16, 128, 255})
	f.Add([]byte("field totals"))
	f.Fuzz(func(t *testing.T, input []byte) {
		if len(input) > 32 {
			t.Skip()
		}
		language := "en"
		if len(input) > 0 && input[0]&128 != 0 {
			language = "pt"
		}
		docs := make([]Document, 8)
		expected := []uint64{8, 0, 8, 0, 0, 0, 0, 0}
		for i := range docs {
			b := byte(0)
			if len(input) > 0 {
				b = input[i%len(input)]
			}
			words := []string{"alpha", "beta", "gamma"}[:int(b%4)]
			extraction, err := analysis.ExtractText(strings.Join(words, " "), language, 24)
			if err != nil {
				t.Fatal(err)
			}
			extraction.Fields = &analysis.Fields{Meta: map[string]string{"unselected": "kept"}, Filters: map[string][]string{"tag": {"one", "one"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: strconv.Itoa(int(b))}}}
			if b&8 != 0 {
				extraction.Fields.Meta["genre"] = "space opera"
				expected[4]++
				expected[5] += 2
			}
			title := ""
			if b&16 != 0 {
				title = "<b>literal</b>"
				expected[3]++
			}
			expected[1] += uint64(len(extraction.Tokens))
			docs[i] = Document{ID: uint32(i * 257), URL: fmt.Sprintf("/d%d", i), Title: title, Extraction: extraction}
		}
		result, err := BuildProfile(context.Background(), language, []string{"genre", "missing"}, docs)
		if err != nil {
			t.Fatal(err)
		}
		pi := result.ProfileIndex
		actual := make([]uint64, len(pi.Fields)*2)
		for i, fl := range pi.Fields {
			actual[2*i] = uint64(fl.Documents)
			actual[2*i+1] = fl.TotalWords
		}
		if pi.Documents != 8 || !reflect.DeepEqual(expected, actual) {
			t.Fatal("independent field totals differ", actual, expected)
		}
		if _, _, err := format.Encode(format.Manifest{Lineage: "test", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking, Profiles: []format.ProfileRef{result.Ref}}); err != nil {
			t.Fatal(err)
		}
		slices.Reverse(docs)
		again, err := BuildProfile(context.Background(), language, []string{"genre", "missing"}, docs)
		if err != nil || !reflect.DeepEqual(result, again) {
			t.Fatal("profile permutation changed bytes", err)
		}
	})
}
