package build

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestPrepareProfileCompositionScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	start := func() error { passed = false; return nil }
	verified := func() error {
		if !passed {
			return fmt.Errorf("profile composition assertion not verified")
		}
		return nil
	}
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("profile composition assertion failed")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "prepare-profiles", Options: &godog.Options{Format: "progress", Paths: []string{"specs/profiles.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^assigned changes with previous private contribution records$`, start)
		s.Step(`^replacements removals and profile moves are composed$`, func() error { return run("profiles-rebuild", TestComposeProfilesRebuildMovesAndReleases) })
		s.Step(`^profile roots objects and releases equal a complete rebuild$`, verified)
		s.Step(`^configured metadata and documents with empty body and title$`, start)
		s.Step(`^changed field contributions are composed$`, func() error { return run("profiles-statistics", TestComposeProfilesZeroAndAbsentFields) })
		s.Step(`^document and word totals match the checked statistics roots$`, verified)
		s.Step(`^unchanged numeric holders in another profile$`, start)
		s.Step(`^a changed profile proposes string holders for that field$`, func() error { return run("profiles-sort-types", TestComposeProfilesCrossProfileSortConflict) })
		s.Step(`^composition fails without returning a partial public delta$`, verified)
		s.Step(`^a large profile and one changed assigned document$`, start)
		s.Step(`^only its previous and replacement contributions are composed$`, func() error { return run("profiles-locality", TestComposeProfilesBoundedDocument) })
		s.Step(`^unchanged fragments are not read and distant posting chunks are reused$`, verified)
	}}
	if suite.Run() != 0 {
		t.Fatal("Prepare profile composition scenarios failed")
	}
}
