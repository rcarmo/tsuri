package state

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

func TestSC075Scenarios(t *testing.T) {
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("ID registry assertion failed")
		}
		return nil
	}
	check := func() error {
		if !passed {
			return fmt.Errorf("ID registry assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "private-id-registry", Options: &godog.Options{Format: "progress", Paths: []string{"specs/ids.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^document IDs released at known revisions$`, func() error { passed = false; return nil })
		s.Step(`^IDs are allocated with older generations retained$`, func() error { return run("retention", TestSC075RetentionAndRestoration) })
		s.Step(`^no protected ID is allocated to a different source key$`, check)
		s.Step(`^advancing retention makes the lowest released ID available$`, check)
		s.Step(`^a quarantined key and new keys are allocated together$`, func() error { return run("allocation-order", TestSC075LowestFreeAndByteOrder) })
		s.Step(`^the quarantined key keeps its ID$`, check)
		s.Step(`^other new keys receive the lowest free IDs in byte order$`, check)
		s.Step(`^the next sequential ID is at the uint32 boundary$`, func() error { passed = false; return nil })
		s.Step(`^an allocation cannot fit all new keys$`, func() error { return run("exhaustion", TestSC075ExhaustionAtomicity) })
		s.Step(`^allocation fails with id_exhausted and no partial assignment$`, check)
	}}
	if suite.Run() != 0 {
		t.Fatal("SC-075 ID scenarios failed")
	}
}
