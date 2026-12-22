package state

import (
	"fmt"
	"testing"

	"github.com/cucumber/godog"
)

// This is the private-store slice of SC-074, not the host protocol acceptance.
func TestSC074StoreScenarios(t *testing.T) {
	if testing.Short() {
		t.Skip("full suite")
	}
	passed := false
	run := func(name string, checks ...func(*testing.T)) error {
		passed = true
		for i, check := range checks {
			if !t.Run(fmt.Sprintf("%s-%d", name, i), check) {
				passed = false
			}
		}
		if !passed {
			return fmt.Errorf("private store assertion failed")
		}
		return nil
	}
	verified := func() error {
		if !passed {
			return fmt.Errorf("private store assertion was not verified")
		}
		return nil
	}
	suite := godog.TestSuite{Name: "private-store", Options: &godog.Options{Format: "progress", Paths: []string{"specs/store.feature"}, Strict: true, TestingT: t}, ScenarioInitializer: func(s *godog.ScenarioContext) {
		s.Step(`^a committed pointer and a prepared candidate$`, func() error { passed = false; return run("identities", TestStoreCommitAndIdentity) })
		s.Step(`^each durable verification and commit step fails once$`, func() error {
			return run("durable-faults", TestStoreDurableFaultMatrix, TestStoreAbruptCommitCrashMatrix, TestStoreInitialDirectoryFaults, TestStoreCandidateAndObjectFaults)
		})
		s.Step(`^reopening resolves to the parent or the complete candidate$`, verified)
		s.Step(`^a verified promotion is settled before another locked operation$`, func() error { return run("settle", TestStoreSettleAfterCancelledPromotion) })
		s.Step(`^a private store outside the resolved public output$`, func() error { passed = false; return run("paths", TestStorePathAndObjectSafety) })
		s.Step(`^pointers, objects and overlapping locked operations are exercised$`, func() error {
			return run("trees-and-locks", TestStoreAllPrivateTrees, TestStoreSharedLockCancellationAndToken, TestStoreReadOnlyAndDiscard)
		})
		s.Step(`^malformed or oversized state is rejected without promotion$`, func() error {
			return run("bounded-json", TestStateRequiredJSONFields, TestStateAdversarialModels, TestStateRootSizeLimit, TestStoreJournalLimits, TestStateRejectsUnaccountedIDs, TestStateRejectsUnissuedDocRange, TestStateManifestStoredBudget)
		})
		s.Step(`^objects are never silently replaced$`, func() error {
			return run("immutable", TestStorePathAndObjectSafety, TestStoreRejectsInvalidObjectPayload)
		})
		s.Step(`^cancellation and another process cannot bypass the directory lock$`, func() error { return run("flock", TestStoreFlockAcrossProcesses, TestStoreCancelBeforeCandidateRename) })
		s.Step(`^resolved store and output paths and a committed parent$`, func() error { passed = false; return run("parent", TestStoreCommitAndIdentity) })
		s.Step(`^output is nested in the store or retained dates run backwards$`, func() error {
			return run("regressions", TestStoreRejectsOutputInsideStore, TestStateRetentionChronology)
		})
		s.Step(`^validation rejects the unsafe state$`, func() error { return run("receipt-retention", TestVerifiedJournalBindsRetention) })
		s.Step(`^cancellation occurs during Settle$`, func() error { return run("cancel-settle", TestStoreCancellationDuringSettle) })
		s.Step(`^the locked callback is not invoked$`, verified)
	}}
	if suite.Run() != 0 {
		t.Fatal("SC-074 private store scenarios failed")
	}
}
