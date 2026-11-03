package querydriver

import (
	"fmt"
	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
)

func checkDerivedFields(fields []index.FieldAnalysis) error {
	if len(fields) != 3 {
		return fmt.Errorf("A-SC029-005 field count %d; want 3", len(fields))
	}
	for i, name := range []string{"body", "title", "meta:description"} {
		f := fields[i]
		if f.Name != name || f.Analysis.Version != analysis.AnalyserVersion || f.Analysis.Profile != "en" || f.Analysis.WordCount != 2 {
			return fmt.Errorf("A-SC029-005 field %+v", f)
		}
		position, weight := uint32(0), uint8(24)
		if name == "title" {
			position, weight = 1, 48
		}
		found := false
		for _, term := range f.Analysis.Terms {
			if term.Surface == "heron" {
				if term.Key != "heron" || term.Position != position || term.Weight != weight || term.Kind != analysis.KindWord || term.Origin != "body" {
					return fmt.Errorf("A-SC029-005 local occurrence %+v", term)
				}
				found = true
			}
		}
		if !found {
			return fmt.Errorf("A-SC029-005 missing heron in %s", name)
		}
	}
	return nil
}
