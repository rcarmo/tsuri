package format

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestHeadScenarios(t *testing.T) {
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("head assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("head assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "head-codec", Options: &godog.Options{Format: "progress", Paths: []string{"specs/head.feature"}, TestingT: t, Strict: true}, ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Step(`^a manifest reference and an optional trusted client entry$`, func() error { passed = false; return run("vector", TestHeadCanonicalVector) })
		ctx.Step(`^the head is encoded and decoded$`, verified)
		ctx.Step(`^its bytes match the literal compact JSON vector$`, verified)
		ctx.Step(`^whitespace and property reordering preserve the same head$`, verified)
		ctx.Step(`^returned heads and bytes do not alias other calls$`, func() error { return run("ownership", TestHeadOwnership) })
		ctx.Step(`^malformed heads and invalid file references$`, func() error { passed = false; return run("invalid", TestHeadRejectsInvalid) })
		ctx.Step(`^the native head codec validates them$`, verified)
		ctx.Step(`^size shape schema major and reference checks follow their precedence$`, verified)
		ctx.Step(`^duplicate unknown null and trailing JSON values are rejected$`, verified)
	}}
	if suite.Run() != 0 {
		t.Fatal("head codec scenarios failed")
	}
}
