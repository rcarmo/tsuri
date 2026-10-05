package search

import (
	"fmt"
	"math"
	"math/big"
	"math/rand"
	"reflect"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

// Build spans from byte offsets; the existing tokens helper assumes short labels.
func numericExcerptFragment(n int) *format.Fragment {
	f := &format.Fragment{URL: "/numeric"}
	var text strings.Builder
	for i := 0; i < n; i++ {
		if i > 0 {
			text.WriteByte(' ')
		}
		start := uint32(text.Len())
		fmt.Fprintf(&text, "t%d", i)
		f.Spans = append(f.Spans, format.Span{Start: start, End: uint32(text.Len())})
	}
	f.Text = text.String()
	return f
}

func TestWeightedExcerptNumericRegressions(t *testing.T) {
	// Force the prefix factor to be represented as float64 before multiplying,
	// as in production, rather than rounding the constant product just once.
	factor := float64(3) / 5
	fraction := float64(24) * factor
	for _, tc := range []struct {
		name   string
		n      int
		window int
		ps     []uint32
		ws     []float64
		first  uint32
		hits   []string
	}{
		{"production fractional tie", 190, 30, []uint32{1, 40, 80, 120, 160},
			[]float64{fraction, fraction, fraction, fraction, fraction}, 0, []string{"t1"}},
		{"finite hints overflowing prefix", 6, 2, []uint32{0, 3, 4},
			[]float64{math.MaxFloat64, math.MaxFloat64, math.MaxFloat64}, 3, []string{"t3", "t4"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			f := numericExcerptFragment(tc.n)
			if err := f.Validate(); err != nil {
				t.Fatal(err)
			}
			f.Anchors = []format.FragmentAnchor{{ID: "numeric", Element: "h2", Text: "Numeric", Start: 0, End: 1}}
			check := func(label string, x Excerpt) {
				t.Helper()
				if x.First != tc.first || x.Last != tc.first+uint32(tc.window) {
					t.Errorf("%s: window [%d,%d), want [%d,%d)", label, x.First, x.Last, tc.first, tc.first+uint32(tc.window))
				}
				if got := x.Highlights(); !reflect.DeepEqual(got, tc.hits) {
					t.Errorf("%s: highlights %v, want %v", label, got, tc.hits)
				}
			}
			check("weighted", MakeWeightedExcerpt(f, tc.ps, tc.ws, tc.window))
			check("result", (Result{Positions: tc.ps, Weights: tc.ws}).Excerpt(f, tc.window))
			subs := WeightedSubResults(f, tc.ps, tc.ws, tc.window)
			if len(subs) != 1 {
				t.Fatalf("sub-results %v, want one", subs)
			}
			check("section", subs[0].Excerpt)
		})
	}
}

// Exhaust all legal starts independently of the selector's p+1-window
// candidates. SetFloat64 preserves each represented input exactly; neither
// float64 accumulation nor an epsilon decides score comparisons or ties.
// Inputs here are distinct in-range positions; duplicate MAX has separate tests.
func numericExactWindowStart(ps []uint32, ws []float64, n, window uint32) uint32 {
	values := make([]*big.Rat, len(ws))
	for i, w := range ws {
		values[i] = new(big.Rat).SetFloat64(w)
	}
	best := new(big.Rat)
	want := uint32(0)
	for start := uint32(0); start+window <= n; start++ {
		score := new(big.Rat)
		for i, p := range ps {
			if p >= start && p < start+window {
				score.Add(score, values[i])
			}
		}
		if score.Cmp(best) > 0 {
			best.Set(score)
			want = start
		}
	}
	return want
}

func TestWeightedExcerptNumericExactOracle(t *testing.T) {
	const n, window = 64, 7
	f := numericExcerptFragment(n)
	if err := f.Validate(); err != nil {
		t.Fatal(err)
	}
	rng := rand.New(rand.NewSource(0x24_03_05))
	for trial := 0; trial < 100; trial++ {
		count := 8 + rng.Intn(9)
		perm := rng.Perm(n)
		ps := make([]uint32, count)
		ws := make([]float64, count)
		for i := range ps {
			ps[i] = uint32(perm[i])
			// Each trial samples one magnitude family or mixes all families.
			family := trial % 5
			if family == 4 {
				family = rng.Intn(4)
			}
			mantissa := rng.Uint64() & ((uint64(1) << 52) - 1)
			switch family {
			case 0: // Ordinary finite values with varied mantissas.
				ws[i] = math.Float64frombits(uint64(1018+rng.Intn(12))<<52 | mantissa)
			case 1: // Tiny normal values.
				ws[i] = math.Float64frombits(uint64(1+rng.Intn(32))<<52 | mantissa)
			case 2: // Huge finite values, including overflowing window sums.
				ws[i] = math.Float64frombits(uint64(2014+rng.Intn(33))<<52 | mantissa)
			case 3: // Strictly positive subnormal values.
				ws[i] = math.Float64frombits(1 + rng.Uint64()%((uint64(1)<<52)-1))
			}
			if ws[i] <= 0 || math.IsInf(ws[i], 0) || math.IsNaN(ws[i]) {
				t.Fatalf("invalid generated weight %g", ws[i])
			}
		}
		want := numericExactWindowStart(ps, ws, n, window)
		t.Run(fmt.Sprintf("trial-%03d", trial), func(t *testing.T) {
			got := MakeWeightedExcerpt(f, ps, ws, window)
			if got.First != want || got.Last != want+window {
				t.Fatalf("ps=%v ws=%v: window [%d,%d), want [%d,%d)", ps, ws, got.First, got.Last, want, want+window)
			}
		})
	}
}

var numericWeightedWindowSink Excerpt

func BenchmarkWeightedWindowCost(b *testing.B) {
	const count = 1000
	f := numericExcerptFragment(count * 4)
	ps := make([]uint32, count)
	ws := make([]float64, count)
	factor := float64(3) / 5
	for i := range ps {
		ps[i] = uint32(i * 4)
		ws[i] = float64(24) * factor
	}
	b.ReportAllocs()
	// There is no standalone bestWindow helper in the current implementation.
	// Time the internal selection/rendering path without fragment validation;
	// corpus construction and weight generation stay outside the measured loop.
	for b.Loop() {
		numericWeightedWindowSink = excerptIn(f, ps, ws, DefaultWindow, 0, uint32(len(f.Spans)))
	}
}
