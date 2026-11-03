package format

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

// These scenarios run against the staged codec without changing the integrated
// feature suite. M9 installs the scenario and assertion drivers together.
func TestSC025Scenarios(t *testing.T) {
	var passed bool
	suite := godog.TestSuite{Name: "object-codec", Options: &godog.Options{Format: "progress", Paths: []string{"specs/codec.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^independently encoded fixtures for every object kind$`, func() error { passed = false; _ = goldens(t); return nil })
		s.Step(`^the codec is exercised against "([^"]+)"$`, func(contract string) error {
			tests := map[string]func(*testing.T){"independent fixtures": TestSC025IndependentGoldens, "invalid records": func(t *testing.T) { TestSC025EncodeRejectsInvalid(t); TestSC025ValidationMatrix(t) }, "concurrent ownership": TestSC025CodecOwnership}
			check, ok := tests[contract]
			if !ok {
				return fmt.Errorf("unknown codec contract %q", contract)
			}
			passed = t.Run(contract, check)
			return nil
		})
		s.Step(`^every reviewed codec assertion holds$`, func() error {
			if !passed {
				return fmt.Errorf("codec assertions failed")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("SC-025 codec scenarios failed")
	}
}
