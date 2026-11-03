package specseed

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// ScenarioContract is a standalone scenario's release inventory entry.
type ScenarioContract struct {
	ID           string
	Feature      string
	Requirements []string
	Assertions   []string
	Native       bool
	Browser      bool
}

// Inventory returns checked scenario identities, required assertions and runtimes.
// It does not turn planning status or an assertion catalogue into acceptance.
func Inventory(root string) ([]ScenarioContract, error) {
	if _, err := Check(root); err != nil {
		return nil, err
	}
	b, err := os.ReadFile(filepath.Join(root, "specs", "tsuri-traceability-seed.json"))
	if err != nil {
		return nil, err
	}
	var doc seed
	if err := json.Unmarshal(b, &doc); err != nil {
		return nil, err
	}
	var out []ScenarioContract
	for _, s := range doc.Scenarios {
		if s.Profile == external {
			continue
		}
		features, err := scanFeature(filepath.Join(root, s.Feature))
		if err != nil {
			return nil, err
		}
		tags := features[s.ID].tags
		out = append(out, ScenarioContract{ID: s.ID, Feature: s.Feature, Requirements: append([]string(nil), s.Requirements...), Native: tags["native"], Browser: tags["browser"] || s.ID == "SC-001" || s.ID == "SC-016" || s.ID == "SC-022"})
	}
	if err := loadAssertions(root, out); err != nil {
		return nil, err
	}
	if err := checkDriverAssertions(root, out); err != nil {
		return nil, err
	}
	return out, nil
}

func loadAssertions(root string, contracts []ScenarioContract) error {
	b, err := os.ReadFile(filepath.Join(root, "specs", "tsuri-release-assertions.json"))
	if err != nil {
		return err
	}
	var doc struct {
		Schema    string `json:"schema"`
		Scenarios []struct {
			ID         string   `json:"id"`
			Assertions []string `json:"assertions"`
		} `json:"scenarios"`
	}
	dec := json.NewDecoder(strings.NewReader(string(b)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&doc); err != nil {
		return err
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return fmt.Errorf("assertion inventory: trailing data")
	}
	if doc.Schema != "tsuri-release-assertions-v1" || len(doc.Scenarios) != len(contracts) {
		return fmt.Errorf("assertion inventory: invalid schema or scenario count")
	}
	byID := make(map[string]*ScenarioContract, len(contracts))
	for i := range contracts {
		byID[contracts[i].ID] = &contracts[i]
	}
	pattern := regexp.MustCompile(`^A-SC[0-9]{3}-[0-9]{3}$`)
	for _, entry := range doc.Scenarios {
		contract, ok := byID[entry.ID]
		if !ok || len(entry.Assertions) == 0 {
			return fmt.Errorf("assertion inventory: unexpected, duplicate or empty scenario %s", entry.ID)
		}
		delete(byID, entry.ID)
		seen := map[string]bool{}
		prefix := "A-" + strings.ReplaceAll(entry.ID, "-", "") + "-"
		for _, id := range entry.Assertions {
			if seen[id] || !pattern.MatchString(id) || !strings.HasPrefix(id, prefix) {
				return fmt.Errorf("assertion inventory: invalid or duplicate assertion %q for %s", id, entry.ID)
			}
			seen[id] = true
		}
		contract.Assertions = append([]string(nil), entry.Assertions...)
	}
	return nil
}
