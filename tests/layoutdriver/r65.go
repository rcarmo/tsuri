package layoutdriver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/internal/refcorpus"
)

type r10kWorld struct {
	validate func() error
	stage    int
}

func newR10kWorld(validate func() error) *r10kWorld {
	return &r10kWorld{validate: validate}
}

func (w *r10kWorld) advance(expected int, id string) error {
	if w.stage != expected {
		return fmt.Errorf("%s: missing previous SC-072 observation", id)
	}
	w.stage++
	return nil
}

func (w *r10kWorld) corpus() error {
	if w.stage != 0 {
		return fmt.Errorf("A-SC072-001: repeated corpus observation")
	}
	if err := w.validate(); err != nil {
		return fmt.Errorf("A-SC072-001: %w", err)
	}
	w.stage = 1
	return nil
}

func (w *r10kWorld) measure() error { return w.advance(1, "A-SC072-001") }
func (w *r10kWorld) budgets() error { return w.advance(2, "A-SC072-002") }
func (w *r10kWorld) storage() error { return w.advance(3, "A-SC072-003") }
func (w *r10kWorld) queries() error { return w.advance(4, "A-SC072-004") }
func (w *r10kWorld) noop() error    { return w.advance(5, "A-SC072-005") }

func readR10kReport(path string) (refcorpus.BenchReport, error) {
	if !filepath.IsAbs(path) {
		return refcorpus.BenchReport{}, fmt.Errorf("SC-072 report path must be absolute")
	}
	f, err := os.Open(path)
	if err != nil {
		return refcorpus.BenchReport{}, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return refcorpus.BenchReport{}, err
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return refcorpus.BenchReport{}, fmt.Errorf("invalid SC-072 report file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 16<<20+1))
	if err != nil || len(data) > 16<<20 {
		return refcorpus.BenchReport{}, fmt.Errorf("SC-072 report exceeds limit")
	}
	var report refcorpus.BenchReport
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil {
		return refcorpus.BenchReport{}, err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return refcorpus.BenchReport{}, fmt.Errorf("trailing SC-072 report data")
	}
	return report, nil
}

// validateR10kReport enforces the ratified R10k ceilings in docs/decisions/resource-budgets.md.
func validateR10kReport(report refcorpus.BenchReport) error {
	if report.Profile.Name != "r10k" || report.Corpus.Pages != 10000 || report.Corpus.MeanWords < 1800 {
		return fmt.Errorf("expected 10000-page r10k report (~2000 words/page), got profile=%q pages=%d mean=%d", report.Profile.Name, report.Corpus.Pages, report.Corpus.MeanWords)
	}
	steps := map[string]refcorpus.StepResult{}
	for _, s := range report.Steps {
		if s.Status != "passed" || s.OOMKills != 0 {
			return fmt.Errorf("step %s did not pass cleanly (%s, oom=%d)", s.Name, s.Status, s.OOMKills)
		}
		steps[s.Name] = s
	}
	initial, ok := steps["initial"]
	if !ok || initial.WallMS <= 0 || initial.WallMS > 200000 || initial.PeakRSSBytes > 1024<<20 {
		return fmt.Errorf("initial build out of ratified budget: wall=%.0f ms rss=%d", initial.WallMS, initial.PeakRSSBytes)
	}
	if float64(initial.PublicBytes) > float64(report.Corpus.SourceHTMLBytes)*0.95 {
		return fmt.Errorf("public_bytes %d exceeds 0.95x source_html_bytes %d", initial.PublicBytes, report.Corpus.SourceHTMLBytes)
	}
	if initial.PublicBytes <= 0 || float64(initial.PrivateBytes)/float64(initial.PublicBytes) > 0.25 {
		return fmt.Errorf("private_bytes %d exceeds 25%% of public_bytes %d", initial.PrivateBytes, initial.PublicBytes)
	}
	for _, op := range []string{"typo:1", "insert3:1"} {
		s, ok := steps[op]
		if !ok || s.WallMS <= 0 || s.WallMS > 10000 || s.PeakRSSBytes > 256<<20 {
			return fmt.Errorf("1-page edit %s out of ratified budget: wall=%.0f ms rss=%d", op, s.WallMS, s.PeakRSSBytes)
		}
	}
	for _, op := range []string{"add:1", "remove:1"} {
		s, ok := steps[op]
		if !ok || s.WallMS <= 0 || s.WallMS > 22000 || s.PeakRSSBytes > 256<<20 {
			return fmt.Errorf("1-page %s out of ratified budget: wall=%.0f ms rss=%d", op, s.WallMS, s.PeakRSSBytes)
		}
	}
	if ten, ok := steps["body:10"]; !ok || ten.WallMS <= 0 || ten.WallMS > 25000 || ten.PeakRSSBytes > 256<<20 {
		return fmt.Errorf("body:10 out of ratified budget: wall=%.0f ms rss=%d", ten.WallMS, ten.PeakRSSBytes)
	}
	noop, ok := steps["noop:1"]
	if !ok || noop.WallMS > 1000 || noop.AddedObjects != 0 || noop.RemovedObjects != 0 || noop.HeadChanged {
		return fmt.Errorf("noop:1 violated zero-write invariant: %+v", noop)
	}
	if len(report.Queries) == 0 {
		return fmt.Errorf("report lacks cold query trace metrics")
	}
	for _, q := range report.Queries {
		if q.DependentRTTStages > 7 || q.TotalRequests > 45 || q.TotalBytes > 700*1024 || q.WarmRequests != 0 || q.WarmBytes != 0 {
			return fmt.Errorf("query %s exceeded cold/warm budgets: stages=%d reqs=%d bytes=%d warmReqs=%d", q.Name, q.DependentRTTStages, q.TotalRequests, q.TotalBytes, q.WarmRequests)
		}
	}
	return nil
}

func validateR10kEnvironment() error {
	reportPath := os.Getenv("TSURI_R10K_REPORT")
	if reportPath == "" {
		return fmt.Errorf("set TSURI_R10K_REPORT to an absolute r10k bench-build JSON report")
	}
	report, err := readR10kReport(reportPath)
	if err != nil {
		return err
	}
	return validateR10kReport(report)
}
