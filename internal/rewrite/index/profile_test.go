package index

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func profileFixture(t testing.TB) []Document {
	t.Helper()
	body, err := analysis.ExtractText("alpha beta", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	body.Fields = &analysis.Fields{Meta: map[string]string{"genre": "fiction", "unused": "kept"}, Filters: map[string][]string{"tag": {"two", "one", "one"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "2"}, "label": {Type: analysis.SortString, Value: "b"}}}
	other, err := analysis.ExtractText("gamma", "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	other.Fields = &analysis.Fields{Filters: map[string][]string{"tag": {"one"}}, Sorts: map[string]analysis.SortValue{"rank": {Type: analysis.SortNumber, Value: "1"}}}
	return []Document{{ID: 7, URL: "/b", Title: "<b>Title</b>", Extraction: body}, {ID: 2, URL: "/a", Extraction: other}}
}
func profileRows(t testing.TB, result ProfileResult, c tree.Collection, root format.Root) []any {
	t.Helper()
	fetch := fetchObjects(tree.Result{Objects: result.Objects})
	if err := tree.Verify(context.Background(), fetch, c, root); err != nil {
		t.Fatal(err)
	}
	rows := []any{}
	if err := tree.Walk(context.Background(), fetch, c, root, nil, func(item tree.Item) (bool, error) {
		value, err := c.Value(item)
		if err == nil {
			rows = append(rows, value)
		}
		return true, err
	}); err != nil {
		t.Fatal(err)
	}
	return rows
}
func TestBuildProfileCollections(t *testing.T) {
	input := profileFixture(t)
	result, err := BuildProfile(context.Background(), "en", []string{"genre", "missing"}, input)
	if err != nil {
		t.Fatal(err)
	}
	p := result.Profile
	if _, _, err := format.Encode(format.Manifest{Lineage: "test", Revision: 1, Analyser: format.Analyser, Ranking: format.Ranking, Profiles: []format.Profile{p}}); err != nil {
		t.Fatal("assembled profile cannot be encoded in a manifest", err)
	}
	if p.Name != "en" || p.Documents != 2 || len(p.Fields) != 4 || len(result.Contributions) != 2 {
		t.Fatal("incomplete profile", p)
	}
	_, totals, err := tree.Totals(p.Stats)
	if err != nil || !reflect.DeepEqual(totals, []uint64{2, 3, 2, 1, 1, 1, 0, 0}) {
		t.Fatal("wrong stats aggregates", totals, err)
	}
	names := []string{"body", "title", "meta:genre", "meta:missing"}
	counts := []uint32{2, 2, 1, 0}
	words := []uint64{3, 1, 1, 0}
	for i, field := range p.Fields {
		if field.Name != names[i] || field.Documents != counts[i] || field.TotalWords != words[i] {
			t.Fatalf("wrong field %+v", field)
		}
		profileRows(t, result, tree.Collection{Role: format.RoleTerms, Context: format.Context{Analyser: format.Analyser, Profile: "en", Field: field.Name}}, field.Terms)
	}
	stats := profileRows(t, result, tree.Collection{Role: format.RoleStats, Context: format.Context{Profile: "en"}, FieldCount: 4}, p.Stats)
	wantStats := []any{format.StatRow{DocDelta: 2, Fields: []format.FieldWords{{Field: 0, Words: 1}, {Field: 1}}}, format.StatRow{DocDelta: 7, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}, {Field: 2, Words: 1}}}}
	if !reflect.DeepEqual(stats, wantStats) {
		t.Fatalf("stats %+v, want %+v", stats, wantStats)
	}
	values := profileRows(t, result, tree.Collection{Role: format.RoleValues, Context: format.Context{Profile: "en"}}, p.Values)
	if len(values) != 2 {
		t.Fatal("missing values")
	}
	fetch := fetchObjects(tree.Result{Objects: result.Objects})
	for i, value := range values {
		row := value.(format.ValueRow)
		if row.DocDelta != result.Contributions[i].DocID || row.Fragment != result.Contributions[i].Fragment {
			t.Fatal("summary/values mismatch")
		}
		raw, err := fetch(context.Background(), row.Fragment)
		if err != nil {
			t.Fatal(err)
		}
		record, err := format.DecodeRecord(raw, row.Fragment, format.Context{})
		if err != nil {
			t.Fatal(err)
		}
		fragment := record.(*format.Fragment)
		if fragment.DocID != row.DocDelta || fragment.URL != row.URL {
			t.Fatal("fragment/values mismatch")
		}
		if row.DocDelta == 7 {
			if fragment.Title != "<b>Title</b>" || fragment.Text != "alpha beta" || !reflect.DeepEqual(fragment.Meta, []format.Meta{{Key: "genre", Value: "fiction"}, {Key: "unused", Value: "kept"}}) || !reflect.DeepEqual(fragment.Filters, []format.Filter{{Field: "tag", Values: []string{"one", "two"}}}) {
				t.Fatalf("fragment lost source data: %+v", fragment)
			}
		}
	}
	if len(p.Sorts) != 2 || p.Sorts[0].Field != "label" || p.Sorts[0].Type != 1 || p.Sorts[1].Field != "rank" || p.Sorts[1].Type != 0 {
		t.Fatal("wrong sort roots", p.Sorts)
	}
	ranks := profileRows(t, result, tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: "en", Field: "rank"}, SortType: 0}, p.Sorts[1].Root)
	if !reflect.DeepEqual(ranks, []any{format.SortRow{DocDelta: 2, Value: "1"}, format.SortRow{DocDelta: 7, Value: "2"}}) {
		t.Fatal("wrong numeric sort rows", ranks)
	}
	filterRows := readFilters(t, tree.Result{Root: p.Filters, Objects: result.Objects})
	if len(filterRows) != 2 || filterRows[0].Count != 2 || filterRows[1].Count != 1 {
		t.Fatal("profile filter counts differ", filterRows)
	}
	profileRows(t, result, tree.Collection{Role: format.RoleSorts, Context: format.Context{Profile: "en", Field: "label"}, SortType: 1}, p.Sorts[0].Root)
	if !reflect.DeepEqual(input, profileFixture(t)) {
		t.Fatal("profile assembly mutated source")
	}
	for i, object := range result.Objects {
		if i > 0 && result.Objects[i-1].Descriptor.Digest >= object.Descriptor.Digest {
			t.Fatal("closure not unique and digest ordered")
		}
	}
	reordered := profileFixture(t)
	slices.Reverse(reordered)
	again, err := BuildProfile(context.Background(), "en", []string{"genre", "missing"}, reordered)
	if err != nil || !reflect.DeepEqual(result, again) {
		t.Fatal("source ordering changed profile", err)
	}
}
func TestAnalyseDocumentSummary(t *testing.T) {
	doc := profileFixture(t)[0]
	result, err := AnalyseDocument(context.Background(), "en", []string{"genre", "missing"}, doc)
	if err != nil {
		t.Fatal(err)
	}
	if len(result.Fields) != 3 || result.Fields[0].Name != "body" || result.Fields[1].Name != "title" || result.Fields[2].Name != "meta:genre" || result.Fields[1].Analysis.WordCount != 1 || result.Contribution.Fragment != result.Fragment.Descriptor || result.Contribution.DocID != 7 {
		t.Fatal("incomplete field analysis or contribution")
	}
	for i, field := range result.Fields {
		keys := map[string]bool{}
		for _, term := range field.Analysis.Terms {
			keys[term.Key] = true
		}
		got := result.Contribution.FieldKeys[i]
		if got.Field != field.Name || len(got.Keys) != len(keys) || !slices.IsSorted(got.Keys) {
			t.Fatal("invalid contribution keys")
		}
		for _, key := range got.Keys {
			if !keys[key] {
				t.Fatal("invented contribution key")
			}
		}
	}
	result.Contribution.Filters[0].Values[0] = "mutation"
	result.Fields[0].Analysis.Terms[0].Surface = "mutation"
	result.Fragment.Stored[0] ^= 1
	if !reflect.DeepEqual(doc, profileFixture(t)[0]) {
		t.Fatal("analysis output aliases input")
	}
}
func TestBuildProfileRejectsInvalidSources(t *testing.T) {
	changes := map[string]func([]Document) []Document{
		"duplicate-id": func(d []Document) []Document { d[1].ID = d[0].ID; return d }, "duplicate-url": func(d []Document) []Document { d[1].URL = d[0].URL; return d }, "url": func(d []Document) []Document { d[0].URL = "//foreign"; return d }, "title": func(d []Document) []Document { d[0].Title = string([]byte{255}); return d }, "profile": func(d []Document) []Document { d[0].Extraction.Language = "pt"; return d }, "extraction-version": func(d []Document) []Document { d[0].Extraction.Profile = "unsupported"; return d }, "position": func(d []Document) []Document { d[0].Extraction.Tokens[0].Position++; return d }, "token-text": func(d []Document) []Document { d[0].Extraction.Tokens[0].Text = "invented"; return d }, "span": func(d []Document) []Document { d[0].Extraction.Tokens[0].End = ^uint32(0); return d }, "metadata": func(d []Document) []Document { d[0].Extraction.Fields.Meta["genre"] = ""; return d }, "filter": func(d []Document) []Document { d[0].Extraction.Fields.Filters["tag"] = []string{"nul\x00"}; return d }, "sort-number": func(d []Document) []Document {
			d[0].Extraction.Fields.Sorts["rank"] = analysis.SortValue{Type: analysis.SortNumber, Value: "2.0"}
			return d
		}, "sort-kind": func(d []Document) []Document {
			d[0].Extraction.Fields.Sorts["rank"] = analysis.SortValue{Type: "other", Value: "2"}
			return d
		},
	}
	for name, change := range changes {
		t.Run(name, func(t *testing.T) {
			result, err := BuildProfile(context.Background(), "en", []string{"genre"}, change(profileFixture(t)))
			if err == nil || len(result.Objects) != 0 || result.Profile.Name != "" || len(result.Contributions) != 0 {
				t.Fatal("invalid profile returned partial output", err)
			}
		})
	}
	docs := profileFixture(t)
	docs[1].Extraction.Fields.Sorts["rank"] = analysis.SortValue{Type: analysis.SortString, Value: "one"}
	if result, err := BuildProfile(context.Background(), "en", nil, docs); !errors.Is(err, ErrSortTypeConflict) || len(result.Objects) != 0 {
		t.Fatal("sort conflict accepted", err)
	}
	for _, selection := range [][]string{{"z", "a"}, {"a", "a"}, {""}, {"nul\x00"}} {
		if _, err := BuildProfile(context.Background(), "en", selection, profileFixture(t)); err == nil {
			t.Fatal("invalid selection accepted")
		}
	}
	tooMany := make([]string, 255)
	for i := range tooMany {
		tooMany[i] = fmt.Sprintf("m%03d", i)
	}
	if _, err := BuildProfile(context.Background(), "en", tooMany, profileFixture(t)); err == nil {
		t.Fatal("field indices overflowed uint8")
	}
	if _, err := BuildProfile(context.Background(), "en", nil, nil); err == nil {
		t.Fatal("empty live profile accepted")
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if result, err := BuildProfile(ctx, "en", nil, profileFixture(t)); !errors.Is(err, context.Canceled) || len(result.Objects) != 0 {
		t.Fatal("cancelled profile returned data", err)
	}
}
