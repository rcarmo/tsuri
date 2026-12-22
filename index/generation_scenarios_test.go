package index

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestGenerationAssemblyScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("generation assembly assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("generation assembly assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "generation-assembly", Options: &godog.Options{Format: "progress", Paths: []string{"specs/generation.feature"}, TestingT: t, Strict: true}, ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Step(`^assigned English and Portuguese documents with metadata and sorts$`, func() error { passed = false; return run("profiles", TestBuildGenerationProfiles) })
		ctx.Step(`^generation assembly groups them into profile trees$`, verified)
		ctx.Step(`^the manifest binds the lineage revision assets and aggregate totals$`, verified)
		ctx.Step(`^every fragment tree and manifest is in the digest-ordered closure$`, func() error { return run("closure", TestBuildGenerationProfiles) })
		ctx.Step(`^permuting the documents preserves every byte$`, func() error { return run("ownership", TestBuildGenerationOwnership) })
		ctx.Step(`^assigned documents from distinct analysis profiles$`, func() error { passed = false; return run("conflicts", TestBuildGenerationRejectsGlobalConflicts) })
		ctx.Step(`^IDs URLs or sort types conflict across profiles$`, verified)
		ctx.Step(`^generation assembly rejects the inputs without partial output$`, verified)
		ctx.Step(`^an empty generation has a manifest but no data objects$`, func() error { return run("empty", TestBuildGenerationEmptyAndInvalid) })
	}}
	if suite.Run() != 0 {
		t.Fatal("generation assembly scenarios failed")
	}
}
