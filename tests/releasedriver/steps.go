//go:build bdd

package releasedriver

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"

	"gitea.local/rcarmo/tsuri/internal/evidence"
	"gitea.local/rcarmo/tsuri/internal/specseed"
	"github.com/cucumber/godog"
)

type releaseWorld struct {
	tmp       string
	inventory []specseed.ScenarioContract
	checked   int
}

func (w *releaseWorld) inventoryRead() error {
	var err error
	w.inventory, err = specseed.Inventory("../..")
	if err != nil {
		return err
	}
	if len(w.inventory) == 0 {
		return fmt.Errorf("empty standalone inventory")
	}
	for _, c := range w.inventory {
		if c.ID == "SC-015" {
			return fmt.Errorf("external consumer included")
		}
	}
	return nil
}

// These receipts are synthetic inputs to the validator, not project execution.
func (w *releaseWorld) fixture() ([]specseed.ScenarioContract, evidence.ReleaseReport, evidence.Record, error) {
	rev := strings.Repeat("a", 40)
	env := evidence.Environment{OSArch: "linux/arm64", Go: "go1.27.3", Runner: "synthetic SC017 validator fixture"}
	runtimes := []evidence.Runtime{
		{Name: "native", Version: "go1.27.3"},
		{Name: "browser", Version: "synthetic Chromium", ClientBuildID: strings.Repeat("b", 16), ClientSources: strings.Repeat("c", 64)},
	}
	passed := evidence.Run{
		Result:      "passed",
		Revision:    rev,
		Clean:       true,
		Command:     "synthetic scenario receipt",
		Environment: env,
		Steps:       evidence.Steps{Passed: 2},
		Runtimes:    runtimes,
	}
	failed := passed
	failed.Result, failed.ExitCode, failed.Steps = "failed", 1, evidence.Steps{Passed: 1, Failed: 1}
	record := evidence.Record{
		Schema:       evidence.Schema,
		Scenario:     "SC-900",
		Requirements: []string{"TSURI-014"},
		Feature:      "specs/features/fixture.feature",
		Runs:         []evidence.Run{failed, passed},
	}
	report := evidence.ReleaseReport{
		Schema:   evidence.ReleaseSchema,
		Revision: rev,
		Clean:    true,
		Scenarios: []evidence.ScenarioReceipt{{
			ID:          "SC-900",
			Revision:    rev,
			Clean:       true,
			Command:     passed.Command,
			Environment: env,
			Steps:       passed.Steps,
			Runtimes:    runtimes,
			Evidence:    "SC-900.json",
		}},
	}
	for _, name := range []string{"check", "test-full", "bdd", "differential-native", "fuzz", "cross-build", "assets", "check-browser"} {
		report.Suites = append(report.Suites, evidence.SuiteReceipt{
			Name:        name,
			Revision:    rev,
			Clean:       true,
			Command:     "synthetic make " + name,
			Environment: env,
			Steps:       evidence.Steps{Passed: 1},
			Verdict:     "pass",
		})
	}
	contracts := []specseed.ScenarioContract{{
		ID:           record.Scenario,
		Feature:      record.Feature,
		Requirements: record.Requirements,
		Native:       true,
		Browser:      true,
	}}
	return contracts, report, record, nil
}

func (w *releaseWorld) save(record evidence.Record) error {
	b, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(w.tmp, "SC-900.json"), b, 0o644)
}

const negativeModes = 10

func (w *releaseWorld) rejects() error {
	for _, mode := range []string{
		"undefined", "pending", "skipped", "failed",
		"missing evidence", "missing runtime", "missing scenario",
		"missing command", "missing suite", "wrong revision",
	} {
		contracts, report, record, err := w.fixture()
		if err != nil {
			return err
		}
		switch mode {
		case "undefined":
			report.Suites[1].Steps.Undefined = 1
		case "pending":
			report.Scenarios[0].Steps.Pending = 1
		case "skipped":
			report.Scenarios[0].Steps.Skipped = 1
		case "failed":
			report.Suites[1].ExitCode = 1
			report.Suites[1].Steps.Failed = 1
		case "missing evidence":
			report.Scenarios[0].Evidence = "absent.json"
		case "missing runtime":
			report.Scenarios[0].Runtimes = nil
		case "missing scenario":
			report.Scenarios = nil
		case "missing command":
			report.Scenarios[0].Command = ""
		case "missing suite":
			report.Suites = report.Suites[1:]
		case "wrong revision":
			report.Scenarios[0].Revision = strings.Repeat("d", 40)
		}
		if err := w.save(record); err != nil {
			return err
		}
		if err := evidence.ValidateRelease(w.tmp, contracts, report); err == nil {
			return fmt.Errorf("accepted %s", mode)
		}
		w.checked++
	}
	return nil
}

func (w *releaseWorld) notRegistered() error {
	if w.checked != negativeModes {
		return fmt.Errorf("checked only %d failures", w.checked)
	}
	if err := evidence.ValidateRelease("../..", w.inventory, evidence.ReleaseReport{Schema: evidence.ReleaseSchema, Revision: strings.Repeat("a", 40), Clean: true}); err == nil {
		return fmt.Errorf("planning inventory accepted without executions")
	}
	return nil
}

func (w *releaseWorld) successful() error {
	contracts, report, record, err := w.fixture()
	if err != nil {
		return err
	}
	if err := w.save(record); err != nil {
		return err
	}
	if err := evidence.ValidateRelease(w.tmp, contracts, report); err != nil {
		return fmt.Errorf("complete synthetic receipt: %w", err)
	}
	loaded, err := evidence.Load(w.tmp, filepath.Join(w.tmp, "SC-900.json"))
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(loaded, record) {
		return fmt.Errorf("evidence lost identity during decoding")
	}
	return nil
}

// Initialise registers the root release-validator acceptance scenario.
func Initialise(ctx *godog.ScenarioContext) {
	var w releaseWorld
	ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) {
		w = releaseWorld{}
		base := os.Getenv("TSURI_SCRATCH_DIR")
		if !filepath.IsAbs(base) {
			return c, fmt.Errorf("release fixture requires scoped absolute scratch")
		}
		var err error
		w.tmp, err = os.MkdirTemp(base, "release-")
		return c, err
	})
	ctx.After(func(c context.Context, _ *godog.Scenario, _ error) (context.Context, error) {
		if w.tmp != "" {
			return c, os.RemoveAll(w.tmp)
		}
		return c, nil
	})
	ctx.Step(`^the release-required requirement and scenario inventory$`, w.inventoryRead)
	ctx.Step(`^any linked scenario is undefined, pending, skipped or lacks required runtime evidence$`, w.rejects)
	ctx.Step(`^release verification fails$`, func() error {
		if w.checked != negativeModes {
			return fmt.Errorf("negative matrix incomplete")
		}
		return nil
	})
	ctx.Step(`^no requirement is marked verified solely because its Gherkin or test function exists$`, w.notRegistered)
	ctx.Step(`^successful evidence identifies the exact source revision, command, toolchain, result counts and scenario IDs$`, w.successful)
}
