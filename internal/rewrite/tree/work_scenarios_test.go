package tree

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestPrepareTreeWorkScenarios(t *testing.T) {
	verified := false
	given := func() error { verified = false; return nil }
	done := func() error {
		if !verified {
			return fmt.Errorf("tree work assertion failed")
		}
		return nil
	}
	run := func(name string, check func(*testing.T)) error { verified = t.Run(name, check); return done() }
	suite := godog.TestSuite{Name: "prepare-tree-work", Options: &godog.Options{Format: "progress", Paths: []string{"specs/work.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a chunked private lookup tree$`, given)
		s.Step(`^routed reads and sparse recuts are observed$`, func() error { return run("work", TestObservedPhysicalWork) })
		s.Step(`^physical fetches and every completed leaf encoding are counted$`, done)
		s.Step(`^an object reference from a private lookup tree$`, given)
		s.Step(`^its presence is checked at the stored level$`, func() error { return run("presence", TestHasReferenceRoutesMetadataOnly) })
		s.Step(`^only route nodes are fetched and entry metadata agrees$`, done)
		s.Step(`^cancellation malformed metadata or a route failure occurs$`, func() error { return run("failed-presence", TestHasReferenceFailures) })
		s.Step(`^no reference is accepted and the failure is preserved$`, done)
	}}
	if suite.Run() != 0 {
		t.Fatal("Prepare tree work scenarios failed")
	}
}
