package search

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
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

func TestExcerptTrimsPunctuation(t *testing.T) {
	// Reviewed: the display tokens are `"Olá,"` and `(run).`; highlights
	// cover `Olá` (bytes 1–5, UTF-16 1–4) and `run` (bytes 9–12, UTF-16 8–11).
	f := &format.Fragment{URL: "/p", Text: `"Olá," (run).`, Spans: []format.Span{{Start: 0, End: 7}, {Start: 8, End: 14}}}
	x := MakeExcerpt(f, []uint32{0, 1}, 30)
	want := Excerpt{Text: `"Olá," (run).`, First: 0, Last: 2, Bytes: []Range{{1, 5}, {9, 12}}, UTF16: []Range{{1, 4}, {8, 11}}}
	if !reflect.DeepEqual(x, want) {
		t.Fatalf("got %+v", x)
	}
	if got := x.Highlights(); !reflect.DeepEqual(got, []string{"Olá", "run"}) {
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

func TestMixedEmojiHighlightKeepsToken(t *testing.T) {
	for _, text := range []string{"👍🏽ok", "ok👍🏽", "🎣ok🎣", "👨‍👩‍👧‍👦ok", "🇵🇹ok"} {
		f := &format.Fragment{URL: "/emoji", Text: text, Spans: []format.Span{{Start: 0, End: uint32(len(text))}}}
		x := MakeExcerpt(f, []uint32{0}, 30)
		if got := x.Highlights(); len(got) != 1 || got[0] != text {
			t.Errorf("%q: highlights %v", text, got)
		}
	}
}

func TestSubResultReplacesAndEscapesFragment(t *testing.T) {
	f := tokens(2)
	f.URL = "/p?q=x#old"
	f.Anchors = []format.FragmentAnchor{{ID: "part #é", Element: "h2", Text: "Part", Start: 0, End: 1}}
	got := SubResults(f, []uint32{0}, 3)
	if len(got) != 1 || got[0].URL != "/p?q=x#part%20%23%C3%A9" {
		t.Fatalf("sub-results: %+v", got)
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

// TestExcerptWindowMatchesExhaustiveSearch compares the window choice with
// the definition in TSURI-009.12: the earliest start holding the most
// distinct positions.
func TestExcerptWindowMatchesExhaustiveSearch(t *testing.T) {
	seed := uint32(1)
	next := func(n uint32) uint32 { seed = seed*1664525 + 1013904223; return (seed >> 8) % n }
	for trial := 0; trial < 2000; trial++ {
		n := 1 + next(40)
		w := 1 + int(next(12))
		var ps []uint32
		for k := next(8); k > 0; k-- {
			ps = append(ps, next(n+3)) // some positions fall outside
		}
		f := tokens(int(n))
		got := MakeExcerpt(f, ps, w)
		want := uint32(0)
		if int(n) > w {
			best := -1
			for s := uint32(0); s+uint32(w) <= n; s++ {
				seen := map[uint32]bool{}
				for _, p := range ps {
					if p >= s && p < s+uint32(w) {
						seen[p] = true
					}
				}
				if len(seen) > best {
					best, want = len(seen), s
				}
			}
		}
		if got.First != want {
			t.Fatalf("n=%d w=%d ps=%v: start %d, want %d", n, w, ps, got.First, want)
		}
	}
}

// TestMalformedFragments checks that excerpt helpers fail safe instead of
// panicking on fragments that fail validation.
func TestMalformedFragments(t *testing.T) {
	cases := map[string]*format.Fragment{
		"nil":           nil,
		"span past end": {URL: "/p", Text: "ab", Spans: []format.Span{{Start: 0, End: 9}}},
		"unordered":     {URL: "/p", Text: "ab cd", Spans: []format.Span{{Start: 3, End: 5}, {Start: 0, End: 2}}},
		"splits rune":   {URL: "/p", Text: "é", Spans: []format.Span{{Start: 0, End: 1}}},
		"empty span":    {URL: "/p", Text: "ab", Spans: []format.Span{{Start: 1, End: 1}}},
		"anchor past spans": {URL: "/p", Text: "ab", Spans: []format.Span{{Start: 0, End: 2}},
			Anchors: []format.FragmentAnchor{{ID: "h", Element: "h2", Start: 5, End: 9}}},
	}
	for name, f := range cases {
		if x := MakeExcerpt(f, []uint32{0, 5}, 3); !reflect.DeepEqual(x, Excerpt{}) {
			t.Errorf("%s: excerpt %+v", name, x)
		}
		if subs := SubResults(f, []uint32{0, 5}, 3); subs != nil {
			t.Errorf("%s: sub-results %+v", name, subs)
		}
	}
}

func TestWeightedExcerptWindows(t *testing.T) {
	f := tokens(10)
	f.Anchors = []format.FragmentAnchor{{ID: "heading", Element: "h1", Text: "Heading", Start: 0, End: 2}}
	cases := []struct {
		name  string
		ps    []uint32
		ws    []float64
		first uint32
	}{
		{"heading beats three body hits", []uint32{1, 6, 7, 8}, []float64{168, 24, 24, 24}, 0},
		{"equal weight earliest", []uint32{1, 6, 7}, []float64{48, 24, 24}, 0},
		{"duplicates use maximum not sum", []uint32{7, 1, 1, 6}, []float64{24, 30, 30, 24}, 5},
		{"fractional prefix weights", []uint32{1, 6, 7}, []float64{24 * 3.0 / 5, 12, 12}, 5},
		{"zero weights earliest", []uint32{9}, []float64{0}, 0},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := MakeWeightedExcerpt(f, c.ps, c.ws, 3)
			if got.First != c.first {
				t.Fatalf("start %d, want %d", got.First, c.first)
			}
			subs := WeightedSubResults(f, c.ps, c.ws, 3)
			if len(subs) != 1 || !reflect.DeepEqual(subs[0].Excerpt, got) {
				t.Fatalf("sub-results %+v, excerpt %+v", subs, got)
			}
		})
	}
}

func TestWeightedExcerptValidationAndOffsets(t *testing.T) {
	f := &format.Fragment{URL: "/p?q=x#old", Text: "👍🏽ok é", Spans: []format.Span{{Start: 0, End: 10}, {Start: 11, End: 13}}, Anchors: []format.FragmentAnchor{{ID: "part #é", Element: "h2", Text: "Part", Start: 0, End: 1}}}
	ps := []uint32{1, 0, 0}
	want := MakeExcerpt(f, ps, 30)
	if got := MakeWeightedExcerpt(f, ps, []float64{24, 12, 168}, 30); !reflect.DeepEqual(got, want) {
		t.Fatalf("offsets %+v, want %+v", got, want)
	}
	subs := WeightedSubResults(f, ps, []float64{24, 12, 168}, 30)
	if len(subs) != 1 || subs[0].URL != "/p?q=x#part%20%23%C3%A9" {
		t.Fatalf("anchor %+v", subs)
	}
	for _, ws := range [][]float64{{}, {1}, {-1, 1, 1}, {math.NaN(), 1, 1}, {math.Inf(1), 1, 1}} {
		if got := MakeWeightedExcerpt(f, ps, ws, 3); !reflect.DeepEqual(got, Excerpt{}) {
			t.Errorf("invalid %v: %+v", ws, got)
		}
		if got := WeightedSubResults(f, ps, ws, 3); got != nil {
			t.Errorf("invalid %v: %+v", ws, got)
		}
	}
	if got := MakeWeightedExcerpt(f, ps, nil, 30); !reflect.DeepEqual(got, want) {
		t.Fatal("nil weights changed compatibility")
	}
}

func TestWeightedExcerptExhaustive(t *testing.T) {
	seed := uint32(2)
	next := func(n uint32) uint32 { seed = seed*1664525 + 1013904223; return (seed >> 8) % n }
	for trial := 0; trial < 2000; trial++ {
		n := 1 + next(40)
		w := 1 + next(12)
		var ps []uint32
		var ws []float64
		maxWeights := map[uint32]float64{}
		for k := next(12); k > 0; k-- {
			p := next(n + 3)
			v := float64(next(200)) / 4
			ps = append(ps, p)
			ws = append(ws, v)
			maxWeights[p] = max(maxWeights[p], v)
		}
		want := uint32(0)
		best := 0.0
		if n > w {
			for start := uint32(0); start+w <= n; start++ {
				score := 0.0
				for p := start; p < start+w; p++ {
					score += maxWeights[p]
				}
				if score > best {
					best, want = score, start
				}
			}
		}
		if got := MakeWeightedExcerpt(tokens(int(n)), ps, ws, int(w)); got.First != want {
			t.Fatalf("n=%d w=%d ps=%v ws=%v: start %d, want %d", n, w, ps, ws, got.First, want)
		}
	}
}

func TestResultExcerptWeights(t *testing.T) {
	ctx := context.Background()
	extraction, err := analysis.ExtractHTML("/p", []byte(`<html lang="en"><body><h1 id="h">heron</h1><p>heron heron heron café cloud-cannon</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	out, err := index.Build([]index.Document{{ID: 1, URL: "/p", Extraction: extraction}}, index.Options{Lineage: "weighted"})
	if err != nil {
		t.Fatal(err)
	}
	fetch := &MapFetcher{Files: map[string][]byte{"head.json": out.Head}}
	for p, b := range out.Files {
		fetch.Files[p] = b
	}
	engine, err := Open(ctx, fetch)
	if err != nil {
		t.Fatal(err)
	}
	cases := []struct {
		query string
		ps    []uint32
		ws    []float64
	}{
		{"heron", []uint32{0, 1, 2, 3}, []float64{168, 24, 24, 24}},
		{"her*", []uint32{0, 1, 2, 3}, []float64{168 * 3.0 / 5, 24 * 3.0 / 5, 24 * 3.0 / 5, 24 * 3.0 / 5}},
		{"heron heron", []uint32{0, 1, 2, 3}, []float64{168, 24, 24, 24}},
		{"cafe", []uint32{4}, []float64{24}},
		{"cloud cannon", []uint32{5}, []float64{12}},
	}
	for _, c := range cases {
		t.Run(c.query, func(t *testing.T) {
			rs, err := engine.Search(ctx, c.query, "en")
			if err != nil || len(rs) != 1 {
				t.Fatalf("results %+v: %v", rs, err)
			}
			r := rs[0]
			if !reflect.DeepEqual(r.Positions, c.ps) || len(r.Weights) != len(c.ws) {
				t.Fatalf("positions %v weights %v", r.Positions, r.Weights)
			}
			for i, v := range c.ws {
				if math.Abs(r.Weights[i]-v) > 1e-12 {
					t.Fatalf("weights %v, want %v", r.Weights, c.ws)
				}
			}
			f, err := engine.Fragment(ctx, r)
			if err != nil {
				t.Fatal(err)
			}
			if got := r.Excerpt(f, 1); got.First != c.ps[0] {
				t.Fatalf("native excerpt %+v", got)
			}
		})
	}
}
