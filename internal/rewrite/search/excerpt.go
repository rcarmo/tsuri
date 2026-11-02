package search

import (
	"math"
	"net/url"
	"sort"
	"strings"
	"unicode"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

// DefaultWindow is the default excerpt length in display tokens.
const DefaultWindow = 30

const ellipsis = "…"

// Range is a half-open range [Start, End).
type Range struct {
	Start int `json:"start"`
	End   int `json:"end"`
}

// Excerpt is plain text with highlight ranges (TSURI-009.12 to .14).
type Excerpt struct {
	Text string `json:"text"`
	// First and Last are the first and the one-past-last display tokens.
	First uint32 `json:"first"`
	Last  uint32 `json:"last"`
	// Bytes are UTF-8 byte ranges and UTF16 the same ranges in UTF-16
	// code units, both into Text.
	Bytes []Range `json:"bytes"`
	UTF16 []Range `json:"utf16"`
}

// Highlights returns the highlighted substrings in order.
func (x Excerpt) Highlights() []string {
	out := make([]string, len(x.Bytes))
	for i, r := range x.Bytes {
		out[i] = x.Text[r.Start:r.End]
	}
	return out
}

// SubResult is a heading section holding matches (TSURI-009.15).
type SubResult struct {
	ID      string  `json:"id"`
	Title   string  `json:"title"`
	URL     string  `json:"url"`
	Excerpt Excerpt `json:"excerpt"`
}

func distinctIn(positions []uint32, lo, hi uint32) []uint32 {
	var out []uint32
	for _, p := range positions {
		if p >= lo && p < hi && (len(out) == 0 || out[len(out)-1] != p) {
			out = append(out, p)
		}
	}
	return out
}

// MakeExcerpt selects a window of display tokens from f around positions.
// A fragment that fails validation gives an empty excerpt.
func MakeExcerpt(f *format.Fragment, positions []uint32, window int) Excerpt {
	return MakeWeightedExcerpt(f, positions, nil, window)
}

// MakeWeightedExcerpt selects the earliest window with the greatest sum of
// weights. Weights align with positions; duplicates use their maximum. Nil
// weights give unit weights. Sums compare the represented finite float64 values
// exactly, without rounding or a cumulative cap. Invalid weights or fragments
// give an empty excerpt.
func MakeWeightedExcerpt(f *format.Fragment, positions []uint32, weights []float64, window int) Excerpt {
	if f == nil || format.CheckRecord(f) != nil || !validWeights(positions, weights) {
		return Excerpt{}
	}
	return excerptIn(f, positions, weights, window, 0, uint32(len(f.Spans)))
}

// Excerpt selects a weighted excerpt for a native search result.
func (r Result) Excerpt(f *format.Fragment, window int) Excerpt {
	return MakeWeightedExcerpt(f, r.Positions, r.Weights, window)
}

func validWeights(positions []uint32, weights []float64) bool {
	if weights == nil {
		return true
	}
	if len(weights) != len(positions) {
		return false
	}
	for _, w := range weights {
		if w < 0 || math.IsNaN(w) || math.IsInf(w, 0) {
			return false
		}
	}
	return true
}

func excerptIn(f *format.Fragment, positions []uint32, weights []float64, window int, lo, hi uint32) Excerpt {
	if window <= 0 {
		window = DefaultWindow
	}
	sorted := append([]uint32(nil), positions...)
	sort.Slice(sorted, func(i, j int) bool { return sorted[i] < sorted[j] })
	ps := distinctIn(sorted, lo, hi)
	byPosition := make(map[uint32]float64, len(ps))
	for i, p := range positions {
		if p < lo || p >= hi {
			continue
		}
		weight := 1.0
		if weights != nil {
			weight = weights[i]
		}
		byPosition[p] = max(byPosition[p], weight)
	}
	n := hi - lo
	w := n
	if uint64(window) < uint64(n) {
		w = uint32(window)
	}
	start := lo
	if n > w && len(ps) > 0 {
		// Entry starts are monotone. Between them the sum cannot increase.
		// Include lo so an all-zero window keeps the earliest start.
		var current, best excerptSum
		left, right := 0, 0
		evaluate := func(s uint32) {
			// Add before removing: a disjoint jump must not subtract a
			// position that has never been added.
			for right < len(ps) && ps[right] < s+w {
				current.add(byPosition[ps[right]])
				right++
			}
			for left < right && ps[left] < s {
				current.remove(byPosition[ps[left]])
				left++
			}
			if current.compare(&best) > 0 {
				best, start = current, s
			}
		}
		evaluate(lo)
		for _, p := range ps {
			// Widen p+1 to avoid uint32 overflow at the upper bound.
			s := uint64(lo)
			if uint64(p)+1 > uint64(w) {
				s = max(s, uint64(p)+1-uint64(w))
			}
			evaluate(uint32(min(s, uint64(hi-w))))
		}
	}
	end := min(start+w, hi)
	x := Excerpt{First: start, Last: end}
	if start >= end {
		return x
	}
	from, to := f.Spans[start].Start, f.Spans[end-1].End
	var b strings.Builder
	if start > lo {
		b.WriteString(ellipsis)
	}
	base := b.Len()
	b.WriteString(f.Text[from:to])
	for _, p := range distinctIn(ps, start, end) {
		lo, hi := trimmed(f.Text, f.Spans[p])
		x.Bytes = append(x.Bytes, Range{base + int(lo-from), base + int(hi-from)})
	}
	if end < hi {
		b.WriteString(ellipsis)
	}
	x.Text = b.String()
	for _, r := range x.Bytes {
		x.UTF16 = append(x.UTF16, Range{utf16Len(x.Text[:r.Start]), utf16Len(x.Text[:r.End])})
	}
	return x
}

func wordRune(r rune) bool {
	return unicode.IsLetter(r) || unicode.IsNumber(r) || unicode.Is(unicode.M, r)
}

// trimmed returns the span without leading and trailing characters that
// are not letters, numbers or marks. Keep tokens containing emoji symbols
// whole: a position-only match cannot identify which grapheme matched.
func trimmed(text string, sp format.Span) (uint32, uint32) {
	t := text[sp.Start:sp.End]
	if strings.IndexFunc(t, func(r rune) bool { return unicode.Is(unicode.So, r) || (r >= 0x1F1E6 && r <= 0x1F1FF) }) >= 0 {
		return sp.Start, sp.End
	}
	lo := strings.IndexFunc(t, wordRune)
	if lo < 0 {
		return sp.Start, sp.End
	}
	hi := strings.LastIndexFunc(t, wordRune)
	_, size := utf8.DecodeRuneInString(t[hi:])
	return sp.Start + uint32(lo), sp.Start + uint32(hi+size)
}

func utf16Len(s string) int {
	n := 0
	for _, r := range s {
		if r >= 0x10000 {
			n += 2
		} else {
			n++
		}
	}
	return n
}

func isHeading(element string) bool {
	return len(element) == 2 && element[0] == 'h' && element[1] >= '1' && element[1] <= '6'
}

// SubResults returns one sub-result per heading section that holds a
// position, in document order.
func SubResults(f *format.Fragment, positions []uint32, window int) []SubResult {
	return WeightedSubResults(f, positions, nil, window)
}

// WeightedSubResults selects weighted excerpts within matched heading sections.
// Invalid weights or fragments give no sub-results.
func WeightedSubResults(f *format.Fragment, positions []uint32, weights []float64, window int) []SubResult {
	if f == nil || format.CheckRecord(f) != nil || !validWeights(positions, weights) {
		return nil
	}
	var heads []format.Anchor
	for _, a := range f.Anchors {
		if isHeading(a.Element) {
			heads = append(heads, a)
		}
	}
	sort.SliceStable(heads, func(i, j int) bool { return heads[i].Start < heads[j].Start })
	var out []SubResult
	for i, a := range heads {
		end := uint32(len(f.Spans))
		if i+1 < len(heads) {
			end = heads[i+1].Start
		}
		if end <= a.Start || len(distinctIn(sortedCopy(positions), a.Start, end)) == 0 {
			continue
		}
		u, err := url.Parse(f.URL)
		if err != nil {
			return nil
		}
		u.Fragment, u.RawFragment = a.ID, ""
		out = append(out, SubResult{ID: a.ID, Title: a.Text, URL: u.String(), Excerpt: excerptIn(f, positions, weights, window, a.Start, end)})
	}
	return out
}

func sortedCopy(ps []uint32) []uint32 {
	out := append([]uint32(nil), ps...)
	sort.Slice(out, func(i, j int) bool { return out[i] < out[j] })
	return out
}
