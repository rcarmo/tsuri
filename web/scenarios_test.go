package web

import (
	"context"
	"fmt"
	"github.com/cucumber/godog"
	"testing"
)

func TestHTTPScenarios(t *testing.T) {
	asserted := false
	done := func() error {
		if !asserted {
			return fmt.Errorf("HTTP assertions did not execute")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "static-transport", Options: &godog.Options{Format: "progress", Paths: []string{"specs"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Before(func(ctx context.Context, _ *godog.Scenario) (context.Context, error) {
			asserted = false
			return ctx, nil
		})
		s.Step(`^the handler serves a canonical generation's file classes$`, func() error { asserted = t.Run("handler", TestHandler); return done() })
		s.Step(`^the head revalidates and binary files retain their bytes and media type$`, done)
		s.Step(`^the HTTP fetcher reads exact oversized missing and invalid paths$`, func() error { asserted = t.Run("fetcher", TestFetcher); return done() })
		s.Step(`^bounded reads preserve typed size failures without following unsafe paths$`, done)
	}}
	if suite.Run() != 0 {
		t.Fatal("HTTP scenarios failed")
	}
}
