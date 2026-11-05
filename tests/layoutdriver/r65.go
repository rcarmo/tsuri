package layoutdriver

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/internal/refcorpus"
)

type r65World struct {
	validate, witness func() error
	stage             int
}

func newR65World(validate, witness func() error) *r65World {
	return &r65World{validate: validate, witness: witness}
}
func (w *r65World) advance(expected int, id string) error {
	if w.stage != expected {
		return fmt.Errorf("%s: missing previous SC-072 observation", id)
	}
	w.stage++
	return nil
}
func (w *r65World) corpus() error {
	if w.stage != 0 {
		return fmt.Errorf("A-SC072-001: repeated corpus observation")
	}
	if err := w.validate(); err != nil {
		return fmt.Errorf("A-SC072-001: %w", err)
	}
	w.stage = 1
	return nil
}
func (w *r65World) measure() error        { return w.advance(1, "A-SC072-001") }
func (w *r65World) identities() error     { return w.advance(2, "A-SC072-001") }
func (w *r65World) initialSite() error    { return w.advance(3, "A-SC072-001") }
func (w *r65World) mutationInputs() error { return w.advance(4, "A-SC072-001") }
func (w *r65World) generation() error     { return w.advance(5, "A-SC072-002") }
func (w *r65World) budgets() error        { return w.advance(6, "A-SC072-003") }
func (w *r65World) noop() error           { return w.advance(7, "A-SC072-004") }
func (w *r65World) rejectIncomplete() error {
	if w.stage != 8 {
		return fmt.Errorf("A-SC072-005: missing previous SC-072 observation")
	}
	if err := w.witness(); err != nil {
		return fmt.Errorf("A-SC072-005: %w", err)
	}
	w.stage++
	return nil
}

func readR65Input(path string, value any) error {
	if !filepath.IsAbs(path) {
		return fmt.Errorf("SC-072 input path must be absolute")
	}
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() > 16<<20 {
		return fmt.Errorf("invalid SC-072 input file")
	}
	data, err := io.ReadAll(io.LimitReader(f, 16<<20+1))
	if err != nil {
		return err
	}
	if len(data) > 16<<20 {
		return fmt.Errorf("SC-072 input exceeds limit")
	}
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.DisallowUnknownFields()
	if err := dec.Decode(value); err != nil {
		return err
	}
	var extra any
	if err := dec.Decode(&extra); err != io.EOF {
		return fmt.Errorf("trailing SC-072 input")
	}
	return nil
}

func validateR65Environment() error {
	reportPath, budgetPath, work, binary := os.Getenv("TSURI_R65_REPORT"), os.Getenv("TSURI_R65_BUDGET"), os.Getenv("TSURI_R65_WORK"), os.Getenv("TSURI_R65_BINARY")
	if reportPath == "" || budgetPath == "" || work == "" || binary == "" {
		return fmt.Errorf("set TSURI_R65_REPORT, TSURI_R65_BUDGET, TSURI_R65_WORK and TSURI_R65_BINARY")
	}
	var report refcorpus.MetricsReport
	var budget refcorpus.LayoutBudget
	if err := readR65Input(reportPath, &report); err != nil {
		return err
	}
	if err := readR65Input(budgetPath, &budget); err != nil {
		return err
	}
	return refcorpus.ValidateR65k(context.Background(), report, budget, work, binary)
}
