// Package evidence validates scenario execution records and release reports.
package evidence

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const Schema = "tsuri-evidence-v2"

// Record is the execution history for one scenario.
type Record struct {
	Schema       string   `json:"schema"`
	Scenario     string   `json:"scenario"`
	Requirements []string `json:"requirements"`
	Feature      string   `json:"feature"`
	Runs         []Run    `json:"runs"`
}

// Run records one scenario execution without per-file hash maps.
type Run struct {
	Result      string      `json:"result"`
	Revision    string      `json:"revision"`
	Clean       bool        `json:"clean"`
	Command     string      `json:"command"`
	ExitCode    int         `json:"exit_code"`
	Environment Environment `json:"environment"`
	Steps       Steps       `json:"steps"`
	Note        string      `json:"note,omitempty"`
	Runtimes    []Runtime   `json:"runtimes,omitempty"`
}

// Environment identifies the toolchain and runner of an execution.
type Environment struct {
	OSArch string `json:"os_arch"`
	Go     string `json:"go"`
	Runner string `json:"runner"`
}

// Runtime identifies actual scenario execution, separately from compilation.
type Runtime struct {
	Name          string `json:"name"`
	Version       string `json:"version"`
	ClientBuildID string `json:"client_build_id,omitempty"`
	ClientSources string `json:"client_sources,omitempty"`
}

// Steps counts step or test results reported by the runner.
type Steps struct {
	Passed    int `json:"passed"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`
	Undefined int `json:"undefined"`
	Pending   int `json:"pending"`
}

var (
	revisionPattern = regexp.MustCompile(`^[0-9a-f]{40}$`)
	digestPattern   = regexp.MustCompile(`^[0-9a-f]{64}$`)
	scenarioPattern = regexp.MustCompile(`^SC-[0-9]{3,}$`)
)

// Load reads and checks one scenario record.
func Load(_ string, path string) (Record, error) {
	var rec Record
	b, err := os.ReadFile(path)
	if err != nil {
		return rec, err
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&rec); err != nil {
		return rec, fmt.Errorf("%s: %w", path, err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return rec, fmt.Errorf("%s: trailing data", path)
	}
	if rec.Schema != Schema {
		return rec, fmt.Errorf("%s: schema must be %s", path, Schema)
	}
	if !scenarioPattern.MatchString(rec.Scenario) {
		return rec, fmt.Errorf("%s: invalid scenario ID %q", path, rec.Scenario)
	}
	if want := rec.Scenario + ".json"; filepath.Base(path) != want {
		return rec, fmt.Errorf("%s: file name must be %s", path, want)
	}
	if len(rec.Requirements) == 0 || rec.Feature == "" {
		return rec, fmt.Errorf("%s: requirements and feature are required", path)
	}
	var red, green *Run
	for i := range rec.Runs {
		run := &rec.Runs[i]
		if err := checkRun(run); err != nil {
			return rec, fmt.Errorf("%s: run %d: %w", path, i, err)
		}
		switch run.Result {
		case "failed":
			if green == nil && red == nil {
				red = run
			}
		case "passed":
			green = run
		}
	}
	if red == nil || green == nil {
		return rec, fmt.Errorf("%s: need a failed run before a passed run", path)
	}
	return rec, nil
}

func validEnvironment(env Environment) bool {
	return strings.TrimSpace(env.OSArch) != "" && strings.TrimSpace(env.Go) != "" && strings.TrimSpace(env.Runner) != ""
}

func checkRun(run *Run) error {
	if !revisionPattern.MatchString(run.Revision) || !run.Clean {
		return fmt.Errorf("revision must be a full commit hash from a clean tree")
	}
	if strings.TrimSpace(run.Command) == "" || !validEnvironment(run.Environment) {
		return fmt.Errorf("command and toolchain environment are required")
	}
	s := run.Steps
	if s.Passed < 0 || s.Failed < 0 || s.Skipped < 0 || s.Undefined < 0 || s.Pending < 0 {
		return fmt.Errorf("step counts must be non-negative")
	}
	switch run.Result {
	case "passed":
		if run.ExitCode != 0 || !passedSteps(s) {
			return fmt.Errorf("passed run needs exit 0 and only passed steps")
		}
	case "failed":
		if run.ExitCode == 0 || s.Failed <= 0 || s.Undefined != 0 || s.Pending != 0 {
			return fmt.Errorf("failed run needs exit != 0, a failed step and no undefined or pending steps")
		}
	default:
		return fmt.Errorf("result must be passed or failed")
	}
	return nil
}

// LoadAll checks every optional record in root/tests/evidence.
func LoadAll(root string) ([]Record, error) {
	paths, err := filepath.Glob(filepath.Join(root, "tests", "evidence", "*.json"))
	if err != nil {
		return nil, err
	}
	var out []Record
	for _, p := range paths {
		rec, err := Load(root, p)
		if err != nil {
			return nil, err
		}
		out = append(out, rec)
	}
	return out, nil
}
