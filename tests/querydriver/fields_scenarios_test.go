//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// TestFieldInputScenario executes the first thirteen root steps only. The rest
// of SC-029 has separate incremental, storage and allocation acceptance.
func TestFieldInputScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	raw, err := os.ReadFile("../../specs/features/searchable-text.feature")
	if err != nil {
		t.Fatal(err)
	}
	prefix := strings.SplitN(string(raw), "    And private field checkpoints", 2)
	if len(prefix) != 2 {
		t.Fatal("SC-029 slice boundary missing")
	}
	lines := strings.Split(strings.TrimSpace(prefix[0]), "\n")
	if len(lines) != 16 {
		t.Fatalf("root slice has %d lines, want16", len(lines))
	}
	lines[1] = "  @SC029-input-slice"
	lines[2] = "  Scenario: SC-029 input and canonical field emission slice"
	selected := 0
	suite := godog.TestSuite{Name: "canonical-field-inputs", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseFields(ctx)
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, FeatureContents: []godog.Feature{{Name: "SC029-input-slice.feature", Contents: []byte(strings.Join(lines, "\n") + "\n")}}}}
	if suite.Run() != 0 {
		t.Fatal("SC-029 input slice failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios, want1", selected)
	}
}
