// Package evidence checks active scenario evidence records in tests/evidence.
// A record links a scenario to failing and passing runs at exact revisions.
// It does not run scenarios; make bdd does.
package evidence

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

const schema = "tsuri-evidence-v1"

// Record is the evidence for one scenario.
type Record struct {
	Schema       string   `json:"schema"`
	Scenario     string   `json:"scenario"`
	Requirements []string `json:"requirements"`
	Feature      string   `json:"feature"`
	Runs         []Run    `json:"runs"`
}

// Run is one recorded scenario execution.
type Run struct {
	Result      string            `json:"result"`
	Revision    string            `json:"revision"`
	Clean       bool              `json:"clean"`
	Command     string            `json:"command"`
	ExitCode    int               `json:"exit_code"`
	Environment Environment       `json:"environment"`
	Fixtures    map[string]string `json:"fixtures"`
	Assertions  map[string]string `json:"assertions"`
	Steps       Steps             `json:"steps"`
	Note        string            `json:"note"`
	Runtimes    []Runtime         `json:"runtimes,omitempty"`
}

// Environment identifies the toolchain and runner of a run.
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

// Steps counts step results reported by the runner.
type Steps struct {
	Passed    int `json:"passed"`
	Failed    int `json:"failed"`
	Skipped   int `json:"skipped"`
	Undefined int `json:"undefined"`
	Pending   int `json:"pending"`
}

var (
	revisionPattern  = regexp.MustCompile(`^[0-9a-f]{40}$`)
	digestPattern    = regexp.MustCompile(`^[0-9a-f]{64}$`)
	assertionPattern = regexp.MustCompile(`^A-SC[0-9]{3}-[0-9]{3}$`)
)

// Load reads and checks one record. root is the repository root.
// The latest passing run's fixture digests must match the files under root.
func Load(root, path string) (Record, error) {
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
	if rec.Schema != schema {
		return rec, fmt.Errorf("%s: schema must be %s", path, schema)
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
		if err := checkRun(rec.Scenario, run); err != nil {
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
	for file, want := range green.Fixtures {
		got, err := digest(filepath.Join(root, file))
		if err != nil {
			return rec, fmt.Errorf("%s: %w", path, err)
		}
		if got != want {
			return rec, fmt.Errorf("%s: stale evidence: %s digest changed since %s", path, file, green.Revision[:12])
		}
	}
	return rec, nil
}

func checkRun(scenario string, run *Run) error {
	if !revisionPattern.MatchString(run.Revision) || !run.Clean {
		return fmt.Errorf("revision must be a full commit hash from a clean tree")
	}
	if run.Command == "" || run.Environment.OSArch == "" || run.Environment.Go == "" || run.Environment.Runner == "" {
		return fmt.Errorf("command and environment are required")
	}
	if len(run.Fixtures) == 0 || len(run.Assertions) == 0 {
		return fmt.Errorf("fixtures and assertions are required")
	}
	for file, sum := range run.Fixtures {
		if !filepath.IsLocal(file) || !digestPattern.MatchString(sum) {
			return fmt.Errorf("invalid fixture entry %q", file)
		}
	}
	prefix := "A-" + strings.ReplaceAll(scenario, "-", "") + "-"
	for id, status := range run.Assertions {
		if !assertionPattern.MatchString(id) || !strings.HasPrefix(id, prefix) {
			return fmt.Errorf("assertion %s does not belong to %s", id, scenario)
		}
		if status != "passed" && status != "failed" && status != "skipped" {
			return fmt.Errorf("assertion %s has invalid status %q", id, status)
		}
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
		for id, status := range run.Assertions {
			if status != "passed" {
				return fmt.Errorf("passed run has assertion %s %s", id, status)
			}
		}
	case "failed":
		// A meaningful red run fails an assertion, not an undefined step.
		if run.ExitCode == 0 || s.Failed <= 0 || s.Undefined != 0 || s.Pending != 0 {
			return fmt.Errorf("failed run needs a failed step and no undefined or pending steps")
		}
		failed := false
		for _, status := range run.Assertions {
			failed = failed || status == "failed"
		}
		if !failed {
			return fmt.Errorf("failed run names no failed assertion")
		}
	default:
		return fmt.Errorf("result must be passed or failed")
	}
	return nil
}

func digest(path string) (string, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:]), nil
}

// LoadAll checks every record in root/tests/evidence.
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
