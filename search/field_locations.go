package search

func cloneFieldLocations(in []FieldLocation) []FieldLocation {
	if in == nil {
		return nil
	}
	out := make([]FieldLocation, len(in))
	for i, loc := range in {
		out[i] = loc
		out[i].Positions = append([]uint32(nil), loc.Positions...)
		out[i].Weights = append([]float64(nil), loc.Weights...)
	}
	return out
}
