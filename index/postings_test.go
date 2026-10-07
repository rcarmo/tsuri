package index

import (
	"fmt"
	"reflect"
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

func TestPostingsCanonicalDenseRows(t *testing.T) {
	term := func(surface string, position uint32, weight uint8) analysis.Term {
		return analysis.Term{Key: "run", Surface: surface, Position: position, Weight: weight, Origin: "body", Kind: analysis.KindWord}
	}
	docs := []Analysed{
		{ID: 9, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 8, Terms: []analysis.Term{term("runs", 6, 24), term("running", 2, 12), term("runs", 1, 24), term("runs", 6, 24)}}},
		{ID: 3, Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 4, Terms: []analysis.Term{term("runs", 0, 24), term("running", 0, 24)}}},
	}
	flags := uint8(format.OriginBody | format.KindWordFlag)
	want := []format.TermPostings{{Key: "run", Surfaces: []string{"running", "runs"}, Docs: []format.DocPosting{
		{DocDelta: 3, WordCount: 4, Runs: []format.Run{{Weight: 24, Flags: flags, Surface: 0, Positions: []uint32{0}}, {Weight: 24, Flags: flags, Surface: 1, Positions: []uint32{0}}}},
		{DocDelta: 6, WordCount: 8, Runs: []format.Run{{Weight: 12, Flags: flags, Surface: 0, Positions: []uint32{2}}, {Weight: 24, Flags: flags, Surface: 1, Positions: []uint32{1, 5}}}},
	}}}
	got, err := Postings(docs)
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("canonical postings: %+v, %v", got, err)
	}
	docs[0].Analysis.Terms[0].Position = 7
	got[0].Docs[1].Runs[1].Positions[0] = 2
	if docs[0].Analysis.Terms[2].Position != 1 || want[0].Docs[1].Runs[1].Positions[0] != 1 {
		t.Fatal("postings storage aliases input or expected output")
	}
}

func TestPostingsDocumentCapacity(t *testing.T) {
	docs := []Analysed{analysed(t, 9, `<html lang="en"><body>heron heron heron</body></html>`), analysed(t, 3, `<html lang="en"><body>heron</body></html>`), analysed(t, 20, `<html lang="en"><body>heron heron</body></html>`)}
	terms, err := Postings(docs)
	if err != nil {
		t.Fatal(err)
	}
	for _, term := range terms {
		if len(term.Docs) != 3 || cap(term.Docs) != 3 {
			t.Fatalf("A-SC029-056 document storage len%d cap%d;want3/3", len(term.Docs), cap(term.Docs))
		}
	}
}

func BenchmarkPostingsDense300k(b *testing.B) {
	docs := make([]Analysed, 1000)
	for i := range docs {
		docs[i] = Analysed{ID: uint32(i), Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 300}}
		for j := 0; j < 300; j++ {
			key := fmt.Sprintf("word%d", (i*17+j)%2000)
			docs[i].Analysis.Terms = append(docs[i].Analysis.Terms, analysis.Term{Key: key, Surface: key, Position: uint32(j), Weight: 24, Origin: "body", Kind: analysis.KindWord})
		}
	}
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		terms, err := Postings(docs)
		if err != nil || len(terms) != 2000 {
			b.Fatalf("postings: %v", err)
		}
	}
}

func TestPostingsDenseAllocationBound(t *testing.T) {
	docs := make([]Analysed, 100)
	for i := range docs {
		docs[i] = Analysed{ID: uint32(i), Analysis: analysis.Analysis{Version: analysis.AnalyserVersion, Profile: "en", WordCount: 100}}
		for j := 0; j < 100; j++ {
			key := fmt.Sprintf("word%d", (i+j)%200)
			docs[i].Analysis.Terms = append(docs[i].Analysis.Terms, analysis.Term{Key: key, Surface: key, Position: uint32(j), Weight: 24, Origin: "body", Kind: analysis.KindWord})
		}
	}
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			if _, err := Postings(docs); err != nil {
				b.Fatal(err)
			}
		}
	})
	if result.AllocedBytesPerOp() > 4<<20 {
		t.Fatalf("A-SC029-054 postings allocated%d;want<=4MiB", result.AllocedBytesPerOp())
	}
}
