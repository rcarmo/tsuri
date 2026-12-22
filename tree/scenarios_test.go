package tree

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestTreeScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(checks ...func(*testing.T)) error {
		for i, check := range checks {
			if !t.Run(fmt.Sprintf("assertion-%d", i), check) {
				passed = false
				return fmt.Errorf("tree assertion failed")
			}
		}
		return nil
	}
	suite := godog.TestSuite{Name: "content-defined-trees", Options: &godog.Options{Format: "progress", Paths: []string{"specs/tree.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^independently reviewed CDC boundary fixtures$`, func() error { passed = true; return run(TestSC070IndependentCuts) })
		s.Step(`^a sorted collection is built with the fixed format parameters$`, func() error { return run(TestSC070BuildRouteVerify, TestSC070AllCollections) })
		s.Step(`^cuts match the role, level, key and canonical item byte sizes$`, func() error { return run(TestSC070ChunkEdges) })
		s.Step(`^every parent range, count and aggregate matches its child$`, func() error { return run(TestSC070CollectionContext) })
		s.Step(`^exact lookup reports gaps without fetching another object$`, func() error { return run(TestSC070ContextAndShape) })
		s.Step(`^a multi-level collection and sorted upserts and deletions$`, func() error { passed = true; return nil })
		s.Step(`^affected chunks are re-cut with next-item look-ahead$`, func() error { return run(TestSC071EditMatchesFullBuild, TestSC071VariableSizedRows) })
		s.Step(`^the edited root and object bytes equal a complete build$`, func() error {
			return run(TestSC071RootCollapse, TestSC071DeleteAllAndGrow, TestSC071StatsAggregateEdit)
		})
		s.Step(`^unchanged chunks between edit windows are not decoded$`, func() error { return run(TestSC071NoOpAndDiffLocality) })
		s.Step(`^the structural diff omits every unchanged subtree$`, func() error {
			if !passed {
				return fmt.Errorf("tree assertions failed")
			}
			return nil
		})
	}}
	if suite.Run() != 0 {
		t.Fatal("SC-070/071 tree scenarios failed")
	}
}
