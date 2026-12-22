//go:build bdd && clientcheck

package bdd

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/cucumber/godog"
)

// TestClientScenarios exercises the browser contracts without unrelated root
// drivers. The complete BDD and release suites remain separate gates.
func TestClientScenarios(t *testing.T) {
	count := 0
	required := map[string]bool{"@SC-003": false, "@SC-004": false, "@SC-006": false, "@SC-022": false, "@SC-028": false, "@SC-082": false}
	suite := godog.TestSuite{Name: "browser-client", Options: &godog.Options{Format: "pretty", Paths: []string{filepath.Join("..", "..", "specs", "features")}, Tags: "@SC-003,@SC-004,@SC-006,@SC-022,@SC-028,@SC-082", Strict: true, TestingT: t}, ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Before(func(c context.Context, s *godog.Scenario) (context.Context, error) {
			count++
			for _, tag := range s.Tags {
				if _, ok := required[tag.Name]; ok {
					required[tag.Name] = true
				}
			}
			return c, nil
		})
		initializeBrowserSteps(ctx, filepath.Join("..", ".."))
		initializeHotBrowserSteps(ctx)
	}}
	defer stopBrowser()
	if suite.Run() != 0 {
		t.Fatal("browser client scenarios failed")
	}
	if count == 0 {
		t.Fatal("no browser client scenario executed")
	}
	for tag, seen := range required {
		if !seen {
			t.Errorf("browser client scenario %s did not execute", tag)
		}
	}
}
