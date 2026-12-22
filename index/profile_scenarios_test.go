package index

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

// Profile assembly does not establish query or publication acceptance.
func TestProfileAssemblyScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("profile assembly assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("profile assembly assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "profile-assembly", Options: &godog.Options{Format: "progress", Paths: []string{"specs/profile.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^assigned pages with body, title and selected metadata$`, func() error { passed = false; return run("collections", TestBuildProfileCollections) })
		s.Step(`^a profile is assembled from those pages$`, verified)
		s.Step(`^statistics root aggregates determine field totals$`, func() error { return run("boundaries", TestBuildProfileBoundaryAndHTML) })
		s.Step(`^fragments preserve literal title and unselected metadata$`, verified)
		s.Step(`^values, sorts and contribution summaries agree with those pages$`, func() error { return run("contributions", TestAnalyseDocumentSummary) })
		s.Step(`^a proposed live profile with typed sort values$`, func() error { passed = false; return run("invalid", TestBuildProfileRejectsInvalidSources) })
		s.Step(`^one sort field has two live types or source coordinates are invalid$`, verified)
		s.Step(`^assembly rejects the profile without a partial closure$`, verified)
		s.Step(`^permutation and concurrent assembly preserve caller ownership$`, func() error { return run("ownership", TestBuildProfileConcurrent) })
	}}
	if suite.Run() != 0 {
		t.Fatal("profile assembly scenarios failed")
	}
}
