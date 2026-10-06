package search

import (
	"math"
	"slices"

	"gitea.local/rcarmo/tsuri/format"
)

func (e *Engine) validateFieldReference(ref ResultReference) error {
	bad := func() error { return &format.Error{Code: format.CodeInvalid, Msg: "invalid field reference"} }
	if len(ref.Locations) == 0 {
		return nil
	}
	if e.manifest.Schema != format.FieldManifestSchema {
		return bad()
	}
	lang, ok := e.manifest.Language(ref.Profile)
	if !ok {
		return bad()
	}
	body := false
	for i, loc := range ref.Locations {
		if i > 0 && ref.Locations[i-1].Field >= loc.Field {
			return bad()
		}
		known := false
		for _, field := range lang.Fields {
			if field.Name == loc.Field {
				known = true
				break
			}
		}
		if !known {
			return bad()
		}
		if len(loc.Positions) == 0 || len(loc.Positions) != len(loc.Weights) {
			return bad()
		}
		for j, p := range loc.Positions {
			if p >= loc.WordCount || (j > 0 && loc.Positions[j-1] >= p) || math.IsNaN(loc.Weights[j]) || math.IsInf(loc.Weights[j], 0) || loc.Weights[j] < 0 {
				return bad()
			}
		}
		if loc.Field == "body" {
			body = true
			if loc.WordCount != ref.WordCount || !slices.Equal(loc.Positions, ref.Positions) || !slices.Equal(loc.Weights, ref.Weights) {
				return bad()
			}
		}
	}
	if !body && (len(ref.Positions) != 0 || len(ref.Weights) != 0 || ref.WordCount != 0) {
		return bad()
	}
	return nil
}
