//go:build bdd

package releasedriver

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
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
		return fmt.Errorf("A-SC017-001 empty standalone inventory")
	}
	for _, c := range w.inventory {
		if c.ID == "SC-015" {
			return fmt.Errorf("A-SC017-001 external consumer included")
		}
	}
	return nil
}

// These receipts are synthetic inputs to the validator, not project execution.
func (w *releaseWorld) fixture() ([]specseed.ScenarioContract, evidence.ReleaseReport, evidence.Record, error) {
	data := []byte("independent release fixture\n")
	if err := os.WriteFile(filepath.Join(w.tmp, "fixture.txt"), data, 0644); err != nil {
		return nil, evidence.ReleaseReport{}, evidence.Record{}, err
	}
	sum := sha256.Sum256(data)
	rev := strings.Repeat("a", 40)
	env := evidence.Environment{OSArch: "linux/amd64", Go: "go1.27.1", Runner: "synthetic SC017 validator fixture"}
	passed := evidence.Run{Result: "passed", Revision: rev, Clean: true, Command: "synthetic scenario receipt", Environment: env, Fixtures: map[string]string{"fixture.txt": hex.EncodeToString(sum[:])}, Assertions: map[string]string{"A-SC900-001": "passed"}, Steps: evidence.Steps{Passed: 2}, Runtimes: []evidence.Runtime{{Name: "native", Version: "go1.27.1"}, {Name: "browser", Version: "synthetic Chromium", ClientBuildID: strings.Repeat("b", 16), ClientSources: strings.Repeat("c", 64)}}}
	failed := passed
	failed.Result, failed.ExitCode, failed.Steps = "failed", 1, evidence.Steps{Passed: 1, Failed: 1}
	failed.Assertions = map[string]string{"A-SC900-001": "failed"}
	record := evidence.Record{Schema: "tsuri-evidence-v1", Scenario: "SC-900", Requirements: []string{"TSURI-014"}, Feature: "specs/features/fixture.feature", Runs: []evidence.Run{failed, passed}}
	report := evidence.ReleaseReport{Schema: "tsuri-release-report-v1", Revision: rev, Clean: true, Scenarios: []evidence.ScenarioReceipt{{ID: "SC-900", Evidence: "SC-900.json", Assertions: []string{"A-SC900-001"}}}}
	for _, name := range []string{"check", "bdd", "browser", "differential", "fuzz", "cross-build", "assets", "bench-browser"} {
		report.Suites = append(report.Suites, evidence.SuiteReceipt{Name: name, Revision: rev, Clean: true, Command: "synthetic make " + name, Environment: env, Steps: evidence.Steps{Passed: 1}, Verdict: "pass"})
	}
	contracts := []specseed.ScenarioContract{{ID: record.Scenario, Feature: record.Feature, Requirements: record.Requirements, Assertions: []string{"A-SC900-001"}, Native: true, Browser: true}}
	return contracts, report, record, nil
}

func (w *releaseWorld) save(record evidence.Record) error {
	b, err := json.Marshal(record)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(w.tmp, "SC-900.json"), b, 0644)
}

func (w *releaseWorld) rejects() error {
	for _, mode := range []string{"undefined", "pending", "skipped", "failed", "missing evidence", "missing runtime", "missing scenario", "missing assertion", "missing suite", "wrong revision", "stale fixture"} {
		contracts, report, record, err := w.fixture()
		if err != nil {
			return err
		}
		switch mode {
		case "undefined":
			report.Suites[1].Steps.Undefined = 1
		case "pending":
			record.Runs[1].Steps.Pending = 1
		case "skipped":
			record.Runs[1].Steps.Skipped = 1
		case "failed":
			report.Suites[1].ExitCode = 1
			report.Suites[1].Steps.Failed = 1
		case "missing evidence":
			report.Scenarios[0].Evidence = "absent.json"
		case "missing runtime":
			record.Runs[1].Runtimes = nil
		case "missing scenario":
			report.Scenarios = nil
		case "missing assertion":
			report.Scenarios[0].Assertions = nil
		case "missing suite":
			report.Suites = report.Suites[1:]
		case "wrong revision":
			record.Runs[1].Revision = strings.Repeat("d", 40)
		case "stale fixture":
			if err := os.WriteFile(filepath.Join(w.tmp, "fixture.txt"), []byte("changed"), 0644); err != nil {
				return err
			}
		}
		if err := w.save(record); err != nil {
			return err
		}
		if err := evidence.ValidateRelease(w.tmp, contracts, report); err == nil {
			return fmt.Errorf("A-SC017-001 accepted %s", mode)
		}
		w.checked++
	}
	return nil
}

func (w *releaseWorld) notRegistered() error {
	if w.checked != 11 {
		return fmt.Errorf("A-SC017-001 checked only %d failures", w.checked)
	}
	if err := evidence.ValidateRelease("../..", w.inventory, evidence.ReleaseReport{Schema: "tsuri-release-report-v1", Revision: strings.Repeat("a", 40), Clean: true}); err == nil {
		return fmt.Errorf("A-SC017-002 planning inventory accepted without executions")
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
		return fmt.Errorf("A-SC017-003 complete synthetic receipt: %w", err)
	}
	loaded, err := evidence.Load(w.tmp, filepath.Join(w.tmp, "SC-900.json"))
	if err != nil {
		return err
	}
	if !reflect.DeepEqual(loaded, record) {
		return fmt.Errorf("A-SC017-003 evidence lost identity during decoding")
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
		if w.checked != 11 {
			return fmt.Errorf("A-SC017-001 negative matrix incomplete")
		}
		return nil
	})
	ctx.Step(`^no requirement is marked verified solely because its Gherkin or test function exists$`, w.notRegistered)
	ctx.Step(`^successful evidence identifies the exact source revision, fixtures, runners and assertions$`, w.successful)
}
