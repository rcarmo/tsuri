//go:build bdd

package querydriver

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/cucumber/godog"
)

// This runner executes the two private snapshot steps, not full SC-029.
func TestFieldSnapshotScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	raw, err := os.ReadFile("../../specs/features/searchable-text.feature")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(raw), "    And independently read private snapshots")
	end := strings.Index(string(raw), "    And canonical posting assembly")
	if start < 0 || end <= start {
		t.Fatal("SC029 snapshot boundaries missing")
	}
	lines := strings.Split(strings.TrimSpace(string(raw[start:end])), "\n")
	if len(lines) != 2 {
		t.Fatalf("snapshot slice has %d lines want2", len(lines))
	}
	lines[0] = "    Then " + strings.TrimPrefix(strings.TrimSpace(lines[0]), "And ")
	selected := 0
	feature := "Feature: Private field snapshots\n  @SC029-snapshot-slice\n  Scenario: SC-029 private snapshot ownership and JSON slice\n" + strings.Join(lines, "\n") + "\n"
	suite := godog.TestSuite{Name: "field-snapshot-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseFieldSnapshot(ctx)
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, FeatureContents: []godog.Feature{{Name: "SC029-snapshot-slice.feature", Contents: []byte(feature)}}}}
	if suite.Run() != 0 {
		t.Fatal("SC029 snapshot slice failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios want1", selected)
	}
}
