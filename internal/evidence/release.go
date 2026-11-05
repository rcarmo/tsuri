package evidence

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/internal/specseed"
)

// ReleaseReport links actual scenario and suite receipts to one source revision.
type ReleaseReport struct {
	Schema    string            `json:"schema"`
	Revision  string            `json:"revision"`
	Clean     bool              `json:"clean"`
	Scenarios []ScenarioReceipt `json:"scenarios"`
	Suites    []SuiteReceipt    `json:"suites"`
}

type ScenarioReceipt struct {
	ID         string   `json:"id"`
	Evidence   string   `json:"evidence"`
	Assertions []string `json:"assertions"`
}

type SuiteReceipt struct {
	Name        string      `json:"name"`
	Revision    string      `json:"revision"`
	Clean       bool        `json:"clean"`
	Command     string      `json:"command"`
	Environment Environment `json:"environment"`
	ExitCode    int         `json:"exit_code"`
	Steps       Steps       `json:"steps"`
	Verdict     string      `json:"verdict"`
}

// CheckRelease validates a report against the checked standalone inventory.
func CheckRelease(root, path string) error {
	contracts, err := specseed.Inventory(root)
	if err != nil {
		return err
	}
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	var report ReleaseReport
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&report); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("release report: trailing data")
	}
	return ValidateRelease(root, contracts, report)
}

// ValidateRelease checks a decoded report. Call CheckRelease for repository use.
func ValidateRelease(root string, contracts []specseed.ScenarioContract, report ReleaseReport) error {
	if report.Schema != "tsuri-release-report-v1" || !revisionPattern.MatchString(report.Revision) || !report.Clean {
		return fmt.Errorf("release report needs its schema and a full clean revision")
	}
	if len(contracts) == 0 || len(report.Scenarios) != len(contracts) {
		return fmt.Errorf("release report has incomplete scenario inventory")
	}
	inventory := map[string]specseed.ScenarioContract{}
	for _, c := range contracts {
		if c.ID == "" || c.Feature == "" || len(c.Requirements) == 0 {
			return fmt.Errorf("invalid release contract %q", c.ID)
		}
		if len(c.Assertions) == 0 {
			return fmt.Errorf("missing required assertion contract for %s", c.ID)
		}
		seenAssertions := map[string]bool{}
		prefix := "A-" + strings.ReplaceAll(c.ID, "-", "") + "-"
		for _, id := range c.Assertions {
			if seenAssertions[id] || !assertionPattern.MatchString(id) || !strings.HasPrefix(id, prefix) {
				return fmt.Errorf("invalid required assertion %q for %s", id, c.ID)
			}
			seenAssertions[id] = true
		}
		if _, ok := inventory[c.ID]; ok {
			return fmt.Errorf("duplicate release contract %s", c.ID)
		}
		inventory[c.ID] = c
	}
	seen := map[string]bool{}
	for _, receipt := range report.Scenarios {
		contract, ok := inventory[receipt.ID]
		if !ok || seen[receipt.ID] {
			return fmt.Errorf("unexpected or duplicate scenario %s", receipt.ID)
		}
		seen[receipt.ID] = true
		if !sameIDs(receipt.Assertions, contract.Assertions) {
			return fmt.Errorf("%s assertions do not match the independent contract", receipt.ID)
		}
		path, err := containedPath(root, receipt.Evidence)
		if err != nil {
			return err
		}
		record, err := Load(root, path)
		if err != nil {
			return err
		}
		if record.Scenario != receipt.ID || record.Feature != contract.Feature || !sameIDs(record.Requirements, contract.Requirements) {
			return fmt.Errorf("%s evidence does not match its requirement/feature contract", receipt.ID)
		}
		var latest *Run
		if len(record.Runs) > 0 {
			latest = &record.Runs[len(record.Runs)-1]
		}
		if latest == nil || latest.Result != "passed" || latest.Revision != report.Revision || !latest.Clean || !passedSteps(latest.Steps) {
			return fmt.Errorf("%s has no passing evidence at release revision", receipt.ID)
		}
		for fixture, want := range latest.Fixtures {
			path, err := containedPath(root, fixture)
			if err != nil {
				return err
			}
			// At the release revision the recorded inputs must still match.
			if got, err := digest(path); err != nil || got != want {
				return fmt.Errorf("%s stale evidence: %s differs from the release tree", receipt.ID, fixture)
			}
		}
		if len(receipt.Assertions) == 0 || len(receipt.Assertions) != len(latest.Assertions) {
			return fmt.Errorf("%s missing assertion inventory", receipt.ID)
		}
		assertions := map[string]bool{}
		for _, id := range receipt.Assertions {
			if assertions[id] || latest.Assertions[id] != "passed" {
				return fmt.Errorf("%s missing, duplicate or failed assertion %s", receipt.ID, id)
			}
			assertions[id] = true
		}
		if err := requiredRuntimes(contract, latest.Runtimes); err != nil {
			return err
		}
	}
	required := map[string]bool{}
	for _, name := range []string{"check", "bdd", "browser", "differential", "fuzz", "cross-build", "assets", "bench-browser"} {
		required[name] = true
	}
	if len(report.Suites) != len(required) {
		return fmt.Errorf("release report missing suite receipts")
	}
	for _, receipt := range report.Suites {
		if !required[receipt.Name] {
			return fmt.Errorf("unexpected or duplicate suite %s", receipt.Name)
		}
		delete(required, receipt.Name)
		if receipt.Revision != report.Revision || !receipt.Clean || strings.TrimSpace(receipt.Command) == "" ||
			strings.TrimSpace(receipt.Environment.OSArch) == "" || strings.TrimSpace(receipt.Environment.Go) == "" || strings.TrimSpace(receipt.Environment.Runner) == "" ||
			receipt.ExitCode != 0 || !passedSteps(receipt.Steps) || receipt.Verdict != "pass" {
			return fmt.Errorf("suite %s lacks passing execution at release revision", receipt.Name)
		}
	}
	return nil
}

func passedSteps(s Steps) bool {
	return s.Passed > 0 && s.Failed == 0 && s.Skipped == 0 && s.Undefined == 0 && s.Pending == 0
}

func containedPath(root, path string) (string, error) {
	if !filepath.IsLocal(path) || strings.Contains(path, "\\") || filepath.ToSlash(filepath.Clean(path)) != path {
		return "", fmt.Errorf("unsafe evidence path %q", path)
	}
	base, err := filepath.EvalSymlinks(root)
	if err != nil {
		return "", err
	}
	base, err = filepath.Abs(base)
	if err != nil {
		return "", err
	}
	resolved, err := filepath.EvalSymlinks(filepath.Join(base, path))
	if err != nil {
		return "", err
	}
	rel, err := filepath.Rel(base, resolved)
	if err != nil || !filepath.IsLocal(rel) {
		return "", fmt.Errorf("evidence path escapes root: %q", path)
	}
	return resolved, nil
}

func sameIDs(a, b []string) bool {
	if len(a) != len(b) {
		return false
	}
	a, b = slices.Clone(a), slices.Clone(b)
	slices.Sort(a)
	slices.Sort(b)
	for i := range a {
		if a[i] == "" || (i > 0 && a[i] == a[i-1]) {
			return false
		}
	}
	return slices.Equal(a, b)
}

var clientIDPattern = regexp.MustCompile(`^[0-9a-f]{16}$`)

func requiredRuntimes(contract specseed.ScenarioContract, runtimes []Runtime) error {
	seen := map[string]bool{}
	for _, runtime := range runtimes {
		if (runtime.Name != "native" && runtime.Name != "browser") || seen[runtime.Name] || strings.TrimSpace(runtime.Version) == "" {
			return fmt.Errorf("%s invalid or duplicate runtime", contract.ID)
		}
		if runtime.Name == "browser" && (!clientIDPattern.MatchString(runtime.ClientBuildID) || !digestPattern.MatchString(runtime.ClientSources)) {
			return fmt.Errorf("%s browser runtime lacks client identity", contract.ID)
		}
		seen[runtime.Name] = true
	}
	if (contract.Native && !seen["native"]) || (contract.Browser && !seen["browser"]) {
		return fmt.Errorf("%s missing required runtime evidence", contract.ID)
	}
	return nil
}
