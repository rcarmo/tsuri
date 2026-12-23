// Package browsercore shares browser wire conversion between WASM adapters.
package browsercore

import (
	"errors"
	"fmt"
	"io/fs"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
)

// ExcerptWindow matches the CLI's excerpt window in words.
const ExcerptWindow = 30

// FetchFailure preserves a host error code through search error wrapping.
type FetchFailure struct{ Code, Message string }

func (e *FetchFailure) Error() string     { return e.Code + ": " + e.Message }
func (e *FetchFailure) ErrorCode() string { return e.Code }

// FetchError preserves the asyncify fetcher's error translation and precedence.
func FetchError(code, message string) error {
	if code == "not_found" {
		return fmt.Errorf("%s: %w", message, fs.ErrNotExist)
	}
	if code == string(format.CodeSize) {
		return &format.Error{Code: format.CodeSize, Message: message}
	}
	return &FetchFailure{Code: code, Message: message}
}

// ErrorCode selects the outer search code before format and host error codes.
func ErrorCode(err error) string {
	var se *search.Error
	var fe *format.Error
	var host interface{ ErrorCode() string }
	switch {
	case errors.As(err, &se) && se.Code != "":
		return string(se.Code)
	case errors.As(err, &fe):
		return string(fe.Code)
	case errors.As(err, &host):
		return host.ErrorCode()
	case errors.Is(err, fs.ErrNotExist):
		return "not_found"
	}
	return "failed"
}

type searchOptions struct {
	Profile  string          `json:"profile"`
	Profiles []string        `json:"profiles"`
	Prefix   string          `json:"prefix"`
	Filters  []search.Filter `json:"filters"`
	Sort     *search.Sort    `json:"sort"`
	Facets   bool            `json:"facets"`
	Page     *search.Page    `json:"page"`
}

// ParseRequest accepts the existing optional JSON options string.
func ParseRequest(text, opts string) (search.Request, error) {
	var o searchOptions
	if opts != "" {
		var err error
		if o, err = parseSearchOptions([]byte(opts)); err != nil {
			return search.Request{}, &format.Error{Code: format.CodeInvalid, Message: "search options: " + err.Error()}
		}
	}
	return search.Request{Text: text, Profile: o.Profile, Profiles: o.Profiles, Prefix: search.PrefixMode(o.Prefix), Filters: o.Filters, Sort: o.Sort, Facets: o.Facets, Page: o.Page}, nil
}

func ParseReference(text string) (search.ResultReference, error) {
	ref, err := parseResultReference([]byte(text))
	if err != nil {
		return search.ResultReference{}, &format.Error{Code: format.CodeInvalid, Message: "result reference: " + err.Error()}
	}
	return ref, nil
}

func AnalyseDocument(text string) (any, error) {
	e, err := parseExtraction([]byte(text))
	if err != nil {
		return nil, &format.Error{Code: format.CodeInvalid, Message: "extraction: " + err.Error()}
	}
	return analysis.AnalyseDocument(e), nil
}

type Hit struct {
	DocID uint32                 `json:"doc"`
	URL   string                 `json:"url,omitempty"`
	Score float64                `json:"score"`
	Ref   search.ResultReference `json:"ref"`
}

type SubHit struct {
	ID         string         `json:"id"`
	Title      string         `json:"title"`
	URL        string         `json:"url"`
	Excerpt    string         `json:"excerpt"`
	Highlights []search.Range `json:"highlights"`
}

type FieldData struct {
	Field      string         `json:"field"`
	Excerpt    string         `json:"excerpt"`
	Highlights []search.Range `json:"highlights"`
}

type ResultData struct {
	Fields     []FieldData    `json:"fields,omitempty"`
	URL        string         `json:"url"`
	Title      string         `json:"title"`
	Excerpt    string         `json:"excerpt"`
	Highlights []search.Range `json:"highlights"`
	SubResults []SubHit       `json:"subResults"`
}

type QueryResponse struct {
	Total   int                       `json:"total"`
	Results []Hit                     `json:"results"`
	Facets  map[string]map[string]int `json:"facets"`
}

// Query returns independent result references and facet maps for serialisation.
func Query(resp search.Response) QueryResponse { return queryWire(resp, false) }

// queryBorrowed lends result arrays only until immediate synchronous encoding.
func queryBorrowed(resp search.Response) QueryResponse { return queryWire(resp, true) }

func queryWire(resp search.Response, borrow bool) QueryResponse {
	hits := make([]Hit, len(resp.Results))
	var positions []uint32
	var weights []float64
	var locations []search.FieldLocation
	if !borrow {
		var np, nw, nl int
		for _, r := range resp.Results {
			np += len(r.Positions)
			nw += len(r.Weights)
			nl += len(r.Locations)
			for _, loc := range r.Locations {
				np += len(loc.Positions)
				nw += len(loc.Weights)
			}
		}
		positions, weights, locations = make([]uint32, np), make([]float64, nw), make([]search.FieldLocation, nl)
	}
	copyPositions := func(src []uint32) []uint32 {
		if src == nil {
			return nil
		}
		n := len(src)
		dst := positions[:n:n]
		copy(dst, src)
		positions = positions[n:]
		return dst
	}
	copyWeights := func(src []float64) []float64 {
		if src == nil {
			return nil
		}
		n := len(src)
		dst := weights[:n:n]
		copy(dst, src)
		weights = weights[n:]
		return dst
	}
	for i, r := range resp.Results {
		ref := r.BorrowedReference()
		if !borrow {
			ref.Positions, ref.Weights = copyPositions(ref.Positions), copyWeights(ref.Weights)
			if ref.Locations != nil {
				n := len(ref.Locations)
				dst := locations[:n:n]
				copy(dst, ref.Locations)
				locations = locations[n:]
				ref.Locations = dst
				for j := range dst {
					dst[j].Positions, dst[j].Weights = copyPositions(dst[j].Positions), copyWeights(dst[j].Weights)
				}
			}
		}
		hits[i] = Hit{DocID: r.DocID, URL: r.URL, Score: r.Score, Ref: ref}
	}
	if borrow {
		facets := resp.Facets
		if facets == nil {
			facets = map[string]map[string]int{}
		}
		return QueryResponse{Total: resp.Total, Results: hits, Facets: facets}
	}
	facets := make(map[string]map[string]int, len(resp.Facets))
	for field, counts := range resp.Facets {
		owned := make(map[string]int, len(counts))
		for value, count := range counts {
			owned[value] = count
		}
		facets[field] = owned
	}
	return QueryResponse{Total: resp.Total, Results: hits, Facets: facets}
}

func Data(r search.Result, f *format.Fragment) (ResultData, error) {
	x := r.Excerpt(f, ExcerptWindow)
	d := ResultData{URL: r.URL, Title: f.Title, Excerpt: x.Text, Highlights: nonNil(x.UTF16), SubResults: []SubHit{}}
	for _, s := range search.WeightedSubResults(f, r.Positions, r.Weights, ExcerptWindow) {
		d.SubResults = append(d.SubResults, SubHit{ID: s.ID, Title: s.Title, URL: s.URL, Excerpt: s.Excerpt.Text, Highlights: nonNil(s.Excerpt.UTF16)})
	}
	if len(r.Locations) != 0 {
		displays, err := search.FieldDisplays(f, r.Locations, r.BorrowedReference().Profile)
		if err != nil {
			return ResultData{}, err
		}
		for i, loc := range r.Locations {
			display := displays[i]
			x := search.MakeWeightedExcerpt(&format.Fragment{DocID: f.DocID, URL: f.URL, Title: f.Title, Text: display.Text, Spans: display.Spans}, loc.Positions, loc.Weights, ExcerptWindow)
			d.Fields = append(d.Fields, FieldData{Field: loc.Field, Excerpt: x.Text, Highlights: nonNil(x.UTF16)})
		}
		for _, meta := range f.Meta {
			if meta.Key == "title" && meta.Value != "" {
				d.Title = meta.Value
				break
			}
		}
	}
	return d, nil
}

func nonNil(r []search.Range) []search.Range {
	if r == nil {
		return []search.Range{}
	}
	return r
}
