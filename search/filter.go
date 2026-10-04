package search

import "context"

// Filter selects documents by one filter field (TSURI-009.18).
type Filter struct {
	Field string
	Any   []string
	All   []string
	None  []string
}

// Sort orders results by a sort field (TSURI-009.21).
type Sort struct {
	Field      string
	Descending bool
}

// Request is a query with optional filters, sort and facets.
type Request struct {
	Text    string
	Profile string
	Filters []Filter
	Sort    *Sort
	Facets  bool
}

// Response holds a request's results and, when requested, facet counts.
type Response struct {
	Results []Result
	Facets  map[string]map[string]int
}

// Query runs a request. Not implemented: filters, sort and facets are
// ignored.
func (e *Engine) Query(ctx context.Context, r Request) (Response, error) {
	rs, err := e.Search(ctx, r.Text, r.Profile)
	return Response{Results: rs}, err
}

// FilterValues gives each filter field and value of a profile with its
// count over all live documents. Not implemented.
func (e *Engine) FilterValues(ctx context.Context, profile string) (map[string]map[string]int, error) {
	return map[string]map[string]int{}, nil
}
