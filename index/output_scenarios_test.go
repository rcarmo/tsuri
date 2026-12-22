package index

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestOutputScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("local output assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("local output assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "local-output", Options: &godog.Options{Format: "progress", Paths: []string{"specs/output.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Step(`^a complete generation and a separate local output directory$`, func() error { passed = false; return run("write", TestOutputWriteAndNoOp) })
		ctx.Step(`^its public objects assets and manifest are exported$`, verified)
		ctx.Step(`^the head resolves to every required immutable file$`, verified)
		ctx.Step(`^repeating the export preserves file identities and modification times$`, verified)
		ctx.Step(`^corrupt existing files and unsafe entries are rejected without replacement$`, func() error { return run("unsafe", TestOutputRejectsCorruptAndUnsafeFiles) })
		ctx.Step(`^a previously exported generation$`, func() error { passed = false; return run("faults", TestOutputFaultsAndOrdering) })
		ctx.Step(`^faults or cancellation interrupt the next local export$`, verified)
		ctx.Step(`^a visible head references only complete installed files$`, verified)
		ctx.Step(`^owned temporary files are removed after returned errors$`, verified)
		ctx.Step(`^a generation with public objects and declared client assets$`, func() error { passed = false; return run("construction", TestOutputConstructionAndOwnership) })
		ctx.Step(`^construction sees incomplete private surplus or mismatching files$`, verified)
		ctx.Step(`^construction rejects it without filesystem writes$`, func() error { return run("cancelled", TestOutputCancelledBeforeFilesystem) })
		ctx.Step(`^accepted output bytes remain independent of caller mutation$`, verified)
	}}
	if suite.Run() != 0 {
		t.Fatal("local output scenarios failed")
	}
}
