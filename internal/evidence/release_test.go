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
	rec.Runs[1].Runtimes = []Runtime{{Name: "native", Version: "go1.27.1"}, {Name: "browser", Version: "Chromium fixture", ClientBuildID: strings.Repeat("b", 16), ClientSources: strings.Repeat("c", 64)}}
	path := save(t, root, rec)
	report := ReleaseReport{Schema: "tsuri-release-report-v1", Revision: rec.Runs[1].Revision, Clean: true, Scenarios: []ScenarioReceipt{{ID: "SC-900", Evidence: filepath.Base(path), Assertions: []string{"A-SC900-001"}}}}
	for _, name := range []string{"check", "bdd", "browser", "differential", "fuzz", "cross-build", "assets", "bench-browser"} {
		report.Suites = append(report.Suites, SuiteReceipt{Name: name, Revision: report.Revision, Clean: true, Command: "make " + name, Environment: rec.Runs[1].Environment, Steps: Steps{Passed: 1}, Verdict: "pass"})
	}
	return root, []specseed.ScenarioContract{{ID: "SC-900", Feature: rec.Feature, Requirements: rec.Requirements, Assertions: []string{"A-SC900-001"}, Native: true, Browser: true}}, report
}

func TestReleaseCompleteSyntheticReceipt(t *testing.T) {
	root, contracts, report := releaseFixture(t)
	if err := ValidateRelease(root, contracts, report); err != nil {
		t.Fatal(err)
	}
}

func TestReleaseRejectsCoordinatedAssertionOmission(t *testing.T) {
	root, contracts, report := releaseFixture(t)
	contracts[0].Assertions = append(contracts[0].Assertions, "A-SC900-002")
	rec, err := Load(root, filepath.Join(root, "SC-900.json"))
	if err != nil {
		t.Fatal(err)
	}
	rec.Runs[1].Assertions["A-SC900-002"] = "passed"
	save(t, root, rec)
	report.Scenarios[0].Assertions = append(report.Scenarios[0].Assertions, "A-SC900-002")
	if err := ValidateRelease(root, contracts, report); err != nil {
		t.Fatalf("complete inventory rejected: %v", err)
	}
	delete(rec.Runs[1].Assertions, "A-SC900-002")
	save(t, root, rec)
	report.Scenarios[0].Assertions = report.Scenarios[0].Assertions[:1]
	if err := ValidateRelease(root, contracts, report); err == nil {
		t.Fatal("accepted the same required assertion omitted from report and evidence")
	}
}

func TestReleaseRejectsInvalidAssertionContract(t *testing.T) {
	for _, ids := range [][]string{nil, {"A-SC900-001", "A-SC900-001"}, {"A-SC901-001"}, {"not-an-assertion"}} {
		root, contracts, report := releaseFixture(t)
		contracts[0].Assertions = ids
		if err := ValidateRelease(root, contracts, report); err == nil {
			t.Errorf("accepted invalid required assertion inventory %v", ids)
		}
	}
}

func TestReleaseRejectsUnimplementedClaims(t *testing.T) {
	for _, mode := range []string{"missing scenario", "duplicate scenario", "extra scenario", "missing suite", "duplicate suite", "extra suite", "suite undefined", "suite pending", "suite skipped", "suite failed", "suite empty", "suite diagnostic", "suite revision", "suite dirty", "suite command", "suite environment", "no assertions", "foreign assertion", "duplicate assertion", "absent assertion", "wrong feature", "wrong requirement", "evidence revision", "latest failure", "native runtime", "browser runtime", "client identity", "stale fixture", "unsafe path", "symlink path", "schema", "revision", "dirty", "empty inventory"} {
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
			case "no assertions":
				report.Scenarios[0].Assertions = nil
			case "foreign assertion":
				report.Scenarios[0].Assertions = []string{"A-SC901-001"}
			case "duplicate assertion":
				report.Scenarios[0].Assertions = append(report.Scenarios[0].Assertions, report.Scenarios[0].Assertions[0])
			case "absent assertion":
				report.Scenarios[0].Assertions = []string{"A-SC900-002"}
			case "wrong feature":
				rec.Feature = "other.feature"
			case "wrong requirement":
				rec.Requirements = []string{"TSURI-013"}
			case "evidence revision":
				rec.Runs[1].Revision = strings.Repeat("d", 40)
			case "latest failure":
				rec.Runs = append(rec.Runs, rec.Runs[0])
			case "native runtime":
				rec.Runs[1].Runtimes = rec.Runs[1].Runtimes[1:]
			case "browser runtime":
				rec.Runs[1].Runtimes = rec.Runs[1].Runtimes[:1]
			case "client identity":
				rec.Runs[1].Runtimes[1].ClientSources = ""
			case "stale fixture":
				if err := os.WriteFile(filepath.Join(root, "f.txt"), []byte("changed"), 0644); err != nil {
					t.Fatal(err)
				}
			case "unsafe path":
				report.Scenarios[0].Evidence = "../SC-900.json"
			case "symlink path":
				outside := t.TempDir()
				if err := os.WriteFile(filepath.Join(outside, "SC-900.json"), []byte("{}"), 0644); err != nil {
					t.Fatal(err)
				}
				if err := os.Symlink(outside, filepath.Join(root, "link")); err != nil {
					t.Fatal(err)
				}
				report.Scenarios[0].Evidence = "link/SC-900.json"
			case "schema":
				report.Schema = "planning-only"
			case "revision":
				report.Revision = "abc"
			case "dirty":
				report.Clean = false
			case "empty inventory":
				contracts = nil
			}
			save(t, root, rec)
			if err := ValidateRelease(root, contracts, report); err == nil {
				t.Fatalf("A-SC017-001 accepted %s", mode)
			}
		})
	}
}
