package specseed

import (
	"encoding/json"
	"os"
	"path/filepath"
)

// ScenarioContract is a standalone scenario's release inventory entry.
type ScenarioContract struct {
	ID           string
	Feature      string
	Requirements []string
	Native       bool
	Browser      bool
}

// Inventory returns checked standalone scenario identities and required runtimes.
// It does not turn planning status into acceptance.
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
		out = append(out, ScenarioContract{
			ID:           s.ID,
			Feature:      s.Feature,
			Requirements: append([]string(nil), s.Requirements...),
			Native:       tags["native"],
			Browser:      tags["browser"] || s.ID == "SC-001" || s.ID == "SC-016" || s.ID == "SC-022",
		})
	}
	return out, nil
}
