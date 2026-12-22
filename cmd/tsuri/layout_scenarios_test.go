package main

import (
	"context"
	"fmt"
	"github.com/cucumber/godog"
	"testing"
)

func TestLayoutScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	asserted := false
	done := func() error {
		if !asserted {
			return fmt.Errorf("CLI assertions did not execute")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "layout-cli", Options: &godog.Options{Format: "progress", Paths: []string{"specs"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			asserted = false
			return ctx, nil
		})
		for _, step := range []struct {
			expression, name string
			test             func(*testing.T)
		}{
			{`^the CLI prepares then publishes a canonical generation$`, "handoff", TestLayoutPreparePublish},
			{`^complete updates replace a site and an unchanged update is repeated$`, "updates", TestLayoutUpdateNoopAndComplete},
			{`^a dry update changes an existing input$`, "dry", TestLayoutDryUpdate},
			{`^a saved CLI plan is replaced before publication$`, "conflict", TestLayoutSavedCandidateConflict},
			{`^the CLI checks queries and exports a canonical generation$`, "consumers", TestLayoutConsumers},
			{`^an unverified publication is recovered or rolled back$`, "lifecycle", TestLayoutRecoverAndRollback},
			{`^the CLI plans and applies collection with retained pins$`, "gc", TestLayoutGCPolicyAndPins},
			{`^a complete scan cannot read a live subtree$`, "unreadable", TestLayoutUnreadableCompletePreservesSnapshots},
			{`^strict records contain duplicate null-extra or invalid UTF-8 properties$`, "records", TestRecords},
		} {
			s.Step(step.expression, func() error { asserted = t.Run(step.name, step.test); return done() })
		}
		for _, expression := range []string{`^its plan is durable and its verified receipt is committed$`, `^absent sources are removed and the no-op writes nothing$`, `^the candidate is checked only in disposable scratch$`, `^publication reports conflict without creating a host$`, `^trace paths and lazy results belong to its verified public closure$`, `^only recovery can commit the verified candidate$`, `^collection validates policy and pin identity before mutation$`, `^private public and saved preparation bytes remain unchanged$`, `^malformed input reports invalid_records with its physical line number$`} {
			s.Step(expression, done)
		}
	}}
	if suite.Run() != 0 {
		t.Fatal("CLI scenarios failed")
	}
}
