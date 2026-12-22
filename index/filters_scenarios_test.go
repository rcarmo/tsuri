package index

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

// SC-027 collection assembly only; filtering, facets and sorting need the engine.
func TestFilterAssemblyScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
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
		s.Step(`^a published filter collection and previous sets for changed IDs$`, func() error { passed = false; return nil })
		s.Step(`^replacements and removals edit the affected field-value pairs$`, func() error { return run("edit-rebuild", TestEditFiltersRebuildAndReleases) })
		s.Step(`^filter roots and descriptor releases equal a complete rebuild$`, verified)
		s.Step(`^published members at the inline byte limit$`, func() error { passed = false; return nil })
		s.Step(`^one member is added and removed incrementally$`, func() error { return run("edit-inline", TestEditFiltersInlineTransitions) })
		s.Step(`^both member representation transitions equal a complete rebuild$`, verified)
		s.Step(`^a large published common member set$`, func() error { passed = false; return nil })
		s.Step(`^a distant assigned member is removed$`, func() error { return run("edit-locality", TestEditFiltersBoundedCommonSet) })
		s.Step(`^unrelated member chunks are neither fetched nor rewritten$`, verified)
	}}
	if suite.Run() != 0 {
		t.Fatal("filter assembly scenarios failed")
	}
}
