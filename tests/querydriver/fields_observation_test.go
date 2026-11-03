package querydriver

import (
	"slices"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
)

func derivedFieldFixture() []index.FieldAnalysis {
	fields := []index.FieldAnalysis{}
	for _, name := range []string{"body", "title", "meta:description"} {
		position, weight := uint32(0), uint8(24)
		if name == "title" {
			position, weight = 1, 48
		}
		fields = append(fields, index.FieldAnalysis{Name: name, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 2, Terms: []analysis.Term{{Key: "heron", Surface: "heron", Position: position, Weight: weight, Origin: "body", Kind: analysis.KindWord}}}})
	}
	return fields
}

func TestFieldReviewedMismatches(t *testing.T) {
	for _, mode := range []string{"missing-field", "wrong-name", "wrong-profile", "wrong-length", "wrong-position", "wrong-weight", "missing-heron", "unselected-field", "duplicate-field"} {
		t.Run(mode, func(t *testing.T) {
			fields := derivedFieldFixture()
			if err := checkDerivedFields(fields); err != nil {
				t.Fatal("valid:", err)
			}
			switch mode {
			case "missing-field":
				fields = fields[:2]
			case "wrong-name":
				fields[2].Name = "meta:secret"
			case "wrong-profile":
				fields[0].Analysis.Profile = "pt"
			case "wrong-length":
				fields[0].Analysis.WordCount = 3
			case "wrong-position":
				fields[1].Analysis.Terms[0].Position = 0
			case "wrong-weight":
				fields[1].Analysis.Terms[0].Weight = 24
			case "missing-heron":
				fields[0].Analysis.Terms = nil
			case "unselected-field":
				fields = append(fields, index.FieldAnalysis{Name: "meta:absent"})
			case "duplicate-field":
				fields[2] = fields[1]
				fields[2].Analysis.Terms = slices.Clone(fields[1].Analysis.Terms)
			}
			if err := checkDerivedFields(fields); err == nil || !strings.Contains(err.Error(), "A-SC029-005") {
				t.Fatalf("mismatch accepted or unnamed: %v", err)
			}
		})
	}
}

func TestFieldPostingsLocalIdentity(t *testing.T) {
	if err := (&plainFieldWorld{}).fieldPostings(); err != nil {
		t.Fatal(err)
	}
}
func TestFieldPostingsInvalid(t *testing.T) {
	if err := (&plainFieldWorld{}).invalidFields(); err != nil {
		t.Fatal(err)
	}
}

func TestFieldFixtureContracts(t *testing.T) {
	w := &plainFieldWorld{}
	for _, step := range []func() error{w.fixtures, w.analyse, w.local, w.boundaries, w.fieldPostings, w.invalidFields, w.derive, w.derivedLocal, w.absent, w.invalidSelections, w.manifest, w.reader, w.emission} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
}
