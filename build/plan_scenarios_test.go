package build

import (
	"fmt"
	"github.com/cucumber/godog"
	"testing"
)

func TestSavedPlanScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	verified := false
	done := func() error {
		if !verified {
			return fmt.Errorf("saved-plan assertion was not executed")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "saved-plan", Options: &godog.Options{Format: "progress", Paths: []string{"specs/plan.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a prepared candidate and its immutable additions$`, func() { verified = false })
		for _, step := range []struct {
			expression, name string
			test             func(*testing.T)
		}{
			{`^its canonical plan is decoded against the matching private store$`, "round-trip", TestSavedPlanRoundTrip},
			{`^its parent or candidate snapshot is replaced$`, "snapshots", TestSavedPlanSnapshots},
			{`^a snapshot is replaced and an old immutable read fails$`, "stale-read", TestSavedPlanStaleReadFailure},
			{`^malformed plan JSON or damaged additions are supplied$`, "validation", TestSavedPlanValidation},
			{`^its handoff is saved replaced and conditionally consumed$`, "save", TestSavedPlanSaveAndConsume},
			{`^saving fails at each filesystem durability boundary$`, "durability", TestSavedPlanSaveFaultBoundaries},
		} {
			s.Step(step.expression, func() error { verified = t.Run(step.name, step.test); return done() })
		}
		for _, expression := range []string{`^the restored plan has the same output and owns its mutable data$`, `^reopening writes no private or public file$`, `^reopening rejects the saved plan with conflict$`, `^reopening reports conflict rather than corrupt_state$`, `^malformed input is invalid_plan and damaged additions are corrupt_state$`, `^only a matching snapshot can save or consume the handoff$`, `^reopening sees either the complete previous or complete next handoff$`} {
			s.Step(expression, done)
		}
	}}
	if suite.Run() != 0 {
		t.Fatal("saved-plan scenarios failed")
	}
}
