//go:build bdd

package querydriver

import (
	"context"
	"github.com/cucumber/godog"
	"os"
	"strings"
	"testing"
)

// This runner executes the two durable checkpoint steps only, not full SC-029.
func TestFieldCheckpointScenario(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	raw, err := os.ReadFile("../../specs/features/searchable-text.feature")
	if err != nil {
		t.Fatal(err)
	}
	start := strings.Index(string(raw), "    And private field checkpoints")
	end := strings.Index(string(raw), "    And candidate field pages")
	if start < 0 || end <= start {
		t.Fatal("SC029 checkpoint boundaries missing")
	}
	lines := strings.Split(strings.TrimSpace(string(raw[start:end])), "\n")
	if len(lines) != 2 {
		t.Fatalf("checkpoint slice has %d lines want2", len(lines))
	}
	for i := range lines {
		lines[i] = "    Then " + strings.TrimPrefix(strings.TrimSpace(lines[i]), "And ")
	}
	feature := "Feature: Durable field checkpoints\n  @SC029-checkpoint-slice\n  Scenario: SC-029 durable checkpoint and selection slice\n" + strings.Join(lines, "\n") + "\n"
	selected := 0
	suite := godog.TestSuite{Name: "field-checkpoint-slice", ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		InitialiseFieldCheckpoint(ctx)
		ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
	}, Options: &godog.Options{Format: "pretty", Strict: true, TestingT: t, FeatureContents: []godog.Feature{{Name: "SC029-checkpoint-slice.feature", Contents: []byte(feature)}}}}
	if suite.Run() != 0 {
		t.Fatal("SC029 checkpoint slice failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d scenarios want1", selected)
	}
}
