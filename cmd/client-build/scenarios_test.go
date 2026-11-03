package main

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestBuildScenarios(t *testing.T) {
	pipeline := false
	suite := godog.TestSuite{Name: "client-build", Options: &godog.Options{Format: "progress", Paths: []string{"specs"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^I exercise the client build with controlled TinyGo and Binaryen commands and inherited race flags$`, func() error {
			pipeline = t.Run("pipeline", TestBuildTinyGoPipeline)
			if !pipeline {
				return fmt.Errorf("A-SC001-002 TinyGo pipeline failed")
			}
			return nil
		})
		s.Step(`^it uses the scheduler-free optimised TinyGo pipeline and records both toolchains$`, func() error {
			if !pipeline {
				return fmt.Errorf("pipeline assertions did not execute")
			}
			return nil
		})
		s.Step(`^a failed compiler or optimiser leaves distribution assets unchanged$`, func() error {
			if !t.Run("tool-failures", TestBuildToolFailurePreservesAssets) {
				return fmt.Errorf("A-SC001-002 failed build changed assets")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("client build scenarios failed")
	}
}
