package specseed

import (
	"context"
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestInventoryScenarios(t *testing.T) {
	asserted := false
	suite := godog.TestSuite{Name: "release-inventory", Options: &godog.Options{Format: "progress", Paths: []string{"specs"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			asserted = false
			return ctx, nil
		})
		s.Step(`^a release feature marks an unindexed scenario seed-exempt$`, func() error {
			asserted = t.Run("no-exemption", TestFeatureCannotEscapeInventory)
			if !asserted {
				return fmt.Errorf("A-SC017-001 inventory accepted an unindexed scenario")
			}
			return nil
		})
		s.Step(`^a release driver declaring a named assertion failure$`, func() {})
		s.Step(`^the driver failure inventory is checked$`, func() error {
			failures := t.Run("driver-failures", TestInventoryDriverFailures)
			links := t.Run("driver-links", TestInventoryDriverSymlink)
			aliases := t.Run("driver-aliases", TestInventoryDriverAliases)
			asserted = failures && links && aliases
			if !asserted {
				return fmt.Errorf("A-SC017-001 inventory accepted an unindexed driver failure")
			}
			return nil
		})
		s.Step(`^unindexed failures cannot contribute release evidence$`, func() error {
			if !asserted {
				return fmt.Errorf("A-SC017-001 driver assertions did not execute")
			}
			return nil
		})
		s.Step(`^inventory validation rejects the unindexed scenario$`, func() error {
			if !asserted {
				return fmt.Errorf("inventory assertions did not execute")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("inventory scenarios failed")
	}
}
