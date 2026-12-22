// Package layoutdriver shares the root layout acceptance callbacks.
package layoutdriver

import (
	"bufio"
	"bytes"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strings"

	"github.com/cucumber/godog"
)

type nativeRunner func(string, []string) error

type world struct {
	run    nativeRunner
	passed map[string]bool
}

func newWorld(run nativeRunner) *world { return &world{run: run, passed: map[string]bool{}} }

func (w *world) require(id string, prerequisites ...string) error {
	for _, key := range prerequisites {
		if !w.passed[key] {
			return fmt.Errorf("%s: missing observed prerequisite %s", id, key)
		}
	}
	return nil
}

func (w *world) observe(id, pkg string, names ...string) error {
	missing := make([]string, 0, len(names))
	for _, name := range names {
		if !w.passed[pkg+"/"+name] {
			missing = append(missing, name)
		}
	}
	if len(missing) != 0 {
		if err := w.run(pkg, missing); err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		for _, name := range missing {
			w.passed[pkg+"/"+name] = true
		}
	}
	return nil
}

func (w *world) roleFixtures() error {
	return w.observe("A-SC070-001", "./tree", "TestSC070AllRoleClosureTransitions", "TestSC070IndependentCuts")
}
func (w *world) transitionEdits() error {
	return w.require("A-SC070-001", "./tree/TestSC070AllRoleClosureTransitions")
}
func (w *world) rootsAndBytes() error {
	return w.require("A-SC070-001", "./tree/TestSC070AllRoleClosureTransitions")
}
func (w *world) exactDeltas() error {
	return w.require("A-SC070-001", "./tree/TestSC070AllRoleClosureTransitions")
}
func (w *world) retainedRoots() error {
	return w.require("A-SC070-002", "./tree/TestSC070AllRoleClosureTransitions")
}
func (w *world) noopHead() error {
	if err := w.require("A-SC070-003", "./tree/TestSC070AllRoleClosureTransitions"); err != nil {
		return err
	}
	if err := w.observe("A-SC070-003", "./build", "TestPrepareNoopLeavesFilesUnchanged"); err != nil {
		return err
	}
	return w.observe("A-SC070-003", "./publish", "TestPublicationNoOpAndStoredCandidateBinding")
}
func (w *world) generationVerified() error {
	if err := w.require("A-SC070-004", "./tree/TestSC070AllRoleClosureTransitions"); err != nil {
		return err
	}
	return w.observe("A-SC070-004", "./publish", "TestSC070FullGenerationTransitions")
}
func (w *world) boundaryFixtures() error {
	return w.observe("A-SC071-001", "./tree", "TestSC070IndependentCuts", "TestSC070ChunkEdges", "TestSC070BuildRouteVerify", "TestSC070ContextAndShape", "TestSC071StatsAggregateEdit")
}
func (w *world) editWindows() error {
	if err := w.require("A-SC071-003", "./tree/TestSC070IndependentCuts"); err != nil {
		return err
	}
	return w.observe("A-SC071-003", "./tree", "TestSC071ThousandEdits", "TestSC071SeparateWindowsSkipMiddle", "TestSC071NoOpAndDiffLocality", "TestSC071DeleteAllAndGrow", "TestSC071RootCollapse", "TestSC071VariableSizedRows")
}
func (w *world) reviewedCuts() error {
	return w.require("A-SC071-001", "./tree/TestSC070IndependentCuts", "./tree/TestSC070ChunkEdges")
}
func (w *world) shape() error {
	return w.require("A-SC071-002", "./tree/TestSC070BuildRouteVerify", "./tree/TestSC070ContextAndShape", "./tree/TestSC071StatsAggregateEdit")
}
func (w *world) editBound() error { return w.require("A-SC071-003", "./tree/TestSC071ThousandEdits") }
func (w *world) unreadMiddle() error {
	return w.require("A-SC071-004", "./tree/TestSC071SeparateWindowsSkipMiddle", "./tree/TestSC071NoOpAndDiffLocality")
}
func (w *world) rootDiff() error {
	return w.require("A-SC071-005", "./tree/TestSC071DeleteAllAndGrow", "./tree/TestSC071RootCollapse", "./tree/TestSC071VariableSizedRows", "./tree/TestSC071NoOpAndDiffLocality")
}

// runNative executes only the specified tests and rejects a successful process
// unless each named test, every started child and the package actually pass.
func runNative(root, pkg string, names []string) error {
	if len(names) == 0 {
		return fmt.Errorf("empty native selection")
	}
	patterns := make([]string, len(names))
	for i, name := range names {
		patterns[i] = regexp.QuoteMeta(name)
	}
	cmd := exec.Command("go", "test", pkg, "-count=1", "-timeout=30m", "-json", "-run", "^("+strings.Join(patterns, "|")+")$")
	cmd.Dir = root
	raw, err := cmd.CombinedOutput()
	if err != nil {
		return fmt.Errorf("native %s: %w\n%s", pkg, err, raw)
	}
	return checkNativeExecution(pkg, names, raw)
}

func checkNativeExecution(pkg string, names []string, raw []byte) error {
	invalid := func() error { return fmt.Errorf("native %s: missing, failed, skipped or unordered execution", pkg) }
	path := "gitea.local/rcarmo/tsuri/" + strings.TrimPrefix(pkg, "./")
	tests := map[string]int{}
	for _, name := range names {
		if name == "" {
			return invalid()
		}
		if _, ok := tests[name]; ok {
			return invalid()
		}
		tests[name] = 0
	}
	if len(tests) == 0 {
		return invalid()
	}
	children := map[string]int{}
	started, done := false, false
	scanner := bufio.NewScanner(bytes.NewReader(raw))
	scanner.Buffer(make([]byte, 4096), 1<<20)
	for scanner.Scan() {
		var e struct{ Action, Package, Test string }
		if json.Unmarshal(scanner.Bytes(), &e) != nil || e.Package != path || done {
			return invalid()
		}
		if e.Test == "" {
			switch e.Action {
			case "start":
				if started {
					return invalid()
				}
				started = true
			case "output":
				if !started {
					return invalid()
				}
			case "pass":
				if !started {
					return invalid()
				}
				for _, state := range tests {
					if state != 2 {
						return invalid()
					}
				}
				for _, state := range children {
					if state != 2 {
						return invalid()
					}
				}
				done = true
			default:
				return invalid()
			}
			continue
		}
		if !started {
			return invalid()
		}
		root := strings.SplitN(e.Test, "/", 2)[0]
		state, ok := tests[root]
		if !ok {
			return invalid()
		}
		target := tests
		if e.Test != root {
			if state != 1 {
				return invalid()
			}
			// Go subtest names can contain literal slashes without corresponding
			// intermediate run events. The selected top-level test is active.
			target = children
		}
		switch e.Action {
		case "run":
			if target[e.Test] != 0 {
				return invalid()
			}
			target[e.Test] = 1
		case "pass":
			if target[e.Test] != 1 {
				return invalid()
			}
			for name, childState := range children {
				if strings.HasPrefix(name, e.Test+"/") && childState != 2 {
					return invalid()
				}
			}
			target[e.Test] = 2
		case "output":
			if target[e.Test] != 1 {
				return invalid()
			}
		default:
			return invalid()
		}
	}
	if scanner.Err() != nil || !done {
		return invalid()
	}
	return nil
}

// Initialise registers the same callbacks in the root feature runner.
func Initialise(ctx *godog.ScenarioContext, root string) {
	w := newWorld(func(pkg string, tests []string) error { return runNative(root, pkg, tests) })
	r10k := newR10kWorld(validateR10kEnvironment)
	ctx.Step(`^the seeded 10000-page R10k corpus averaging roughly 2000 source words per page$`, r10k.corpus)
	ctx.Step(`^initial build, one-page updates, no-op update and cold queries run in a 1 GiB cgroup$`, r10k.measure)
	ctx.Step(`^build and one-page update wall times and peak RSS meet the ratified budgets$`, r10k.budgets)
	ctx.Step(`^public closure bytes and private record-cache ratio meet the ratified ceilings$`, r10k.storage)
	ctx.Step(`^cold queries meet the ratified RTT stage, request count and compressed byte ceilings$`, r10k.queries)
	ctx.Step(`^no-op writes zero objects and leaves head\.json untouched$`, r10k.noop)

	ctx.Step(`^crashes injected between prepared, objects-written and head-replaced states$`, w.sc074JournalStates)
	ctx.Step(`^local publication into --index-dir is reopened or synced in two passes to a mirror$`, w.sc074ReopenAndSync)
	ctx.Step(`^readers never observe a head\.json whose manifest or objects are missing$`, w.sc074NoBrokenHead)
	ctx.Step(`^two-pass sync copies objects before head\.json and deletes obsolete files only after head replacement$`, w.sc074TwoPassSync)

	ctx.Step(`^a published index in --index-dir and a private record cache$`, w.sc080CacheFixture)
	ctx.Step(`^documents are added, edited, unchanged or removed$`, w.sc080IncrementalChanges)
	ctx.Step(`^unchanged fingerprints skip HTML extraction, word analysis and fragment encoding$`, w.sc080SkipUnchanged)
	ctx.Step(`^clean leaves overlapping zero dirty keys reuse existing --index-dir descriptors without re-compression$`, w.sc080CleanLeafReuse)
	ctx.Step(`^check --deep rebuilds without clean-leaf reuse and produces identical manifest and object digests$`, w.sc080DeepCheck)

	ctx.Step(`^a multi-language corpus built in Format Major 3$`, w.sc081Major3Fixture)
	ctx.Step(`^single-language queries and result data calls execute on a cold engine$`, w.sc081ColdQueries)
	ctx.Step(`^only the queried language's ProfileIndex is loaded during bootstrap$`, w.sc081ProfileBootstrap)
	ctx.Step(`^ranking and canonical-URL tie-breaking resolve from ProfileIndex without StatsLeaf or ValuesLeaf fetches$`, w.sc081ZeroStatsValues)
	ctx.Step(`^front-coded term keys, per-term surfaces and delta-encoded fragment spans decode to exact reviewed results$`, w.sc081PackedDecode)

	ctx.Step(`^documents with equal BM25 scores across English and Portuguese profiles$`, w.sc083Fixture)
	ctx.Step(`^search\.Run executes single-profile and multi-profile requests$`, w.sc083Run)
	ctx.Step(`^equal scores break deterministically by canonical URL then document ID with zero extra fetches$`, w.sc083URLTieBreak)
	ctx.Step(`^multi-profile queries rank within each profile and merge by normalised score against reviewed vectors$`, w.sc083MultiProfileMerge)
	ctx.Step(`^reviewed fixtures for all ten ordered collection roles$`, w.roleFixtures)
	ctx.Step(`^random upserts and removals retain the same document ID assignment$`, w.transitionEdits)
	ctx.Step(`^incremental roots and reachable object bytes equal a full rebuild after every generation$`, w.rootsAndBytes)
	ctx.Step(`^applying only exact additions and releases yields the complete reachable closure for every role$`, w.exactDeltas)
	ctx.Step(`^earlier roots remain readable and unchanged after edits and complete removal$`, w.retainedRoots)
	ctx.Step(`^unchanged effective documents emit no object or release delta and retain the head$`, w.noopHead)
	ctx.Step(`^full verification accepts each incremental generation and its rebuild$`, w.generationVerified)
	ctx.Step(`^a streamed build preserves the canonical roots and object bytes for every collection role$`, w.streamedBuild)
	ctx.Step(`^collection items validate typed rows without decoding their newly encoded bytes$`, w.itemTypedValidation)
	ctx.Step(`^streamed builds reject invalid ordering source errors sink errors and cancellation$`, w.streamedFailures)
	ctx.Step(`^streamed occurrence assembly preserves canonical term and posting bytes$`, w.streamedTerms)
	ctx.Step(`^invalid occurrence order word counts and callbacks fail without a root$`, w.streamedTermsFailures)
	ctx.Step(`^bounded external sorting preserves occurrence output and removes its scratch on every exit$`, w.externalTerms)
	ctx.Step(`^the final sorted merge feeds term assembly without a full merged scratch run$`, w.directFinalMerge)
	ctx.Step(`^exhausted final merge runs are removed before later term objects are emitted$`, w.retireFinalRuns)
	ctx.Step(`^initial preparation uses external term sorting and preserves complete-generation bytes$`, w.initialSortedTerms)
	ctx.Step(`^initial preparation spools analysed fields without retaining corpus term arrays$`, w.initialSpooledFields)
	ctx.Step(`^initial scratch is disjoint and a new dry run scratch directory is created safely$`, w.initialScratchSafety)
	ctx.Step(`^independent initial publication verification externally sorts analysed occurrences$`, w.initialSortedVerification)
	ctx.Step(`^independent verification retains no corpus-wide analysed term arrays$`, w.initialVerificationTermLifetime)
	ctx.Step(`^a change spool snapshots inputs selects last winners and validates them before ordered bounded walks$`, w.changeSpool)
	ctx.Step(`^fingerprinting preserves canonical bytes and caller data within one hundred allocations for 300 tokens and anchors$`, w.fingerprintAllocation)
	ctx.Step(`^extraction bounds temporary style storage and preserves styled inline tokens and anchors$`, w.extractionStyleStorage)
	ctx.Step(`^gzip decoding allocates exact-size output and preserves bounded failure precedence$`, w.gzipAllocation)
	ctx.Step(`^posting and membership body parsing validates malformed input without copying canonical payload bytes$`, w.bodyParsingAllocation)
	ctx.Step(`^a complete site scan spools each page and seals only after successful enumeration$`, w.spooledScan)
	ctx.Step(`^spooled initial preparation reads one extracted document at a time and preserves canonical output and failure safety$`, w.spooledPrepare)
	ctx.Step(`^spooled initial preparation installs emitted fragments and field objects before profile composition finishes$`, w.earlyObjectInstall)
	ctx.Step(`^completed initial field occurrence streams are removed before the next field is sorted$`, w.consumedFieldStreams)
	ctx.Step(`^spooled initial document records are streamed from disposable scratch into the private tree$`, w.spooledDocumentRecords)
	ctx.Step(`^independent verification reads spooled inputs and rejects altered or missing inputs before publication$`, w.spooledVerification)
	ctx.Step(`^independent verification streams derived initial document records without retaining their field keys$`, w.spooledVerificationRecords)
	ctx.Step(`^a durable private input snapshot is streamed verified and never replaces an existing handoff on failure$`, w.durableInputSnapshot)
	ctx.Step(`^a saved spooled plan reopens and verifies from its private snapshot without retaining all extracted inputs$`, w.spooledHandoff)
	ctx.Step(`^the initial CLI site build uses the spooled path through a separate prepare and publish$`, w.spooledCLI)
	ctx.Step(`^repeated native statistics lookups use bounded validated rows without weakening contextual checks$`, w.nativeStatsCache)
	ctx.Step(`^publication envelope checks release decoded object payloads after validation$`, w.boundedEnvelope)
	ctx.Step(`^independent role-specific chunk boundary vectors and a tree of at least 10000 rows$`, w.boundaryFixtures)
	ctx.Step(`^I apply 1000 deterministic random single-row edits and separate edit windows$`, w.editWindows)
	ctx.Step(`^cuts match the reviewed role level keys and canonical row bytes$`, w.reviewedCuts)
	ctx.Step(`^chunk limits root size depth ranges counts and aggregates obey the format rules$`, w.shape)
	ctx.Step(`^additions and removals each average at most three chunks per level across all 1000 edits$`, w.editBound)
	ctx.Step(`^intervening unchanged payloads are neither read nor rewritten$`, w.unreadMiddle)
	ctx.Step(`^root growth collapse and descriptor-only diff preserve the exact live collection$`, w.rootDiff)
	ctx.Step(`^returned-error and abrupt-exit injection at every durable operation boundary$`, w.durableFixtures)
	ctx.Step(`^preparation publication commit and collection are interrupted and reopened$`, w.durableInterrupt)
	ctx.Step(`^Settle Recover or Rollback resolves exactly the parent or candidate generation$`, w.durableResolve)
	ctx.Step(`^a visible unverified candidate blocks publication and rollback revokes its receipt first$`, w.durableVisible)
	ctx.Step(`^collection resumes its exact durable intent and deletes only owned unreferenced objects$`, w.durableGC)
	ctx.Step(`^dry runs preserve source and host bytes and unresolved intents block incompatible operations$`, w.durableDry)
	ctx.Step(`^a published 10000-page generation and one changed page$`, w.sparseFixture)
	ctx.Step(`^I prepare and independently verify its candidate delta$`, w.sparsePrepare)
	ctx.Step(`^one document is analysed and no unchanged document record or fragment is read$`, w.sparseReads)
	ctx.Step(`^only changed routes edit windows and permitted transition probes are read$`, w.sparseRoutes)
	ctx.Step(`^roots and exact object and release sets equal the independently rebuilt result$`, w.sparseDelta)
	ctx.Step(`^forged rows copied children stale totals and incorrect deltas fail before publication$`, w.sparseForgeries)
	ctx.Step(`^snapshot conflicts and incomplete configuration changes fail without mutation$`, w.sparseConflicts)
}

func (w *world) streamedBuild() error {
	return w.observe("streamed-build", "./tree", "TestStreamAllRoles", "TestStreamEarlyEmission")
}

func (w *world) streamedFailures() error {
	return w.observe("streamed-build-failures", "./tree", "TestStreamFailures", "TestStreamCancellationDuringCallbacks")
}

func (w *world) streamedTerms() error {
	return w.observe("streamed-terms", "./index", "TestStreamTermsCanonical", "TestStreamTermsInlineBoundary", "TestStreamTermsEarlyEmission")
}

func (w *world) streamedTermsFailures() error {
	return w.observe("streamed-terms-failures", "./index", "TestStreamTermsFailures", "TestStreamTermsCancellation")
}

func (w *world) externalTerms() error {
	return w.observe("external-terms", "./index", "TestSortedTermsCanonical", "TestSortedTermsFailures")
}

func (w *world) directFinalMerge() error {
	return w.observe("direct-final-merge", "./index", "TestSortedTermsDirectFinalMerge")
}

func (w *world) retireFinalRuns() error {
	return w.observe("retire-final-runs", "./index", "TestSortedTermsRemoveExhaustedFinalRuns", "TestSortedTermsRetirementFailure")
}

func (w *world) initialSortedTerms() error {
	return w.observe("initial-sorted-terms", "./build", "TestPrepareInitialExternalTerms", "TestPrepareInitialExternalTermsFailure")
}

func (w *world) initialSpooledFields() error {
	return w.observe("initial-spooled-fields", "./build", "TestPrepareInitialSpooledFields", "TestPrepareInitialSpooledFieldsCancellation")
}

func (w *world) initialScratchSafety() error {
	return w.observe("initial-scratch-safety", "./build", "TestPrepareInitialScratchSafety")
}

func (w *world) initialSortedVerification() error {
	return w.observe("initial-sorted-verification", "./publish", "TestInitialVerificationExternalTerms")
}

func (w *world) initialVerificationTermLifetime() error {
	return w.observe("initial-verification-term-lifetime", "./publish", "TestInitialVerificationTermLifetime")
}

func (w *world) changeSpool() error {
	return w.observe("change-spool", "./build", "TestChangeSpoolWinnersAndOwnership", "TestChangeSpoolFailureAndCancellation")
}

func (w *world) fingerprintAllocation() error {
	return w.observe("fingerprint-allocation", "./build", "TestFingerprintCanonicalVector", "TestFingerprintCanonicalSets", "TestFingerprintReferenceEncoding", "TestFingerprintScalarAllocations")
}

func (w *world) extractionStyleStorage() error {
	return w.observe("extraction-style-storage", "./analysis", "TestTextStyleStorage", "TestTokens", "TestHeadingWeights", "TestIndexAttributes", "TestAnchors")
}

func (w *world) itemTypedValidation() error {
	return w.observe("item-typed-validation", "./tree", "TestItemTypedValidationAllocations", "TestItemInactiveBodyRejected", "TestItemRejectsOversizedNestedArray", "TestSC070ItemOwnership", "TestStreamAllRoles")
}

func (w *world) gzipAllocation() error {
	return w.observe("gzip-allocation", "./format", "TestGunzipExactAllocationAndFailures", "TestSC025IndependentGoldens", "TestSC025CodecOwnership")
}

func (w *world) bodyParsingAllocation() error {
	return w.observe("body-parsing-allocation", "./format", "TestBodyPartsCanonicalAndMalformed", "TestSC025IndependentGoldens", "TestSC025CodecOwnership")
}

func (w *world) spooledScan() error {
	return w.observe("spooled-scan", "./cmd/tsuri", "TestSpooledSiteScan", "TestSpooledSiteScanFailure")
}

func (w *world) spooledPrepare() error {
	return w.observe("spooled-prepare", "./build", "TestPrepareSpooledInitial", "TestPrepareSpooledFailure")
}

func (w *world) earlyObjectInstall() error {
	return w.observe("early-object-install", "./build", "TestPrepareSpooledInstallsDuringComposition", "TestPrepareSpooledEarlyInstallFailureAndRetry")
}

func (w *world) consumedFieldStreams() error {
	return w.observe("consumed-field-streams", "./build", "TestInitialTermFieldSpoolConsumption", "TestInitialTermFieldSpoolDiscardFailure")
}

func (w *world) spooledDocumentRecords() error {
	if err := w.observe("spooled-document-records", "./internal/documentrecord", "TestInitialDocumentRecordSpool", "TestInitialDocumentRecordSpoolFailures"); err != nil {
		return err
	}
	return w.observe("spooled-document-records", "./build", "TestInitialDocumentRecordPreparationFailure")
}

func (w *world) spooledVerification() error {
	return w.observe("spooled-verification", "./publish", "TestSpooledPlanVerification")
}

func (w *world) spooledVerificationRecords() error {
	return w.observe("spooled-verification-records", "./publish", "TestSpooledVerificationDocumentLifetime", "TestSpooledVerificationDocumentScratchFailures")
}

func (w *world) durableInputSnapshot() error {
	return w.observe("durable-input-snapshot", "./state", "TestPlanInputSnapshot", "TestPlanInputSnapshotFailures")
}

func (w *world) spooledHandoff() error {
	return w.observe("spooled-handoff", "./publish", "TestSpooledPlanHandoff", "TestSpooledPlanHandoffCorruption")
}

func (w *world) boundedEnvelope() error {
	return w.observe("bounded-envelope", "./publish", "TestEnvelopeAcceptsPreparedCandidateReadOnly", "TestEnvelopeRejectsForgeries")
}

func (w *world) nativeStatsCache() error {
	return w.observe("native-stats-cache", "./publish", "TestNativeStatsCache")
}

func (w *world) spooledCLI() error {
	return w.observe("spooled-cli", "./cmd/tsuri", "TestLayoutSpooledInitial", "TestLayoutSpooledInitialFailures")
}

func (w *world) sparseFixture() error {
	return w.observe("A-SC073-001", "./publish", "TestSC073SparsePublishedGeneration")
}
func (w *world) sparsePrepare() error {
	return w.require("A-SC073-001", "./publish/TestSC073SparsePublishedGeneration")
}
func (w *world) sparseReads() error {
	if err := w.require("A-SC073-001", "./publish/TestSC073SparsePublishedGeneration"); err != nil {
		return err
	}
	return w.observe("A-SC073-001", "./build", "TestPrepareBoundScenarios")
}
func (w *world) sparseRoutes() error {
	if err := w.require("A-SC073-002", "./publish/TestSC073SparsePublishedGeneration"); err != nil {
		return err
	}
	return w.observe("A-SC073-002", "./publish", "TestPrivateSparseBound", "TestPublicSparseBound")
}
func (w *world) sparseDelta() error {
	if err := w.require("A-SC073-003", "./publish/TestSC073SparsePublishedGeneration"); err != nil {
		return err
	}
	return w.observe("A-SC073-003", "./publish", "TestSC070FullGenerationTransitions")
}
func (w *world) sparseForgeries() error {
	return w.observe("A-SC073-004", "./publish", "TestPrivateRejectsCanonicalForgeries", "TestPublicRejectsCanonicalForgeries", "TestCheckPlanRejectsDeltaForgeries")
}
func (w *world) sparseConflicts() error {
	if err := w.observe("A-SC073-005", "./publish", "TestCheckPlanInputAndSnapshotFailures"); err != nil {
		return err
	}
	return w.observe("A-SC073-005", "./build", "TestPrepareConfigurationRebuild")
}

func (w *world) durableFixtures() error {
	return w.observe("A-SC074-001", "./build", "TestPrepareReturnedFaultMatrix", "TestPrepareAbruptFailureMatrix")
}
func (w *world) durableInterrupt() error {
	if err := w.require("A-SC074-002", "./build/TestPrepareReturnedFaultMatrix", "./build/TestPrepareAbruptFailureMatrix"); err != nil {
		return err
	}
	if err := w.observe("A-SC074-002", "./state", "TestStoreDurableFaultMatrix", "TestStoreAbruptCommitCrashMatrix"); err != nil {
		return err
	}
	return w.observe("A-SC074-002", "./publish", "TestPublicationDurableFailureMatrix", "TestPublicationAbruptFailureMatrix", "TestGCDurableFailureMatrix", "TestGCAbruptFailureMatrix")
}
func (w *world) durableResolve() error {
	return w.require("A-SC074-002", "./build/TestPrepareAbruptFailureMatrix", "./state/TestStoreDurableFaultMatrix", "./state/TestStoreAbruptCommitCrashMatrix", "./publish/TestPublicationDurableFailureMatrix", "./publish/TestPublicationAbruptFailureMatrix", "./publish/TestGCDurableFailureMatrix", "./publish/TestGCAbruptFailureMatrix")
}
func (w *world) durableVisible() error {
	return w.observe("A-SC074-003", "./publish", "TestNativeVisibleFailureAndRollback", "TestPublicationRollbackRevokesVerifiedReceipt")
}
func (w *world) durableGC() error {
	if err := w.require("A-SC074-004", "./publish/TestGCDurableFailureMatrix", "./publish/TestGCAbruptFailureMatrix"); err != nil {
		return err
	}
	return w.observe("A-SC074-004", "./publish", "TestGCHostFailuresAndActiveBlocking", "TestGCOwnsValidatedWorklists")
}
func (w *world) durableDry() error {
	if err := w.observe("A-SC074-005", "./build", "TestPrepareDryRunSourceUnchanged", "TestPrepareDryRunReadOnlyHooksAndSymlinks"); err != nil {
		return err
	}
	return w.observe("A-SC074-005", "./publish", "TestPublicationRejectsMissingVerifierAndDryRun", "TestGCHostFailuresAndActiveBlocking")
}

func (w *world) sc074JournalStates() error {
	return w.observe("A-SC074-001", "./state", "TestStoreThreeStateJournalAndSettleRecovery")
}
func (w *world) sc074ReopenAndSync() error {
	if err := w.require("A-SC074-002", "./state/TestStoreThreeStateJournalAndSettleRecovery"); err != nil {
		return err
	}
	return w.observe("A-SC074-002", "./publish", "TestCrashRecoveryBetweenObjectsAndHead", "TestNGenerationGCAndTwoPassSync")
}
func (w *world) sc074NoBrokenHead() error {
	return w.require("A-SC074-003", "./publish/TestCrashRecoveryBetweenObjectsAndHead")
}
func (w *world) sc074TwoPassSync() error {
	return w.require("A-SC074-004", "./publish/TestNGenerationGCAndTwoPassSync")
}

func (w *world) sc080CacheFixture() error {
	return w.observe("A-SC080-001", "./state", "TestRecordAndTermStreamCacheRoundTrip", "TestBinaryRegistryAndKeyPruning")
}
func (w *world) sc080IncrementalChanges() error {
	if err := w.require("A-SC080-002", "./state/TestRecordAndTermStreamCacheRoundTrip"); err != nil {
		return err
	}
	return w.observe("A-SC080-002", "./build", "TestSingleWriterCleanLeafReuseAndDeepEquivalence")
}
func (w *world) sc080SkipUnchanged() error {
	return w.require("A-SC080-003", "./build/TestSingleWriterCleanLeafReuseAndDeepEquivalence")
}
func (w *world) sc080CleanLeafReuse() error {
	return w.require("A-SC080-004", "./build/TestSingleWriterCleanLeafReuseAndDeepEquivalence")
}
func (w *world) sc080DeepCheck() error {
	return w.require("A-SC080-005", "./build/TestSingleWriterCleanLeafReuseAndDeepEquivalence")
}

func (w *world) sc081Major3Fixture() error {
	return w.observe("A-SC081-001", "./format", "TestSC025IndependentGoldens")
}
func (w *world) sc081ColdQueries() error {
	if err := w.require("A-SC081-002", "./format/TestSC025IndependentGoldens"); err != nil {
		return err
	}
	return w.observe("A-SC081-002", "./search", "TestProductionProfileLayout", "TestDataColdRoutes")
}
func (w *world) sc081ProfileBootstrap() error {
	return w.require("A-SC081-003", "./search/TestProductionProfileLayout")
}
func (w *world) sc081ZeroStatsValues() error {
	return w.require("A-SC081-004", "./search/TestProductionProfileLayout", "./search/TestDataColdRoutes")
}
func (w *world) sc081PackedDecode() error {
	return w.require("A-SC081-005", "./format/TestSC025IndependentGoldens", "./search/TestDataColdRoutes")
}

func (w *world) sc083Fixture() error {
	return w.observe("A-SC083-001", "./search", "TestSC083URLRankZeroFetchTieBreaking")
}
func (w *world) sc083Run() error {
	if err := w.require("A-SC083-002", "./search/TestSC083URLRankZeroFetchTieBreaking"); err != nil {
		return err
	}
	return w.observe("A-SC083-002", "./search", "TestSC083MultiProfileNormalisedMerge")
}
func (w *world) sc083URLTieBreak() error {
	return w.require("A-SC083-003", "./search/TestSC083URLRankZeroFetchTieBreaking")
}
func (w *world) sc083MultiProfileMerge() error {
	return w.require("A-SC083-004", "./search/TestSC083MultiProfileNormalisedMerge")
}
