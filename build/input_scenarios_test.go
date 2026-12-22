package build

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

// This suite covers input primitives, not full Prepare or query acceptance.
func TestPrepareInputScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("Prepare input assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("Prepare input assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "prepare-inputs", Options: &godog.Options{Format: "progress", Paths: []string{"specs/inputs.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^an ordered change set with repeated keys$`, func() error { passed = false; return run("winners", TestNormaliseLastWins) })
		s.Step(`^Prepare inputs are normalised$`, verified)
		s.Step(`^surviving changes are byte ordered and independently owned$`, func() error { return run("ownership", TestInputsConcurrentOwnership) })
		s.Step(`^malformed winning documents and ambiguous changes are rejected$`, func() error { return run("invalid-inputs", TestNormaliseRejectsInvalidInputs) })
		s.Step(`^documents with reordered metadata maps and filter sets$`, func() error { passed = false; return run("canonical-sets", TestFingerprintCanonicalSets) })
		s.Step(`^their search fingerprints are computed$`, func() error { return run("canonical-vector", TestFingerprintCanonicalVector) })
		s.Step(`^equivalent inputs have the independent canonical CBOR fingerprint$`, verified)
		s.Step(`^every search-relevant component changes the fingerprint$`, func() error { return run("binding", TestFingerprintBindsContent) })
	}}
	if suite.Run() != 0 {
		t.Fatal("Prepare input scenarios failed")
	}
}
