package publish

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestPlanEnvelopeScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	verified := false
	suite := godog.TestSuite{Name: "plan-envelope", Options: &godog.Options{Format: "progress", Paths: []string{"specs/envelope.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		reset := func() error { verified = false; return nil }
		s.Step(`^a prepared candidate and its immutable source$`, reset)
		s.Step(`^a committed generation and its unchanged plan$`, reset)
		done := func() error {
			if !verified {
				return fmt.Errorf("envelope assertion not executed")
			}
			return nil
		}
		for _, step := range []struct {
			expression, name string
			test             func(*testing.T)
		}{{`^its pointer head manifest and object declarations are checked$`, "initial", TestEnvelopeAcceptsPreparedCandidateReadOnly}, {`^identity bytes roles or client declarations are forged$`, "forgeries", TestEnvelopeRejectsForgeries}, {`^an object or pointer change is added to that plan$`, "unchanged", TestEnvelopeUnchangedHasNoWritableDelta}} {
			s.Step(step.expression, func() error { verified = t.Run(step.name, step.test); return done() })
		}
		s.Step(`^the envelope is accepted without changing the source$`, done)
		s.Step(`^the envelope is rejected before publication$`, done)
	}}
	if suite.Run() != 0 {
		t.Fatal("plan envelope scenarios failed")
	}
}
