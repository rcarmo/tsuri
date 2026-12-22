package index

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

// SC-026's field assembly slice; query and generation acceptance are separate.
func TestFieldTermsScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(name string, check func(*testing.T)) error {
		passed = t.Run(name, check)
		if !passed {
			return fmt.Errorf("terms assembly assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("terms assembly assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "field-terms", Options: &godog.Options{Format: "progress", Paths: []string{"specs/terms.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^assigned documents with variants and repeated occurrences$`, func() error { passed = false; return run("runs", TestBuildTermsRuns) })
		s.Step(`^a field terms tree is assembled$`, verified)
		s.Step(`^dictionary indices, DF, flags, lengths and position deltas are correct$`, verified)
		s.Step(`^reordering documents and terms produces identical objects$`, verified)
		s.Step(`^one retrieval key in many assigned documents$`, func() error { passed = false; return run("chunked", TestBuildTermsChunked) })
		s.Step(`^its complete inline body exceeds the inline limit$`, func() error { return run("boundary", TestBuildTermsInlineBoundary) })
		s.Step(`^the term references a canonical contextual postings tree$`, verified)
		s.Step(`^the emitted closure verifies without mutating the input$`, verified)
		s.Step(`^ten thousand assigned documents share one retrieval key and surface$`, func() error { passed = false; return nil })
		s.Step(`^the first document gains an earlier-sorted surface$`, func() error { return run("surface-locality", TestBuildTermsSurfaceLocality) })
		s.Step(`^distant posting chunks retain their exact stored bytes$`, verified)
		s.Step(`^a published field and prior contribution keys for changed IDs$`, func() error { passed = false; return nil })
		s.Step(`^replacements and removals edit the affected retrieval keys$`, func() error { return run("edit-rebuild", TestEditTermsRebuildAndReleases) })
		s.Step(`^roots and descriptor releases equal a complete rebuild$`, verified)
		s.Step(`^a posting body at the inline byte limit$`, func() error { passed = false; return nil })
		s.Step(`^one field edit grows and shrinks that body$`, func() error { return run("edit-inline", TestEditTermsInlineTransitions) })
		s.Step(`^both representation transitions equal a complete rebuild$`, verified)
		s.Step(`^ten thousand published postings for one key$`, func() error { passed = false; return nil })
		s.Step(`^one routed document replaces its field surface$`, func() error { return run("edit-locality", TestEditTermsBoundedCommonKey) })
		s.Step(`^reads and writes stay within its affected posting window$`, verified)
	}}
	if suite.Run() != 0 {
		t.Fatal("field terms scenarios failed")
	}
}
