package search

import "context"

// ResultReference contains the values needed to resolve a lazy result.
// It does not contain a fragment descriptor or authenticate query membership.
type ResultReference struct {
	DocID      uint32    `json:"d"`
	URL        string    `json:"u"`
	Positions  []uint32  `json:"p"`
	Weights    []float64 `json:"w"`
	Profile    string    `json:"l"`
	WordCount  uint32    `json:"n"`
	Generation string    `json:"g"`
}

// Reference returns a self-contained reference with independent slices.
func (r Result) Reference() ResultReference {
	return r.ReferenceInto(nil, nil)
}

// ReferenceInto copies into caller-owned storage, reusing capacity where possible.
// The caller must not reuse that storage while the returned reference is live.
// Empty inputs produce nil slices, as with Reference.
func (r Result) ReferenceInto(positions []uint32, weights []float64) ResultReference {
	var p []uint32
	var w []float64
	if len(r.Positions) != 0 {
		p = append(positions[:0], r.Positions...)
	}
	if len(r.Weights) != 0 {
		w = append(weights[:0], r.Weights...)
	}
	return ResultReference{DocID: r.DocID, URL: r.URL, Positions: p, Weights: w, Profile: r.profile, WordCount: r.wordCount, Generation: r.generation}
}

// ResolveReference checks ref against the current snapshot and document values.
// The returned result can be passed to Fragment; its score is not retained.
func (e *Engine) ResolveReference(ctx context.Context, ref ResultReference) (Result, error) {
	r, _, err := newDataCursor(e, dataResolve, ref, Result{}).run(ctx)
	return r, err
}
