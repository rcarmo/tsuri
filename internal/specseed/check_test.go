package specseed

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// Every fixture has both standalone and external entries; the external one
// must be validated, but must not enter standalone counts.
func fixture(t *testing.T) (string, *seed) {
	t.Helper()
	root := t.TempDir()
	doc := &seed{
		Schema: "tsuri-traceability-seed-v1", Status: "planning-only",
		Requirements: []requirement{
			{ID: "TSURI-001", Title: "Standalone", Status: "planned", Scenarios: []string{"SC-001"}, Profile: standalone},
			{ID: "TSURI-002", Title: "External", Status: "planned", Scenarios: []string{"SC-002"}, Profile: external},
		},
		Scenarios: []scenario{
			{ID: "SC-001", Title: "Works", Requirements: []string{"TSURI-001"}, Feature: "specs/features/example.feature", Profile: standalone, Status: "specified-not-implemented", ExecutableTest: json.RawMessage("null"), Evidence: json.RawMessage("null")},
			{ID: "SC-002", Title: "Integrates", Requirements: []string{"TSURI-002"}, Feature: "specs/external/integration.feature", Profile: external, Status: "specified-not-implemented", ExecutableTest: json.RawMessage("null"), Evidence: json.RawMessage("null")},
		},
	}
	write(t, root, "specs/features/example.feature", "Feature: Standalone\n  @TSURI-001 @SC-001\n  Scenario Outline: Works\n    Given a seed\n    Examples:\n      | value |\n")
	write(t, root, "specs/external/integration.feature", "Feature: External\n  @TSURI-002 @SC-002\n  Scenario: Integrates\n    Given a seed\n")
	return root, doc
}

func write(t *testing.T, root, path, text string) {
	t.Helper()
	file := filepath.Join(root, path)
	if err := os.MkdirAll(filepath.Dir(file), 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(file, []byte(text), 0644); err != nil {
		t.Fatal(err)
	}
}
func save(t *testing.T, root string, doc *seed) {
	t.Helper()
	b, err := json.Marshal(doc)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "specs/tsuri-traceability-seed.json", string(b))
}

func TestFeatureCannotEscapeInventory(t *testing.T) {
	root, doc := fixture(t)
	save(t, root, doc)
	write(t, root, "specs/features/operational.feature", "@seed-exempt\nFeature: Operational acceptance\n  @SC-900\n  Scenario: Executable operational fixture\n")
	if _, err := Check(root); err == nil || !strings.Contains(err.Error(), "unindexed") {
		t.Fatalf("unindexed feature must be rejected regardless of its tags: %v", err)
	}
}

func TestCheck(t *testing.T) {
	root, doc := fixture(t)
	save(t, root, doc)
	got, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != (Counts{Requirements: 1, Scenarios: 1, ExternalRequirements: 1, ExternalScenarios: 1}) {
		t.Fatalf("counts: %+v", got)
	}
}

func TestInvalidSeed(t *testing.T) {
	cases := []struct {
		name   string
		change func(*testing.T, string, *seed)
		want   string
	}{
		{"duplicate requirement", func(_ *testing.T, _ string, d *seed) { d.Requirements = append(d.Requirements, d.Requirements[0]) }, "duplicate requirement"},
		{"duplicate scenario", func(_ *testing.T, _ string, d *seed) { d.Scenarios = append(d.Scenarios, d.Scenarios[0]) }, "duplicate scenario"},
		{"duplicate reference", func(_ *testing.T, _ string, d *seed) {
			d.Requirements[0].Scenarios = append(d.Requirements[0].Scenarios, "SC-001")
		}, "duplicate mapping reference"},
		{"missing scenario", func(_ *testing.T, _ string, d *seed) { d.Scenarios = d.Scenarios[1:] }, "invalid or nonreciprocal"},
		{"bad mapping", func(_ *testing.T, _ string, d *seed) { d.Scenarios[0].Requirements = []string{"TSURI-002"} }, "nonreciprocal"},
		{"unknown requirement", func(_ *testing.T, _ string, d *seed) { d.Scenarios[0].Requirements = []string{"TSURI-999"} }, "nonreciprocal"},
		{"wrong title", func(t *testing.T, root string, _ *seed) {
			write(t, root, "specs/features/example.feature", "Feature: X\n @TSURI-001 @SC-001\n Scenario: Not Works\n")
		}, "title mismatch"},
		{"wrong profile", func(_ *testing.T, _ string, d *seed) { d.Scenarios[0].Profile = external }, "mismatched feature path"},
		{"unknown profile", func(_ *testing.T, _ string, d *seed) { d.Scenarios[0].Profile = "other" }, "invalid scenario"},
		{"claimed evidence", func(_ *testing.T, _ string, d *seed) { d.Scenarios[0].Evidence = json.RawMessage(`"passed"`) }, "must be null"},
		{"claimed test", func(_ *testing.T, _ string, d *seed) { d.Scenarios[0].ExecutableTest = json.RawMessage(`"test"`) }, "must be null"},
		{"unindexed scenario", func(t *testing.T, root string, _ *seed) {
			write(t, root, "specs/features/extra.feature", "Feature: X\n @SC-999 @TSURI-001\n Scenario: Extra\n")
		}, "unindexed"},
		{"missing feature header", func(t *testing.T, root string, _ *seed) {
			write(t, root, "specs/features/example.feature", "Feature: X\n")
		}, "missing from feature inventory"},
		{"missing tag", func(t *testing.T, root string, _ *seed) {
			write(t, root, "specs/features/example.feature", "Feature: X\n @SC-001\n Scenario: Works\n")
		}, "missing requirement tag"},
		{"extra tag", func(t *testing.T, root string, _ *seed) {
			write(t, root, "specs/features/example.feature", "Feature: X\n @SC-001 @TSURI-001 @TSURI-999\n Scenario: Works\n")
		}, "unexpected requirement tag"},
		{"traversal", func(_ *testing.T, _ string, d *seed) {
			d.Scenarios[0].Feature = "specs/features/../../../escape.feature"
		}, "unsafe"},
		{"wrong schema", func(_ *testing.T, _ string, d *seed) { d.Status = "verified" }, "planning-only"},
		{"wrong requirement status", func(_ *testing.T, _ string, d *seed) { d.Requirements[0].Status = "verified" }, "invalid requirement"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			root, doc := fixture(t)
			tc.change(t, root, doc)
			save(t, root, doc)
			_, err := Check(root)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("expected %q, got %v", tc.want, err)
			}
		})
	}
}

func TestRejectTrailingJSON(t *testing.T) {
	root, doc := fixture(t)
	save(t, root, doc)
	path := filepath.Join(root, "specs/tsuri-traceability-seed.json")
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	write(t, root, "specs/tsuri-traceability-seed.json", string(b)+"\n{}")
	if _, err := Check(root); err == nil || !strings.Contains(err.Error(), "trailing data") {
		t.Fatalf("expected trailing data error, got %v", err)
	}
}

func TestRejectEmptyInventory(t *testing.T) {
	root, doc := fixture(t)
	doc.Requirements = nil
	doc.Scenarios = nil
	save(t, root, doc)
	if _, err := Check(root); err == nil || !strings.Contains(err.Error(), "empty") {
		t.Fatalf("expected empty inventory error, got %v", err)
	}
}

func TestRealSeed(t *testing.T) {
	root := filepath.Join("..", "..")
	got, err := Check(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != (Counts{Requirements: 13, Scenarios: 34, ExternalRequirements: 1, ExternalScenarios: 1}) {
		t.Fatalf("counts: %+v", got)
	}
}
