package index

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

// SC-027 collection assembly only; filtering, facets and sorting need the engine.
func TestFilterAssemblyScenarios(t *testing.T) {
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("filter assembly assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("filter assembly assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "filter-assembly", Options: &godog.Options{Format: "progress", Paths: []string{"specs/filters.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^unordered assigned documents with overlapping filter sets$`, func() error { passed = false; return run("members", TestBuildFiltersCanonical) })
		s.Step(`^the filter collection is assembled$`, verified)
		s.Step(`^keys and member deltas are canonical and counts are distinct documents$`, verified)
		s.Step(`^permutations preserve bytes without mutating caller maps$`, func() error { return run("ownership", TestBuildFiltersConcurrent) })
		s.Step(`^a member body exactly at the inline limit$`, func() error { passed = false; return run("boundary", TestBuildFiltersInlineBoundary) })
		s.Step(`^one member is added$`, verified)
		s.Step(`^only the larger body references a contextual members tree$`, verified)
		s.Step(`^invalid names and document IDs cannot produce a partial closure$`, func() error { return run("validation", TestBuildFiltersValidation) })
	}}
	if suite.Run() != 0 {
		t.Fatal("filter assembly scenarios failed")
	}
}
