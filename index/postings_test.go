package index

import (
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

func analysed(t *testing.T, id uint32, html string) Analysed {
	t.Helper()
	e, err := analysis.ExtractHTML("k", []byte(html))
	if err != nil {
		t.Fatal(err)
	}
	return Analysed{ID: id, Analysis: analysis.AnalyseDocument(e)}
}

// Compound parts that share a key and position keep their surfaces through
// the codec and count as one distinct occurrence.
func TestSharedPositionRoundTrip(t *testing.T) {
	d := analysed(t, 4, `<html lang="en"><body><p>runsRunning</p></body></html>`)
	terms, err := Postings([]Analysed{d})
	if err != nil {
		t.Fatal(err)
	}
	stored, desc, err := format.Encode(&format.PostingsLeaf{Analyser: d.Analysis.Version, Profile: d.Analysis.Profile, Terms: terms})
	if err != nil {
		t.Fatal(err)
	}
	r, err := format.DecodeRecord(desc, stored)
	if err != nil {
		t.Fatal(err)
	}
	var run *format.TermPostings
	for i, tp := range r.(*format.PostingsLeaf).Terms {
		if tp.Key == "run" {
			run = &r.(*format.PostingsLeaf).Terms[i]
		}
	}
	if run == nil {
		t.Fatal("no key run")
	}
	occ := run.Occurrences()
	want := []format.Occurrence{
		{DocID: 4, Position: 0, Surface: "running", Weight: 12, Kind: format.KindCompoundFlag},
		{DocID: 4, Position: 0, Surface: "runs", Weight: 12, Kind: format.KindCompoundFlag},
	}
	if len(occ) != 2 || occ[0] != want[0] || occ[1] != want[1] {
		t.Fatalf("occurrences %+v", occ)
	}
	if n := len(format.Distinct(occ)); n != 1 {
		t.Fatalf("distinct occurrences %d", n)
	}
}

func TestPostingsRejectsMixedProfiles(t *testing.T) {
	en := analysed(t, 1, `<html lang="en"><body>fish</body></html>`)
	pt := analysed(t, 2, `<html lang="pt"><body>peixe</body></html>`)
	if _, err := Postings([]Analysed{en, pt}); err == nil {
		t.Fatal("mixed profiles accepted")
	}
	if _, err := Postings([]Analysed{en, en}); err == nil {
		t.Fatal("duplicate ID accepted")
	}
}
