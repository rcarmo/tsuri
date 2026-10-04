package search

import (
	"gitea.local/rcarmo/tsuri/format"
)

// DefaultWindow is the default excerpt length in display tokens.
const DefaultWindow = 30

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

// MakeExcerpt selects a window of display tokens from f around positions.
func MakeExcerpt(f *format.Fragment, positions []uint32, window int) Excerpt {
	return Excerpt{} // not implemented
}

// SubResults returns one sub-result per heading section that holds a
// position, in document order.
func SubResults(f *format.Fragment, positions []uint32, window int) []SubResult {
	return nil // not implemented
}
