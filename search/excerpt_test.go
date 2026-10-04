package search

import (
	"fmt"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// tokens builds "t0 t1 … t(n-1)" with one span per token.
func tokens(n int) *format.Fragment {
	f := &format.Fragment{URL: "/p"}
	var words []string
	for i := 0; i < n; i++ {
		words = append(words, fmt.Sprintf("t%d", i))
		f.Spans = append(f.Spans, format.Span{Start: uint32(3 * i), End: uint32(3*i + 2)})
	}
	f.Text = strings.Join(words, " ")
	return f
}

func TestExcerptUnicodeOffsets(t *testing.T) {
	// Reviewed: "a 😀 é b"; the emoji is 4 bytes and 2 UTF-16 units, é is
	// 2 bytes and 1 unit.
	f := &format.Fragment{URL: "/u", Text: "a 😀 é b", Spans: []format.Span{{Start: 0, End: 1}, {Start: 2, End: 6}, {Start: 7, End: 9}, {Start: 10, End: 11}}}
	x := MakeExcerpt(f, []uint32{2, 1, 2}, 30)
	want := Excerpt{Text: "a 😀 é b", First: 0, Last: 4, Bytes: []Range{{2, 6}, {7, 9}}, UTF16: []Range{{2, 4}, {5, 6}}}
	if !reflect.DeepEqual(x, want) {
		t.Fatalf("got %+v", x)
	}
	if got := x.Highlights(); !reflect.DeepEqual(got, []string{"😀", "é"}) {
		t.Fatalf("highlights %q", got)
	}
}

func TestExcerptWindow(t *testing.T) {
	f := tokens(10)
	cases := []struct {
		name      string
		positions []uint32
		want      Excerpt
	}{
		// Windows [5,8) and [6,9) both hold 6 and 7; the earliest wins.
		{"densest", []uint32{1, 6, 7}, Excerpt{Text: "…t5 t6 t7…", First: 5, Last: 8, Bytes: []Range{{6, 8}, {9, 11}}, UTF16: []Range{{4, 6}, {7, 9}}}},
		{"none", nil, Excerpt{Text: "t0 t1 t2…", First: 0, Last: 3}},
		{"end", []uint32{9}, Excerpt{Text: "…t7 t8 t9", First: 7, Last: 10, Bytes: []Range{{9, 11}}, UTF16: []Range{{7, 9}}}},
		{"repeated", []uint32{6, 6}, Excerpt{Text: "…t4 t5 t6…", First: 4, Last: 7, Bytes: []Range{{9, 11}}, UTF16: []Range{{7, 9}}}},
		{"outside", []uint32{42}, Excerpt{Text: "t0 t1 t2…", First: 0, Last: 3}},
	}
	for _, c := range cases {
		if x := MakeExcerpt(f, c.positions, 3); !reflect.DeepEqual(x, c.want) {
			t.Errorf("%s: got %+v", c.name, x)
		}
	}
}

func TestSubResults(t *testing.T) {
	f := tokens(10)
	f.Anchors = []format.FragmentAnchor{
		{ID: "more", Element: "h2", Text: "More", Start: 6, End: 7},
		{ID: "x", Element: "span", Text: "x", Start: 4, End: 5},
		{ID: "intro", Element: "h2", Text: "Intro", Start: 2, End: 3},
	}
	got := SubResults(f, []uint32{7, 1, 3}, 3)
	want := []SubResult{
		{ID: "intro", Title: "Intro", URL: "/p#intro", Excerpt: Excerpt{Text: "t2 t3 t4…", First: 2, Last: 5, Bytes: []Range{{3, 5}}, UTF16: []Range{{3, 5}}}},
		{ID: "more", Title: "More", URL: "/p#more", Excerpt: Excerpt{Text: "t6 t7 t8…", First: 6, Last: 9, Bytes: []Range{{3, 5}}, UTF16: []Range{{3, 5}}}},
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("got %+v", got)
	}
	if got := SubResults(f, []uint32{0, 1}, 3); len(got) != 0 {
		t.Fatalf("positions before the first heading gave %+v", got)
	}
}
