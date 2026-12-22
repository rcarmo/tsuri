package index

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

// These staged scenarios establish sort collection edits, not query ordering.
func TestSortEditScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("sort edit assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("sort edit assertion was not verified")
		}
		return nil
	}
	start := func() error { passed = false; return nil }
	suite := godog.TestSuite{Name: "sort-edits", Options: &godog.Options{Format: "progress", Paths: []string{"specs/sorts.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^ordered published typed sort roots$`, start)
		s.Step(`^changed IDs replace add and remove canonical sort values$`, func() error { return run("edit-rebuild", TestEditSortsRebuildAndReleases) })
		s.Step(`^roots and exact object releases equal a complete rebuild$`, verified)
		s.Step(`^a numeric sort field with multiple live holders$`, start)
		s.Step(`^a replacement changes the field to a string type$`, func() error { return run("edit-types", TestEditSortsTypeChanges) })
		s.Step(`^unchanged holders block the change but replacing every holder succeeds$`, verified)
		s.Step(`^ten thousand published sort rows$`, start)
		s.Step(`^one distant row changes its numeric value$`, func() error { return run("edit-locality", TestEditSortsBoundedPoint) })
		s.Step(`^unrelated sort leaves are neither fetched nor rewritten$`, verified)
	}}
	if suite.Run() != 0 {
		t.Fatal("sort edit scenarios failed")
	}
}
