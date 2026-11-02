package search

import (
	"context"
	"math"
	"reflect"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func displayFragment(t testing.TB, text string) *format.Fragment {
	t.Helper()
	e, err := analysis.ExtractText(text, "en", 24)
	if err != nil {
		t.Fatal(err)
	}
	f := &format.Fragment{URL: "/words", Text: e.DisplayText}
	for _, s := range e.Tokens {
		f.Spans = append(f.Spans, format.Span{Start: s.Start, End: s.End})
	}
	return f
}
func TestDataFieldDisplays(t *testing.T) {
	f := reviewedQueryFixture(t)
	out, err := f.e.Query(context.Background(), Request{Text: "red blue", Profile: "en"})
	if err != nil {
		t.Fatal(err)
	}
	r, fragment, err := f.e.Data(context.Background(), out.Results[0].Reference())
	if err != nil {
		t.Fatal(err)
	}
	fields, err := FieldDisplays(fragment, r.Locations, "en")
	if err != nil || len(fields) != 3 {
		t.Fatalf("displays%+v %v", fields, err)
	}
	for i, d := range fields {
		if d.Field != r.Locations[i].Field || len(d.Spans) != int(r.Locations[i].WordCount) {
			t.Fatal("wrong field display", d)
		}
	}
	fields[0].Spans[0].End = 0
	if fragment.Spans[0].End == 0 {
		t.Fatal("display aliases fragment")
	}
	locs := r.Reference().Locations
	locs[1].WordCount++
	if _, err = FieldDisplays(fragment, locs, "en"); err == nil {
		t.Fatal("display accepted false length")
	}
}
func TestDataExcerpts(t *testing.T) {
	f := displayFragment(t, "zero one two three four five six seven eight nine")
	for _, tc := range []struct {
		p     []uint32
		w     []float64
		first uint32
	}{
		{[]uint32{1, 6, 7, 8}, []float64{168, 24, 24, 24}, 0},
		{[]uint32{1, 6, 7}, []float64{48, 24, 24}, 0},
		{[]uint32{1, 6, 7}, []float64{24, 24, 24}, 5},
		{[]uint32{7, 1, 7}, []float64{1, 2, 100}, 5},
		{[]uint32{1, 6, 7}, []float64{0, 0, 0}, 0},
		{[]uint32{1, 6, 7}, []float64{math.MaxFloat64, math.MaxFloat64, math.MaxFloat64}, 5},
		{[]uint32{1, 6, 7}, []float64{2 * math.SmallestNonzeroFloat64, math.SmallestNonzeroFloat64, math.SmallestNonzeroFloat64}, 0},
	} {
		x := MakeWeightedExcerpt(f, tc.p, tc.w, 3)
		if x.First != tc.first || x.Last != tc.first+3 {
			t.Fatalf("weighted p%v w%v got%+v", tc.p, tc.w, x)
		}
	}
	for _, w := range [][]float64{{-1}, {math.NaN()}, {math.Inf(1)}, {}} {
		if x := MakeWeightedExcerpt(f, []uint32{1}, w, 3); x.Text != "" {
			t.Fatal("bad weights accepted", w)
		}
	}
	x := MakeExcerpt(f, []uint32{6, 7}, 3)
	if x.First != 5 || !reflect.DeepEqual(x.Highlights(), []string{"six", "seven"}) {
		t.Fatal("unit excerpt", x)
	}
	f.Anchors = []format.Anchor{{ID: "first", Element: "h2", Text: "First", Start: 0, End: 1}, {ID: "second", Element: "h3", Text: "Second", Start: 5, End: 6}}
	subs := WeightedSubResults(f, []uint32{1, 6, 7}, []float64{48, 24, 24}, 3)
	if len(subs) != 2 || subs[1].URL != "/words#second" || subs[1].Excerpt.First != 5 {
		t.Fatal("sections", subs)
	}
	unicode := displayFragment(t, "(café) 👩🏽‍💻 <tag> 界")
	x = MakeExcerpt(unicode, []uint32{0, 1, 2, 3}, 20)
	if !reflect.DeepEqual(x.Highlights(), []string{"café", "👩🏽‍💻", "tag", "界"}) || x.Bytes[1].End-x.Bytes[1].Start == x.UTF16[1].End-x.UTF16[1].Start {
		t.Fatal("unicode highlights", x)
	}
	unicode.Spans[0].End = 999
	if x = MakeExcerpt(unicode, []uint32{0}, 3); x.Text != "" || len(SubResults(unicode, []uint32{0}, 3)) != 0 {
		t.Fatal("invalid fragment accepted")
	}
}
