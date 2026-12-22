package build

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestPrepareControllerScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	verified := false
	suite := godog.TestSuite{Name: "prepare-controller", Options: &godog.Options{Format: "progress", Paths: []string{"specs/prepare.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		reset := func() error { verified = false; return nil }
		done := func() error {
			if !verified {
				return fmt.Errorf("controller assertion was not executed")
			}
			return nil
		}
		s.Step(`^a disjoint source store and public destination$`, reset)
		s.Step(`^a committed generation$`, reset)
		s.Step(`^a committed generation with shared source-key and URL-owner objects$`, reset)
		s.Step(`^a generation declaring client files$`, reset)
		s.Step(`^a prepared journal and candidate$`, reset)
		for _, step := range []struct {
			expression, name string
			test             func(*testing.T)
		}{
			{`^a complete initial set is prepared$`, "initial", TestPrepareInitialStoredCandidate},
			{`^the same documents are prepared again$`, "noop", TestPrepareNoopLeavesFilesUnchanged},
			{`^URLs are swapped and a complete set omits an existing holder$`, "complete", TestPrepareSwapsCompleteAndEquivalentRoots},
			{`^a changed document is prepared as a dry run$`, "dry-run", TestPrepareDryRunSourceUnchanged},
			{`^a holder is removed and restored alongside unknown keys$`, "retention", TestPrepareEmptyRemovalAndRestoration},
			{`^one lookup root changes and returns to its previous rows$`, "shared-roots", TestPrepareSharedLookupIntervals},
			{`^the stored metadata selection changes$`, "configuration", TestPrepareConfigurationRebuild},
			{`^client declarations are inherited or explicitly replaced$`, "clients", TestPrepareAssetLibraryInheritanceAndOutput},
			{`^malformed no-op and effective replacement requests are submitted$`, "replacement", TestPrepareSafeJournalReplacement},
			{`^a source key or URL contains a NUL character$`, "identities", TestPrepareMalformedIdentitiesDoNotCreateSource},
			{`^a newer committed pointer retires an object from the dry-run snapshot$`, "stale-snapshot", TestPrepareDryStaleSnapshotReadFailure},
		} {
			s.Step(step.expression, func() error { verified = t.Run(step.name, step.test); return done() })
		}
		s.Step(`^the unpublished candidate equals a complete build with its assigned IDs$`, done)
		s.Step(`^no object candidate or published pointer is rewritten$`, done)
		s.Step(`^the public and private roots equal a complete build of the final holders$`, done)
		s.Step(`^the source files are unchanged and the scratch candidate is usable$`, done)
		s.Step(`^retained IDs are reserved before allocating the lowest free IDs$`, done)
		s.Step(`^the global delta and intervals match both complete root closures$`, done)
		s.Step(`^incomplete input fails and complete input rebuilds exact roots$`, done)
		s.Step(`^entries are not inferred and published paths cannot change bytes$`, done)
		s.Step(`^only a validated effective replacement abandons the old journal$`, done)
		s.Step(`^preparation fails before opening the source for mutation$`, done)
		s.Step(`^the stale snapshot fails with conflict instead of source corruption$`, done)
	}}
	if suite.Run() != 0 {
		t.Fatal("Prepare controller scenarios failed")
	}
}
