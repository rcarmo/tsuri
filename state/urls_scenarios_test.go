package state

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestURLRootScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("URL-owner assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("URL-owner assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "url-owners", Options: &godog.Options{Format: "progress", Paths: []string{"specs/urls.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(ctx *godog.ScenarioContext) {
		ctx.Step(`^ten thousand private URL-owner rows$`, func() error { passed = false; return run("routes", TestURLLookupRoutesOnlyOwnerTree) })
		ctx.Step(`^the first middle and last live URLs are looked up$`, verified)
		ctx.Step(`^their assigned IDs are returned within the root route bound$`, verified)
		ctx.Step(`^no document or source-key tree is fetched$`, verified)
		ctx.Step(`^a pointer with matching docs source-key and URL-owner counts$`, func() error { passed = false; return run("pointer", TestURLRootPointerContract) })
		ctx.Step(`^it is encoded and finalised for verified retention$`, func() error { return run("retention", TestURLRootRetentionBinding) })
		ctx.Step(`^its required compact URL root participates in candidate identity$`, verified)
		ctx.Step(`^retained tuples bind that root with matching counts and roles$`, verified)
		ctx.Step(`^missing mismatched or tampered URL roots are corrupt state$`, verified)
	}}
	if suite.Run() != 0 {
		t.Fatal("URL-owner scenarios failed")
	}
}
