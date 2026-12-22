package evidence

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/specseed"
)

func releaseFixture(t *testing.T) (string, []specseed.ScenarioContract, ReleaseReport) {
	t.Helper()
	root, rec := fixtureRecord(t)
	runtimes := []Runtime{
		{Name: "native", Version: "go1.27.3"},
		{Name: "browser", Version: "Chromium fixture", ClientBuildID: strings.Repeat("b", 16), ClientSources: strings.Repeat("c", 64)},
	}
	rec.Runs[1].Runtimes = runtimes
	path := save(t, root, rec)
	env := rec.Runs[1].Environment
	rev := rec.Runs[1].Revision
	report := ReleaseReport{
		Schema:   ReleaseSchema,
		Revision: rev,
		Clean:    true,
		Scenarios: []ScenarioReceipt{{
			ID:          "SC-900",
			Revision:    rev,
			Clean:       true,
			Command:     "make bdd",
			Environment: env,
			Steps:       Steps{Passed: 2},
			Runtimes:    runtimes,
			Evidence:    filepath.Base(path),
		}},
	}
	for _, name := range []string{"check", "test-full", "bdd", "differential-native", "fuzz", "cross-build", "assets", "check-browser"} {
		report.Suites = append(report.Suites, SuiteReceipt{
			Name:        name,
			Revision:    rev,
			Clean:       true,
			Command:     "make " + name,
			Environment: env,
			Steps:       Steps{Passed: 1},
			Verdict:     "pass",
		})
	}
	contracts := []specseed.ScenarioContract{{
		ID:           "SC-900",
		Feature:      rec.Feature,
		Requirements: rec.Requirements,
		Native:       true,
		Browser:      true,
	}}
	return root, contracts, report
}

func TestReleaseCompleteSyntheticReceipt(t *testing.T) {
	root, contracts, report := releaseFixture(t)
	if err := ValidateRelease(root, contracts, report); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseNativeOnlyInventoryOmitsBrowserSuite(t *testing.T) {
	root, contracts, report := releaseFixture(t)
	contracts[0].Browser = false
	report.Scenarios[0].Runtimes = report.Scenarios[0].Runtimes[:1]
	report.Scenarios[0].Evidence = ""
	report.Suites = report.Suites[:len(report.Suites)-1]
	if err := ValidateRelease(root, contracts, report); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseRejectsUnimplementedClaims(t *testing.T) {
	for _, mode := range []string{
		"missing scenario", "duplicate scenario", "extra scenario",
		"missing suite", "duplicate suite", "extra suite",
		"suite undefined", "suite pending", "suite skipped", "suite failed", "suite empty", "suite diagnostic", "suite revision", "suite dirty", "suite command", "suite environment",
		"scenario revision", "scenario dirty", "scenario command", "scenario environment", "scenario skipped", "scenario exit",
		"wrong feature", "wrong requirement", "evidence revision", "latest failure",
		"native runtime", "browser runtime", "client identity",
		"unsafe path", "symlink path", "schema", "revision", "dirty", "empty inventory",
	} {
		t.Run(mode, func(t *testing.T) {
			root, contracts, report := releaseFixture(t)
			rec, err := Load(root, filepath.Join(root, "SC-900.json"))
			if err != nil {
				t.Fatal(err)
			}
			switch mode {
			case "missing scenario":
				report.Scenarios = nil
			case "duplicate scenario":
				report.Scenarios = append(report.Scenarios, report.Scenarios[0])
			case "extra scenario":
				report.Scenarios[0].ID = "SC-901"
			case "missing suite":
				report.Suites = report.Suites[1:]
			case "duplicate suite":
				report.Suites = append(report.Suites, report.Suites[0])
			case "extra suite":
				report.Suites[0].Name = "compile-only"
			case "suite undefined":
				report.Suites[0].Steps.Undefined = 1
			case "suite pending":
				report.Suites[0].Steps.Pending = 1
			case "suite skipped":
				report.Suites[0].Steps.Skipped = 1
			case "suite failed":
				report.Suites[0].ExitCode = 1
				report.Suites[0].Steps.Failed = 1
			case "suite empty":
				report.Suites[0].Steps.Passed = 0
			case "suite diagnostic":
				report.Suites[0].Verdict = "diagnostic_only"
			case "suite revision":
				report.Suites[0].Revision = strings.Repeat("d", 40)
			case "suite dirty":
				report.Suites[0].Clean = false
			case "suite command":
				report.Suites[0].Command = ""
			case "suite environment":
				report.Suites[0].Environment.Runner = ""
			case "scenario revision":
				report.Scenarios[0].Revision = strings.Repeat("d", 40)
			case "scenario dirty":
				report.Scenarios[0].Clean = false
			case "scenario command":
				report.Scenarios[0].Command = ""
			case "scenario environment":
				report.Scenarios[0].Environment.Go = ""
			case "scenario skipped":
				report.Scenarios[0].Steps.Skipped = 1
			case "scenario exit":
				report.Scenarios[0].ExitCode = 1
			case "wrong feature":
				rec.Feature = "other.feature"
			case "wrong requirement":
				rec.Requirements = []string{"TSURI-013"}
			case "evidence revision":
				rec.Runs[1].Revision = strings.Repeat("d", 40)
			case "latest failure":
				rec.Runs = append(rec.Runs, rec.Runs[0])
			case "native runtime":
				report.Scenarios[0].Runtimes = report.Scenarios[0].Runtimes[1:]
			case "browser runtime":
				report.Scenarios[0].Runtimes = report.Scenarios[0].Runtimes[:1]
			case "client identity":
				report.Scenarios[0].Runtimes = []Runtime{
					report.Scenarios[0].Runtimes[0],
					{Name: "browser", Version: "Chromium fixture", ClientBuildID: strings.Repeat("b", 16)},
				}
			case "unsafe path":
				report.Scenarios[0].Evidence = "../SC-900.json"
			case "symlink path":
				outside := t.TempDir()
				if err := os.WriteFile(filepath.Join(outside, "SC-900.json"), []byte("{}"), 0o644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
					t.Fatal(err)
				}
				report.Scenarios[0].Evidence = "link/SC-900.json"
			case "schema":
				report.Schema = "tsuri-release-report-v1"
			case "revision":
				report.Revision = "abc"
			case "dirty":
				report.Clean = false
			case "empty inventory":
				contracts = nil
			}
			save(t, root, rec)
			if err := ValidateRelease(root, contracts, report); err == nil {
				t.Fatalf("accepted %s", mode)
			}
		})
	}
}
