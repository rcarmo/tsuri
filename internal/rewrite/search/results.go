package search

import "gitea.local/rcarmo/tsuri/internal/rewrite/format"

// FieldLocation keeps positions in one field's display-token coordinates.
type FieldLocation struct {
	Field     string    `json:"field"`
	WordCount uint32    `json:"wordCount"`
	Positions []uint32  `json:"positions"`
	Weights   []float64 `json:"weights"`
}

// Result is a compact match. URLs and display data are resolved separately.
type Result struct {
	DocID      uint32
	URL        string
	Score      float64
	Positions  []uint32
	Weights    []float64
	Locations  []FieldLocation
	profile    string
	generation format.Digest
}

// ResultReference binds retrieval coordinates to a snapshot, without
// authenticating query membership or embedding a fragment descriptor.
type ResultReference struct {
	DocID      uint32          `json:"d"`
	Profile    string          `json:"l"`
	Generation string          `json:"g"`
	WordCount  uint32          `json:"n"`
	Positions  []uint32        `json:"p"`
	Weights    []float64       `json:"w"`
	Locations  []FieldLocation `json:"f"`
}

func ownedSlice[T any](input []T) []T {
	if len(input) == 0 {
		return nil
	}
	out := make([]T, len(input))
	copy(out, input)
	return out
}

// BorrowedReference lends retrieval coordinates for immediate read-only
// serialisation. The caller must not mutate or retain them beyond the result's
// ownership scope. Reference returns an independent copy for other uses.
func (r Result) BorrowedReference() ResultReference {
	ref := ResultReference{DocID: r.DocID, Profile: r.profile, Generation: string(r.generation), Positions: r.Positions, Weights: r.Weights, Locations: r.Locations}
	for _, loc := range r.Locations {
		if loc.Field == "body" {
			ref.WordCount = loc.WordCount
			break
		}
	}
	return ref
}

// Reference returns independently owned, capacity-limited retrieval locations.
func (r Result) Reference() ResultReference {
	reference := ResultReference{DocID: r.DocID, Profile: r.profile, Generation: string(r.generation), Positions: ownedSlice(r.Positions), Weights: ownedSlice(r.Weights)}
	if len(r.Locations) > 0 {
		reference.Locations = make([]FieldLocation, len(r.Locations))
		for i, loc := range r.Locations {
			reference.Locations[i] = FieldLocation{Field: loc.Field, WordCount: loc.WordCount, Positions: ownedSlice(loc.Positions), Weights: ownedSlice(loc.Weights)}
			if loc.Field == "body" {
				reference.WordCount = loc.WordCount
			}
		}
	}
	return reference
}
