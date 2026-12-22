package state

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestPrepareStoreWorkScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	verified := false
	check := func() error {
		if !verified {
			return fmt.Errorf("store work assertion was not verified")
		}
		return nil
	}
	run := func(name string, assertion func(*testing.T)) error {
		verified = t.Run(name, assertion)
		return check()
	}
	suite := godog.TestSuite{Name: "prepare-store-work", Options: &godog.Options{Format: "progress", Paths: []string{"specs/work.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a locked private store and a canonical object$`, func() error { verified = false; return nil })
		s.Step(`^the object is installed repeated and submitted with corrupt bytes$`, func() error {
			verified = t.Run("object-writes", TestObjectWritesCountInstalledFiles)
			if !verified {
				return fmt.Errorf("write accounting failed")
			}
			return nil
		})
		s.Step(`^only the installed immutable file contributes stored bytes$`, func() error {
			if !verified {
				return fmt.Errorf("write accounting was not verified")
			}
			return nil
		})
		s.Step(`^an already installed object is retried$`, func() error { return run("retry-sync", TestExistingObjectRetrySealsDirectory) })
		s.Step(`^the object directory is synced without rewriting the object$`, check)
		s.Step(`^installation returns an error after linking the object$`, func() error { return run("linked-error", TestObjectWriteMeterIncludesLinkedFault) })
		s.Step(`^its installed payload remains in the operation write snapshot$`, check)
	}}
	if suite.Run() != 0 {
		t.Fatal("Prepare store work scenarios failed")
	}
}
