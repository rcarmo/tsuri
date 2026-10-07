// Package browsercore shares browser wire conversion between WASM adapters.
package browsercore

import (
	"encoding/json"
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
		return &format.Error{Code: format.CodeSize, Msg: message}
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
	Profile string          `json:"profile"`
	Filters []search.Filter `json:"filters"`
	Sort    *search.Sort    `json:"sort"`
	Facets  bool            `json:"facets"`
	Page    *search.Page    `json:"page"`
}

// ParseRequest accepts the existing optional JSON options string.
func ParseRequest(text, opts string) (search.Request, error) {
	var o searchOptions
	if opts != "" {
		if err := json.Unmarshal([]byte(opts), &o); err != nil {
			return search.Request{}, &format.Error{Code: format.CodeInvalid, Msg: "search options: " + err.Error()}
		}
	}
	return search.Request{Text: text, Profile: o.Profile, Filters: o.Filters, Sort: o.Sort, Facets: o.Facets, Page: o.Page}, nil
}

func ParseReference(text string) (search.ResultReference, error) {
	var ref search.ResultReference
	if err := json.Unmarshal([]byte(text), &ref); err != nil {
		return search.ResultReference{}, &format.Error{Code: format.CodeInvalid, Msg: "result reference: " + err.Error()}
	}
	return ref, nil
}

func AnalyseDocument(text string) (any, error) {
	var e analysis.Extraction
	if err := json.Unmarshal([]byte(text), &e); err != nil {
		return nil, &format.Error{Code: format.CodeInvalid, Msg: "extraction: " + err.Error()}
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

// Query copies references into two backing arrays. Each hit has a capacity-limited
// view so appending to one reference cannot overwrite the next. Facets are borrowed
// until the caller serialises them. Overflow falls back to per-result copies.
func Query(resp search.Response) QueryResponse {
	return queryWire(resp, false)
}

// queryBorrowed is valid only until the host output is released. The reactor
// serialises it synchronously while that output still owns the result slices.
func queryBorrowed(resp search.Response) QueryResponse {
	return queryWire(resp, true)
}

func queryWire(resp search.Response, borrow bool) QueryResponse {
	hits := make([]Hit, len(resp.Results))
	np, nw, fits := referenceSizes(resp.Results)
	var positions []uint32
	var weights []float64
	if fits && !borrow {
		positions = make([]uint32, np)
		weights = make([]float64, nw)
	}
	pi, wi := 0, 0
	for i, r := range resp.Results {
		var ref search.ResultReference
		if borrow {
			ref = r.BorrowedReference()
		} else if fits {
			pe, we := pi+len(r.Positions), wi+len(r.Weights)
			ref = r.ReferenceInto(positions[pi:pe:pe], weights[wi:we:we])
			pi, wi = pe, we
		} else {
			ref = r.Reference()
		}
		hits[i] = Hit{DocID: r.DocID, URL: r.URL, Score: r.Score, Ref: ref}
	}
	facets := resp.Facets
	if facets == nil {
		facets = map[string]map[string]int{}
	}
	return QueryResponse{Total: resp.Total, Results: hits, Facets: facets}
}

func referenceSizes(results []search.Result) (np, nw int, fits bool) {
	maxInt := int(^uint(0) >> 1)
	for _, r := range results {
		// Bound bytes as well as element counts before make, including wasm32.
		if len(r.Positions) > maxInt/4-np || len(r.Weights) > maxInt/8-nw {
			return 0, 0, false
		}
		np += len(r.Positions)
		nw += len(r.Weights)
	}
	return np, nw, true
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
		for _, loc := range r.Locations {
			x := search.MakeWeightedExcerpt(displays[loc.Field], loc.Positions, loc.Weights, ExcerptWindow)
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
