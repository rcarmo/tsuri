package layoutdriver

import (
	"errors"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/refcorpus"
)

func TestR10kWorldRequiresValidatedEvidence(t *testing.T) {
	calls := 0
	w := newR10kWorld(func() error { calls++; return nil })
	if err := w.measure(); err == nil {
		t.Fatal("accepted missing corpus prerequisite")
	}
	for _, step := range []func() error{w.corpus, w.measure, w.budgets, w.storage, w.queries, w.noop} {
		if err := step(); err != nil {
			t.Fatal(err)
		}
	}
	if calls != 1 {
		t.Fatalf("validation ran %d times", calls)
	}
	broken := newR10kWorld(func() error { return errors.New("no actual report") })
	if err := broken.corpus(); err == nil {
		t.Fatal("accepted missing evidence")
	}
	if err := broken.measure(); err == nil {
		t.Fatal("continued after failed evidence")
	}

	good := refcorpus.BenchReport{
		Profile: refcorpus.R10k(),
		Corpus:  refcorpus.CorpusStats{Pages: 10000, MeanWords: 1988, SourceHTMLBytes: 173_000_000},
		Steps: []refcorpus.StepResult{
			{Name: "initial", Status: "passed", WallMS: 37500, PeakRSSBytes: 240 << 20, PublicBytes: 158_000_000, PrivateBytes: 14_300_000},
			{Name: "noop:1", Status: "passed", WallMS: 810, PeakRSSBytes: 24 << 20},
			{Name: "typo:1", Status: "passed", WallMS: 5100, PeakRSSBytes: 110 << 20},
			{Name: "insert3:1", Status: "passed", WallMS: 5300, PeakRSSBytes: 110 << 20},
			{Name: "add:1", Status: "passed", WallMS: 5300, PeakRSSBytes: 110 << 20},
			{Name: "remove:1", Status: "passed", WallMS: 5200, PeakRSSBytes: 110 << 20},
			{Name: "body:10", Status: "passed", WallMS: 6100, PeakRSSBytes: 115 << 20},
		},
		Queries: []refcorpus.QueryTraceMetrics{
			{Name: "rare-1w", DependentRTTStages: 3, TotalRequests: 14, TotalBytes: 112_000},
		},
	}
	if err := validateR10kReport(good); err != nil {
		t.Fatalf("valid R10k report rejected: %v", err)
	}
	badPrivate := good
	badPrivate.Steps = append([]refcorpus.StepResult(nil), good.Steps...)
	badPrivate.Steps[0].PrivateBytes = 60_000_000
	if err := validateR10kReport(badPrivate); err == nil {
		t.Fatal("accepted private cache > 25% of public")
	}
	badRSS := good
	badRSS.Steps = append([]refcorpus.StepResult(nil), good.Steps...)
	badRSS.Steps[0].PeakRSSBytes = 300 << 20
	if err := validateR10kReport(badRSS); err == nil {
		t.Fatal("accepted initial build peak RSS > 256 MiB")
	}
}
