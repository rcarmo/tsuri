import { expect, test } from 'bun:test';
import { resolve } from 'node:path';
import { createHash } from 'node:crypto';
import type { DriverManifest, SourcePin } from './assertion-witness';

const repo = resolve(import.meta.dir, '..');
const manifest: DriverManifest = await Bun.file(resolve(repo, 'tests/assertion-execution.json')).json();
const required: Record<string, string[]> = {
  'A-SC070-001': ['TestSC070AllRoleClosureTransitions', 'TestSC070IndependentCuts'],
  'A-SC070-002': ['TestSC070AllRoleClosureTransitions'],
  'A-SC070-003': ['TestSC070AllRoleClosureTransitions', 'TestPrepareNoopLeavesFilesUnchanged', 'TestPublicationNoOpAndStoredCandidateBinding'],
  'A-SC070-004': ['TestSC070AllRoleClosureTransitions', 'TestNativeValidTransitions', 'TestChunkedPublicationRetainedClosure', 'TestSC070FullGenerationTransitions'],
  'A-SC071-001': ['TestSC070IndependentCuts', 'TestSC070ChunkEdges'],
  'A-SC071-002': ['TestSC070BuildRouteVerify', 'TestSC070ContextAndShape', 'TestSC071StatsAggregateEdit'],
  'A-SC071-003': ['TestSC071ThousandEdits'],
  'A-SC071-004': ['TestSC071NoOpAndDiffLocality', 'TestSC071SeparateWindowsSkipMiddle'],
  'A-SC071-005': ['TestSC071DeleteAllAndGrow', 'TestSC071RootCollapse', 'TestSC071VariableSizedRows', 'TestSC071NoOpAndDiffLocality'],
  'A-SC073-001': ['TestSC073SparsePublishedGeneration', 'TestPrepareBoundScenarios'],
  'A-SC073-002': ['TestSC073SparsePublishedGeneration', 'TestPrivateSparseBound', 'TestPublicSparseBound'],
  'A-SC073-003': ['TestSC073SparsePublishedGeneration', 'TestSC070FullGenerationTransitions'],
  'A-SC073-004': ['TestPrivateRejectsCanonicalForgeries', 'TestPublicRejectsCanonicalForgeries', 'TestCheckPlanRejectsDeltaForgeries'],
  'A-SC073-005': ['TestCheckPlanInputAndSnapshotFailures', 'TestPrepareConfigurationRebuild'],
  'A-SC074-001': ['TestPrepareReturnedFaultMatrix', 'TestStoreDurableFaultMatrix', 'TestPublicationDurableFailureMatrix'],
  'A-SC074-002': ['TestPrepareAbruptFailureMatrix', 'TestStoreAbruptCommitCrashMatrix', 'TestPublicationAbruptFailureMatrix'],
  'A-SC074-003': ['TestNativeVisibleFailureAndRollback', 'TestPublicationRollbackRevokesVerifiedReceipt'],
  'A-SC074-004': ['TestGCDurableFailureMatrix', 'TestGCAbruptFailureMatrix', 'TestGCOwnsValidatedWorklists'],
  'A-SC074-005': ['TestPrepareDryRunSourceUnchanged', 'TestPrepareDryRunReadOnlyHooksAndSymlinks', 'TestPublicationRejectsMissingVerifierAndDryRun', 'TestGCHostFailuresAndActiveBlocking'],
  'A-SC075-001': ['TestSC075RetentionAndRestoration', 'TestSC075RegistrySequences'],
  'A-SC075-002': ['TestSC075RetentionAndRestoration', 'TestSC075LowestFreeAndByteOrder', 'TestPrepareEmptyRemovalAndRestoration'],
  'A-SC075-003': ['TestSC075LowestFreeAndByteOrder', 'TestSC075RegistrySequences', 'TestPrepareBoundScenarios', 'TestSC075FreeIDAllocationWithoutScan'],
  'A-SC075-004': ['TestSC075ExhaustionAtomicity'],
  'A-SC025-007': ['TestSC025CodecOwnership', 'TestSC025FailedPayloadDiscardsReader', 'TestSC025EncodedBackingAllocation'],
  'A-SC010-005': ['TestSnapshotRefreshCheckpoints', 'TestSnapshotRefresh', 'TestObjectRefreshIdentity'],
  'A-SC026-010': ['TestPrefixStreamConsumption', 'TestFieldMatchingReviewed', 'TestFieldMatchingRoutedReads'],
  'A-SC026-011': ['TestObjectCacheContextAndLRU', 'TestObjectFailureAtomicity', 'TestFieldMatchingInputsAndLifecycle', 'TestFieldMatchingOwnership', 'TestFieldMatchingRoutedReads', 'TestFieldMatchingChunked'],
  'A-SC026-012': ['TestObjectRequestTeardown', 'TestObjectFailureAtomicity', 'TestObjectCallbacks', 'TestObjectCancellationTokensAndCachedContext', 'TestQueryLifecycle', 'TestDataForeignAndCompletedSupplies', 'TestDataFailureMatrix'],
  'A-SC026-016': ['TestObjectCachedLookupAllocations'],
  'A-SC026-013': ['TestStagedRouteOracle', 'TestStagedRouteForgeries', 'TestStagedRouteOwnership', 'TestStagedNestedRoutes', 'TestRouteAllPublicRoles', 'TestRouteMaximumDepthAndRangeGap', 'TestRoutePartialFailureAndSupplyAfterLeaf', 'TestRouteInvalidPrefixesAndPrivateRoles', 'TestRouteCopiesAggregateMetadata'],
  'A-SC026-014': ['TestDataFailurePreservesQueryAdmission', 'TestDataRefreshCheckpoints', 'TestDataOwnership', 'TestDataFailureMatrix', 'TestDataCachedReentrancy', 'TestQuerySnapshotRefresh', 'TestObjectCacheContextAndLRU'],
  'A-SC026-015': ['TestMixedPostingQuery', 'TestFieldMatchingReviewed', 'TestFieldMatchingPhrases', 'TestFieldMatchingCrossClauseLengths', 'TestFieldMatchingInverseLengths', 'TestQuerySparseAllocationBound'],
  'A-SC007-007': ['TestReusedPostingPlanRejection', 'TestReusedPostingExactDelta', 'TestPublicRejectsCanonicalForgeries'],
  'A-SC026-023': ['TestReusedPostingPlanRejection', 'TestPrivateRejectsCanonicalForgeries', 'TestPublicRejectsCanonicalForgeries', 'TestNativeRejectsContextualForgeries'],
  'A-SC026-024': ['TestReusedPostingExactDelta', 'TestCheckPlanRejectsDeltaForgeries', 'TestCheckPlanInputAndSnapshotFailures'],
  'A-SC026-025': ['TestChunkedPublicationRetainedClosure', 'TestHotFullExportClosure', 'TestPrepareNoopLeavesFilesUnchanged', 'TestPrepareSwapsCompleteAndEquivalentRoots', 'TestPrepareConfigurationRebuild', 'TestNativeValidTransitions', 'TestNativeProfileMoveReusesFragment'],
  'A-SC026-017': ['TestPostingAssemblySparseOracle', 'TestBuildTermsRuns', 'TestBuildTermsChunked', 'TestBuildTermsInlineBoundary', 'TestEditTermsInlineTransitions', 'TestBuildTermsSurfaceLocality'],
  'A-SC026-022': ['TestPostingAssemblySparseOracle', 'TestBuildTermsConcurrent', 'TestBuildTermsInvalidAndEmpty', 'TestEditTermsBoundedCommonKey', 'TestEditTermsRebuildAndReleases', 'TestEditTermsIdentityAndValidation', 'TestInlinePostingProbeBounded'],
  'A-SC026-018': ['TestPostingCachedContext', 'TestStagedRouteForgeries', 'TestObjectIndependentCodecGoldens', 'TestObjectCacheContextAndLRU', 'TestObjectCancellationTokensAndCachedContext'],
  'A-SC026-019': ['TestPostingRouteContinuation', 'TestRouteMaximumDepthAndRangeGap', 'TestRoutePartialFailureAndSupplyAfterLeaf', 'TestStagedRouteOwnership'],
  'A-SC026-020': ['TestPostingMatcherLateFailure', 'TestFieldMatchingReviewed', 'TestFieldMatchingPhrases', 'TestFieldMatchingChunked', 'TestFieldMatchingLengths', 'TestFieldMatchingOwnership', 'TestFieldMatchingPartialFailure', 'TestFieldMatchingInputsAndLifecycle'],
  'A-SC026-021': ['TestVerifyPostingLateFailure', 'TestVerifyClosure', 'TestVerifyChunkedClosure', 'TestVerifyCrossCollection', 'TestVerifyInlineBoundaries', 'TestVerifyCancellationAndRetry'],
  'A-SC029-001': ['TestAnalyseTextLocalCoordinates'],
  'A-SC029-002': ['TestAnalyseTextBoundaries'],
  'A-SC029-003': ['TestFieldPostingsLocalIdentity'],
  'A-SC029-004': ['TestFieldPostingsInvalid'],
  'A-SC029-030': ['TestQueryPages', 'TestQueryResultOwnership'],
  'A-SC029-052': ['TestFieldSnapshotOwnershipFixture', 'TestFieldSnapshotReviewedMismatches', 'TestSavedPlanRoundTrip'],
  'A-SC029-053': ['TestFieldSnapshotJSONFixture', 'TestFieldSnapshotReviewedMismatches', 'TestSavedPlanRoundTrip', 'TestStateModels'],
  'A-SC029-055': ['TestDocumentAnalysisStorage'],
  'A-SC029-062': ['TestFieldRankSingleClauseBorrowsScratchCost', 'TestRankingStorageOwnership', 'TestRankingStorageReviewedMismatches', 'TestRankingStorageInvalidStatistics', 'TestFieldRankNativeExecution'],
  'A-SC029-063': ['TestRankSparseConjunctionStorage', 'TestRankingStorageOwnership', 'TestRankingStorageReviewedMismatches', 'TestRankingStorageInvalidStatistics', 'TestFieldRankNativeExecution'],
  'A-SC029-064': ['TestFieldSparseCrossClauseStorage', 'TestRankingStorageOwnership', 'TestRankingStorageReviewedMismatches', 'TestRankingStorageInvalidStatistics', 'TestFieldRankNativeExecution'],
  'A-SC029-067': ['TestFieldClauseTrackingStorage', 'TestCandidateStorageOwnership', 'TestCandidateStorageReviewedMismatches', 'TestFieldCandidateNativeExecution'],
  'A-SC029-068': ['TestFieldSingleUnitDirectStorage', 'TestCandidateStorageOwnership', 'TestCandidateStorageReviewedMismatches', 'TestFieldCandidateNativeExecution'],
  'A-SC029-073': ['TestRankPackedMultiUnitStorage', 'TestCandidateStorageOwnership', 'TestCandidateStorageReviewedMismatches', 'TestFieldCandidateNativeExecution'],
  'A-SC029-074': ['TestFieldMultiUnitDirectStorage', 'TestCandidateStorageOwnership', 'TestCandidateStorageReviewedMismatches', 'TestFieldCandidateNativeExecution'],
  'A-SC029-075': ['TestFieldCandidateRecordStorage', 'TestCandidateStorageOwnership', 'TestCandidateStorageReviewedMismatches', 'TestFieldCandidateNativeExecution'],
  'A-SC029-069': ['TestMatcherWordCountReservation', 'TestMatcherStorageSharedLengthsAndSurfaceChanges', 'TestMatcherStorageCancellation', 'TestFieldMatcherNativeExecution'],
  'A-SC029-070': ['TestForwardPrefixPackedStorage', 'TestPrefixStorageReviewedRules', 'TestMatcherStorageCancellation', 'TestFieldMatcherNativeExecution'],
  'A-SC029-071': ['TestPrefixSurfaceFactorReuse', 'TestPrefixStorageReviewedRules', 'TestMatcherStorageSharedLengthsAndSurfaceChanges', 'TestFieldMatcherNativeExecution'],
  'A-SC029-072': ['TestPhrasePackedOutputStorage', 'TestPhrasePositionOverflow', 'TestMatcherStorageCancellation', 'TestFieldMatcherNativeExecution'],
  'A-SC029-060': ['TestFieldFuzzGateExecution'],
};

test('codec catalogue contains all ten contracted assertions', async () => {
  const catalogue = await Bun.file(resolve(repo, 'specs/tsuri-release-assertions.json')).json();
  expect(catalogue.scenarios.find(s => s.id === 'SC-025').assertions).toEqual(
    Array.from({ length: 10 }, (_, i) => `A-SC025-${String(i + 1).padStart(3, '0')}`));
});

test('R65k assertions require complete scenario and rejection witnesses', async () => {
  const drivers = await Bun.file(resolve(repo, 'tests/assertion-drivers.json')).json();
  const bindings: Record<string, { expressions: string[]; tests: string[] }> = {
    'A-SC072-001': {
      expressions: [
        '^the complete seeded 65536-page R65k corpus with its reproducible digest$',
        '^the corpus binary commands resources and required request traces are identified$',
        '^the retained initial site contains exactly the seeded corpus files$',
        '^the retained mutation inputs match the seeded operation stream$',
      ],
      tests: ['TestR65kRetainedInitialSite', 'TestMutationsDeterministicAndDoNotReuseIDs'],
    },
    'A-SC072-002': {
      expressions: [
        '^the complete seeded 65536-page R65k corpus with its reproducible digest$',
        '^the initial build eight mutation batches and seven queries are measured$',
        '^retained head manifest and cold query and data phase traces bind the measured generation$',
      ],
      tests: ['TestMeasureRetainsGenerationEvidence', 'TestMeasureExplicitTraces'],
    },
    'A-SC072-003': {
      expressions: [
        '^the complete seeded 65536-page R65k corpus with its reproducible digest$',
        '^stored manifest query data and one-page edit costs meet the ratified budgets$',
      ],
      tests: ['TestR65kAcceptanceRejectsIncompleteEvidence'],
    },
    'A-SC072-004': {
      expressions: [
        '^the complete seeded 65536-page R65k corpus with its reproducible digest$',
        '^no-op adds zero public objects or bytes and retains the exact head$',
      ],
      tests: ['TestR65kAcceptanceRejectsIncompleteEvidence'],
    },
    'A-SC072-005': {
      expressions: [
        '^the complete seeded 65536-page R65k corpus with its reproducible digest$',
        '^slices missing measurements mismatched identities and unratified budgets fail acceptance$',
      ],
      tests: ['TestR65kAcceptanceRejectsIncompleteEvidence', 'TestR65WorldRequiresValidatedEvidence'],
    },
  };
  const scenarioSources = [
    'tests/bdd/bdd_test.go', 'tests/layoutdriver/r65.go',
    'internal/refcorpus/acceptance.go', 'internal/refcorpus/corpus.go',
    'internal/refcorpus/measure.go', 'internal/refcorpus/metric_runner.go',
    'internal/refcorpus/mutate.go', 'internal/refcorpus/page.go',
    'internal/refcorpus/rng.go', 'internal/refcorpus/vocab.go',
  ];
  for (const [id, binding] of Object.entries(bindings)) {
    const row = manifest.assertions.find(a => a.id === id);
    expect(row).toBeDefined();
    expect(drivers.assertions.find((a: any) => a.id === id)).toBeDefined();
    expect(row!.bdd.map(d => d.expression).sort()).toEqual([...binding.expressions].sort());
    for (const driver of row!.bdd) {
      expect(driver.path).toBe('tests/layoutdriver/steps.go');
      for (const path of scenarioSources) expect(driver.checks?.some(c => c.path === path)).toBe(true);
    }
    const tests = new Set(row!.native.flatMap(n => n.tests));
    for (const name of binding.tests) expect(tests.has(name)).toBe(true);
  }
});

test('reviewed manifest covers the catalogue and current source bytes', async () => {
  const catalogue = await Bun.file(resolve(repo, 'specs/tsuri-release-assertions.json')).json();
  const ids = catalogue.scenarios.flatMap((s: any) => s.assertions).sort();
  expect(manifest.assertions.map(a => a.id).sort()).toEqual(ids);
  expect(new Set(ids).size).toBe(239);
  const sources: SourcePin[] = manifest.assertions.flatMap(a => [
    ...a.native, ...a.bdd, ...a.bdd.flatMap(d => d.checks ?? []),
  ]);
  const hash = (b: Uint8Array) => createHash('sha256').update(b).digest('hex');
  for (const pin of sources) {
    const bytes = await Bun.file(resolve(repo, pin.path)).bytes();
    expect(hash(bytes)).toBe(pin.source_sha256);
    expect(pin.bodies.length).toBeGreaterThan(0);
    for (const body of pin.bodies) {
      expect(body.start).toBeGreaterThanOrEqual(0);
      expect(body.end).toBeGreaterThan(body.start);
      expect(body.end).toBeLessThanOrEqual(bytes.length);
      expect(hash(bytes.subarray(body.start, body.end))).toBe(body.sha256);
    }
  }
});

for (const [id, names] of Object.entries(required)) {
  test(`${id} requires the reviewed native witnesses`, () => {
    const row = manifest.assertions.find(a => a.id === id)!;
    const bound = new Set(row?.native.flatMap(d => d.tests) ?? []);
    for (const name of names) expect(bound.has(name)).toBe(true);
  });
}

test('CLI assertions pin canonical callbacks', async () => {
  const callbacks: Record<string, string> = {
    'A-SC014-001': 'typedIncompleteInput',
    'A-SC014-002': 'noInferredDeletion',
    'A-SC014-003': 'nothingCommitted',
    'A-SC019-001': 'reachableObjectsExist',
    'A-SC019-002': 'fixtureQueriesSucceed',
    'A-SC019-003': 'noPreviousDestination',
    'A-SC020-001': 'onlyChangedReanalysed',
    'A-SC020-002': 'noExternalProcessOrSite',
    'A-SC020-003': 'receiptControlsPromotion',
    'A-SC020-004': 'noConsumerImports',
  };
  for (const [id, callback] of Object.entries(callbacks)) {
    const row = manifest.assertions.find(a => a.id === id)!;
    expect(row.bdd.length).toBe(1);
    const driver = row.bdd[0];
    expect(driver.path).toBe('tests/clidriver/steps.go');
    const bytes = await Bun.file(resolve(repo, driver.path)).bytes();
    const bodies = driver.bodies.map(b => Buffer.from(bytes.subarray(b.start, b.end)).toString());
    expect(bodies.some(b => b.startsWith(`func (w *cliWorld) ${callback}(`))).toBe(true);
    const registration = Buffer.from(bytes).toString().split('\n')[driver.registration_line - 1];
    expect(registration).toContain(`.Step(\`${driver.expression}\`, w.${callback})`);
    if (id === 'A-SC020-003') {
      const body = bodies.find(b => b.startsWith(`func (w *cliWorld) ${callback}(`))!;
      for (const check of ['w.dryRun.Receipt != nil', 'sameTree(w.dryState, w.stateAfterInit)', 'sameTree(w.dryOut, w.outAfterInit)', 'w.embedRun.Receipt == nil', 'st["root.json"]', '!hadInitial || !hasCurrent']) {
        expect(body).toContain(check);
      }
    }
  }
});

test('compact assertions pin descriptor routing and ownership', async () => {
  const callbacks: Record<string, string> = {
    'A-SC030-001': 'compactAndOwned',
    'A-SC030-002': 'ties',
    'A-SC030-003': 'dataOwnedByRequester',
    'A-SC030-004': 'explicitPage',
    'A-SC030-005': 'membershipOnly',
  };
  for (const [id, callback] of Object.entries(callbacks)) {
    const row = manifest.assertions.find(a => a.id === id)!;
    expect(row.bdd.length).toBe(1);
    const driver = row.bdd[0];
    expect(driver.path).toBe('tests/querydriver/compact.go');
    const bytes = await Bun.file(resolve(repo, driver.path)).bytes();
    const bodies = driver.bodies.map(b => Buffer.from(bytes.subarray(b.start, b.end)).toString());
    const body = bodies.find(b => b.startsWith(`func (w *compactWorld) ${callback}(`));
    expect(body).toBeDefined();
    const registration = Buffer.from(bytes).toString().split('\n')[driver.registration_line - 1];
    expect(registration).toContain(`.Step(\`${driver.expression}\`, w.${callback})`);
    if (id === 'A-SC030-003') {
      for (const marker of ['w.e.Data(ctx, w.r.Reference())', 'w.valuesRoute(w.r.DocID)', 'w.numericLeaf(w.manifest.Profiles[0].Stats', 'value.Fragment.Path()', '!reflect.DeepEqual(got, paths)', 'search.CodeOf(err) != search.CodeInconsistent', 'fragment.Text, fragment.Spans[0].Start']) {
        expect(body!).toContain(marker);
      }
      for (const name of ['valuesRoute', 'numericLeaf']) {
        expect(bodies.some(b => b.startsWith(`func (w *compactWorld) ${name}(`))).toBe(true);
      }
    }
  }
});

test('differential assertions pin verified publication and independent live-state expectations', async () => {
  const names = ['resultsAgree', 'scoresAgree', 'statisticsLive', 'registriesDiffer'];
  for (let i = 0; i < names.length; i++) {
    const id = `A-SC011-${String(i + 1).padStart(3, '0')}`;
    const row = manifest.assertions.find(a => a.id === id)!;
    expect(row.bdd.length).toBe(1);
    const driver = row.bdd[0];
    expect(driver.path).toBe('tests/querydriver/differential.go');
    const bytes = await Bun.file(resolve(repo, driver.path)).bytes();
    const bodies = driver.bodies.map(b => Buffer.from(bytes.subarray(b.start, b.end)).toString());
    expect(bodies.some(b => b.startsWith(`func (w *differentialWorld) ${names[i]}(`))).toBe(true);
    for (const path of ['sequence.json', 'queries.json']) expect(driver.checks?.some(c => c.path === `testdata/fixtures/differential/${path}`)).toBe(true);
    expect(row.native.some(n => n.package === './tests/querydriver' && n.tests.includes('TestDifferentialReviewedMismatches'))).toBe(true);
  }
});

test('codec assertions pin shared canonical callbacks and unchanged independent inputs', async () => {
  const callbacks = ['recordsEqual', 'reencodeAll', 'provenance', 'contexts', 'defects', 'invalidEncode', 'reuse', 'majors', 'privatePublic', 'digestWidths'];
  for (let i = 0; i < callbacks.length; i++) {
    const id = `A-SC025-${String(i + 1).padStart(3, '0')}`;
    const row = manifest.assertions.find(a => a.id === id)!;
    expect(row).toBeDefined();
    expect(row.bdd.length).toBeGreaterThan(0);
    for (const driver of row.bdd) {
      expect(driver.path).toBe('tests/formatdriver/steps.go');
      const bytes = await Bun.file(resolve(repo, driver.path)).bytes();
      const bodies = driver.bodies.map(b => Buffer.from(bytes.subarray(b.start, b.end)).toString());
      expect(bodies.some(b => b.startsWith(`func (w *world) ${callbacks[i]}(`))).toBe(true);
      expect(driver.checks?.some(c => c.path === 'testdata/fixtures/format/cases.json')).toBe(true);
      expect(driver.checks?.filter(c => c.path.endsWith('.cbor.gz')).length).toBe(95);
    }
    if (id === 'A-SC025-007') {
      expect(row.bdd.some(d => d.expression === '^encoded objects retain no unused backing buffer capacity$')).toBe(true);
    }
    expect(row.native.length).toBeGreaterThan(0);
  }
});

test('surface-query assertions pin canonical execution and reviewed expectations', async () => {
  for (const [id, callback] of [['A-SC021-001', 'documentsMatch'], ['A-SC021-002', 'rankingAndHighlights']]) {
    const row = manifest.assertions.find(a => a.id === id)!;
    expect(row.bdd.length).toBe(1);
    const driver = row.bdd[0];
    expect(driver.path).toBe('tests/querydriver/surface.go');
    const bytes = await Bun.file(resolve(repo, driver.path)).bytes();
    const bodies = driver.bodies.map(b => Buffer.from(bytes.subarray(b.start, b.end)).toString());
    expect(bodies.some(b => b.startsWith(`func (w *queryWorld) ${callback}(`))).toBe(true);
    expect(Buffer.from(bytes).toString().split('\n')[driver.registration_line - 1]).toContain(`.Step(\`${driver.expression}\`, w.${callback})`);
    const run = bodies.find(b => b.startsWith('func (w *queryWorld) runQueries('))!;
    expect(run).toContain('index.BuildGeneration');
    expect(run).toContain('w.engine.ResolveReference');
    expect(driver.checks?.some(c => c.path === 'testdata/fixtures/query/expected.json')).toBe(true);
    expect(row.native.some(n => n.package === './tests/querydriver' && n.tests.includes('TestSurfaceReviewedMismatches'))).toBe(true);
    if (id === 'A-SC021-002') {
      const body = bodies.find(b => b.startsWith('func (w *queryWorld) rankingAndHighlights('))!;
      for (const marker of ['w.engine.Data', 'q.Highlights', 'utf16.Encode', 'utf16.Decode', 'u.End > len(units)']) expect(body).toContain(marker);
    }
  }
});

test('filter assertions pin canonical callbacks and independent expectations', async () => {
  const callbacks: Record<string, string> = {
    'A-SC027-001': 'fieldsMatch', 'A-SC027-002': 'requestsMatch',
    'A-SC027-003': 'countsMatch', 'A-SC027-004': 'onlyNamedLeaf',
    'A-SC027-005': 'afterMatches', 'A-SC027-006': 'equalsFullRebuild',
    'A-SC027-007': 'conflictFails', 'A-SC027-009': 'occurrenceStorage',
  };
  for (const [id, callback] of Object.entries(callbacks)) {
    const row = manifest.assertions.find(a => a.id === id)!;
    expect(row.bdd.length).toBe(1);
    const driver = row.bdd[0];
    expect(driver.path).toBe('tests/querydriver/filters.go');
    const bytes = await Bun.file(resolve(repo, driver.path)).bytes();
    const bodies = driver.bodies.map(b => Buffer.from(bytes.subarray(b.start, b.end)).toString());
    expect(bodies.some(b => b.startsWith(`func (w *filterWorld) ${callback}(`))).toBe(true);
    expect(Buffer.from(bytes).toString().split('\n')[driver.registration_line - 1]).toContain(`.Step(\`${driver.expression}\`, w.${callback})`);
    expect(driver.checks?.some(c => c.path === 'tests/querydriver/compact.go')).toBe(true);
    if (id === 'A-SC027-004') {
      const body = bodies.find(b => b.startsWith('func (w *filterWorld) onlyNamedLeaf('))!;
      for (const marker of ['i < 4096', 'len(leaves) < 3', 'row.Body.Chunked', 'search.Options{CacheBytes: -1}', '!reflect.DeepEqual(f.calls, route)']) expect(body).toContain(marker);
    }
    if (['A-SC027-001', 'A-SC027-002', 'A-SC027-003', 'A-SC027-005', 'A-SC027-006'].includes(id)) {
      expect(row.native.some(n => n.package === './tests/querydriver' && n.tests.includes('TestFilterReviewedMismatches'))).toBe(true);
    }
  }
});

test('native bindings use checker-relative package names', () => {
  for (const row of manifest.assertions) {
    for (const driver of row.native) {
      expect(driver.package).toBe('./' + driver.path.slice(0, driver.path.lastIndexOf('/')));
    }
  }
});

test('release assertions pin the shared validator and named failure inventory', async () => {
  for (const id of ['A-SC017-001', 'A-SC017-002', 'A-SC017-003']) {
    const row = manifest.assertions.find(a => a.id === id)!;
    expect(row.bdd.length).toBe(id === 'A-SC017-001' ? 2 : 1);
    for (const driver of row.bdd) {
      expect(driver.path).toBe('tests/releasedriver/steps.go');
      const bytes = await Bun.file(resolve(repo, driver.path)).bytes();
      const registration = Buffer.from(bytes).toString().split('\n')[driver.registration_line - 1];
      expect(registration).toContain(`.Step(\`${driver.expression}\`,`);
    }
    if (id === 'A-SC017-001') {
      const inventory = row.native.find(n => n.package === './internal/specseed');
      expect(inventory?.path).toBe('internal/specseed/driver_assertions_test.go');
      expect(inventory!.tests).toEqual(['TestInventoryDriverFailures', 'TestInventoryDriverAliases', 'TestInventoryDriverSymlink']);
      for (const driver of row.bdd) {
        expect(driver.checks?.map(c => c.path)).toEqual(['internal/specseed/inventory.go', 'internal/specseed/driver_assertions.go']);
      }
    }
  }
});

test('field checkpoint assertions pin durable reopen and configured emission', async () => {
 for(const [id,callback] of [['A-SC029-012','checkpoint'],['A-SC029-013','checkpoint'],['A-SC029-014','checkpoint'],['A-SC029-015','selection']]){
  const row=manifest.assertions.find(a=>a.id===id)!;expect(row.bdd.length).toBe(1);
  const d=row.bdd[0];expect(d.path).toBe('tests/querydriver/field_checkpoint.go');
  const bytes=await Bun.file(resolve(repo,d.path)).bytes(),source=Buffer.from(bytes).toString();
  const bodies=d.bodies.map(b=>Buffer.from(bytes.subarray(b.start,b.end)).toString());
  expect(bodies.some(b=>b.startsWith(`func (w *fieldCheckpointWorld) ${callback}(`))).toBe(true);
  expect(source.split('\n')[d.registration_line-1]).toContain(`.Step(\`${d.expression}\`, w.${callback})`);
  for(const marker of ['build.SavePlan','build.DecodePlan','state.Open','publish.CheckPlan','publish.VerifyCandidate','tx.Commit','config', 'fieldCheckpointFull']) expect(source).toContain(marker==='config'?'state.CodeConfigChangeRequiresComplete':marker);
  for(const path of ['tests/querydriver/field_checkpoint_observation.go','tests/querydriver/field_checkpoint_fixture_test.go','tests/querydriver/field_checkpoint_scenarios_test.go','specs/features/searchable-text.feature'])expect(d.checks?.some(c=>c.path===path)).toBe(true);
  expect(row.native.some(n=>n.package==='./tests/querydriver'&&n.tests.includes('TestFieldCheckpointReviewedMismatches'))).toBe(true);
 }
});

test('field input assertions pin canonical local coordinates and sparse statistics', async () => {
 const callbacks:Record<string,string[]>={
 'A-SC029-001':['local'], 'A-SC029-002':['boundaries'], 'A-SC029-003':['fieldPostings'], 'A-SC029-004':['invalidFields'], 'A-SC029-005':['derivedLocal','absent'], 'A-SC029-006':['invalidSelections'], 'A-SC029-007':['manifest'], 'A-SC029-008':['manifest'], 'A-SC029-009':['reader'], 'A-SC029-010':['emission'],
 };
 for(const [id,names] of Object.entries(callbacks)){
  const row=manifest.assertions.find(a=>a.id===id)!;
  expect(row.bdd.length).toBe(names.length);
  for(const [i,d] of row.bdd.entries()){
   expect(d.path).toBe('tests/querydriver/fields.go');
   const bytes=await Bun.file(resolve(repo,d.path)).bytes(),source=Buffer.from(bytes).toString();
   const bodies=d.bodies.map(b=>Buffer.from(bytes.subarray(b.start,b.end)).toString());
   expect(bodies.some(b=>b.startsWith(`func (w *plainFieldWorld) ${names[i]}(`))).toBe(true);
   expect(source.split('\n')[d.registration_line-1]).toContain(`.Step(\`${d.expression}\`, w.${names[i]})`);
   for(const path of ['tests/querydriver/fields_observation.go','tests/querydriver/fields_scenarios_test.go','specs/features/searchable-text.feature','tests/querydriver/defects.go'])expect(d.checks?.some(c=>c.path===path)).toBe(true);
   for(const marker of ['index.BuildTerms','index.AnalyseDocument','index.BuildGeneration','format.StatRow','format.CodeUnsupportedMajor'])expect(source).toContain(marker);
   expect(row.native.some(n=>n.package==='./tests/querydriver'&&n.tests.includes('TestFieldFixtureContracts')&&n.tests.includes('TestFieldReviewedMismatches'))).toBe(true);
  }
 }
});

test('index assertions pin canonical exports, independent closure and exact descriptor routes', async () => {
 for (const [id, callback] of [['A-SC026-001','identical'],['A-SC026-002','reachable'],['A-SC026-003','reviewedQueries'],['A-SC026-004','locality'],['A-SC026-005','dataFetchesFragment']]) {
  const row=manifest.assertions.find(a=>a.id===id)!;
  expect(row.bdd.length).toBe(1);
  const driver=row.bdd[0];expect(driver.path).toBe('tests/querydriver/index.go');
  const bytes=await Bun.file(resolve(repo,driver.path)).bytes();
  const bodies=driver.bodies.map(b=>Buffer.from(bytes.subarray(b.start,b.end)).toString());
  expect(bodies.some(b=>b.startsWith(`func (w *indexWorld) ${callback}(`))).toBe(true);
  for (const name of ['indexFiles','indexClosure','indexRoute']) expect(bodies.some(b=>b.startsWith(`func ${name}(`))).toBe(true);
  expect(Buffer.from(bytes).toString().split('\n')[driver.registration_line-1]).toContain(`.Step(\`${driver.expression}\`, w.${callback})`);
  for (const path of ['tests/querydriver/index_observation.go','tests/querydriver/defects.go','tests/querydriver/temp_test.go','testdata/fixtures/index/corpus.json','testdata/fixtures/index/expected.json']) expect(driver.checks?.some(c=>c.path===path)).toBe(true);
  expect(row.native.some(n=>n.package==='./tests/querydriver' && n.tests.includes('TestIndexReviewedMismatches') && n.tests.includes('TestIndexFixtureContracts'))).toBe(true);
  const source=Buffer.from(bytes).toString();
  for (const marker of ['index.BuildGeneration','index.NewOutput','slices.Reverse','os.SameFile','4096','CacheBytes: -1','w.engine.Query','w.engine.Data']) expect(source).toContain(marker);
  const closure=bodies.find(b=>b.startsWith('func indexClosure('))!;
  expect(closure).not.toContain('index.PublicReferences(');
  expect(closure).not.toContain('search.Verify(');
 }
});

test('malformed-object assertions pin canonical data/query failures and same-engine retry', async () => {
 for (const [id, callback] of [['A-SC005-001','typedFailure'],['A-SC005-002','noPartialResult'],['A-SC005-003','notRetained']]) {
  const row=manifest.assertions.find(a=>a.id===id)!;
  expect(row.bdd.length).toBe(1);
  const driver=row.bdd[0];expect(driver.path).toBe('tests/querydriver/defects.go');
  const bytes=await Bun.file(resolve(repo,driver.path)).bytes();
  const bodies=driver.bodies.map(b=>Buffer.from(bytes.subarray(b.start,b.end)).toString());
  for (const name of [callback,'given','generation','execute','load','notRetained']) expect(bodies.some(b=>b.startsWith(`func (w *defectWorld) ${name}(`))).toBe(true);
  expect(Buffer.from(bytes).toString().split('\n')[driver.registration_line-1]).toContain(`.Step(\`${driver.expression}\`, w.${callback})`);
  for (const path of ['tests/querydriver/defect_observation.go','tests/querydriver/temp_test.go','testdata/fixtures/format/cases.json','testdata/fixtures/format/fragment.cbor.gz','testdata/fixtures/format/major-3.cbor.gz','testdata/fixtures/format/digest-before-gzip.cbor.gz','testdata/fixtures/format/gzip-truncated.cbor.gz','testdata/fixtures/format/integer-overflow.cbor.gz','testdata/fixtures/format/invalid-span.cbor.gz','testdata/fixtures/format/duplicate-doc-id.cbor.gz','testdata/fixtures/format/decoded-long.cbor.gz']) expect(driver.checks?.some(c=>c.path===path)).toBe(true);
  expect(row.native.some(n=>n.package==='./tests/querydriver' && n.tests.includes('TestDefectReviewedMismatches') && n.tests.includes('TestDefectGoldenContracts'))).toBe(true);
  const source=Buffer.from(bytes).toString();
  for (const marker of ['[]int64{0, -1}','run.engine.Query','run.engine.Data','run.fetcher.count','run.engine.CacheStats','make([]uint32, 4096)','m.Count != 4096','!m.Body.Chunked']) expect(source).toContain(marker);
 }
});

test('protocol assertions pin durable canonical callbacks, faults and observation checks', async () => {
  const callbacks: Record<string, string[]> = {
    'A-SC012-001': ['notAnnounced'], 'A-SC012-002': ['parentReadable'],
    'A-SC012-003': ['notPromoted'], 'A-SC012-004': ['dependencies'],
    'A-SC012-005': ['switched', 'retryCommit'],
    'A-SC013-001': ['candidateMatch'], 'A-SC013-002': ['parentRetry'],
    'A-SC013-003': ['foreignStops'], 'A-SC013-004': ['receiptsRejected'],
    'A-SC018-001': ['journalRecords'], 'A-SC018-002': ['blocked'],
    'A-SC018-003': ['privateRecoverable'], 'A-SC018-004': ['recover', 'promoted'],
    'A-SC018-005': ['rollback'],
  };
  for (const [id, names] of Object.entries(callbacks)) {
    const row = manifest.assertions.find(a => a.id === id)!;
    expect(row.bdd.length).toBe(names.length);
    for (const [i, driver] of row.bdd.entries()) {
      expect(driver.path).toBe('tests/publishdriver/protocol.go');
      const bytes = await Bun.file(resolve(repo, driver.path)).bytes();
      const bodies = driver.bodies.map(b => Buffer.from(bytes.subarray(b.start, b.end)).toString());
      expect(bodies.some(b => b.startsWith(`func (p *protocolWorld) ${names[i]}(`))).toBe(true);
      expect(Buffer.from(bytes).toString().split('\n')[driver.registration_line - 1]).toContain(`.Step(\`${driver.expression}\`, p.${names[i]})`);
      for (const helper of ['prepare', 'observe', 'check', 'run', 'uncertain', 'reopen', 'commit', 'InitialiseProtocol']) {
        expect(bodies.some(b => b.startsWith(`func ${helper}(`) || b.startsWith(`func (p *protocolWorld) ${helper}(`))).toBe(true);
      }
      for (const path of ['tests/publishdriver/protocol_observation.go', 'tests/publishdriver/steps.go', 'tests/publishdriver/temp_test.go']) {
        expect(driver.checks?.some(c => c.path === path)).toBe(true);
      }
      expect(bodies.some(b => b.includes('return h.LocalHost.SwapHead(c, etag, b)') && b.includes('h.ops = append(h.ops, "swap "+etag)'))).toBe(true);
    }
    expect(row.native.some(n => n.package === './tests/publishdriver' && n.tests.includes('TestProtocolReviewedMismatches'))).toBe(true);
  }
});

test('publication-write assertions pin the observing host', async () => {
  for (const [id, path, markers] of [
    ['A-SC007-005', 'tests/publishdriver/steps.go', ['h.ops = append(h.ops, "put "+p)', 'return h.LocalHost.Put(c, p, b)']],
    ['A-SC010-001', 'tests/querydriver/retention.go', ['h.puts = append(h.puts, p)', 'return h.LocalHost.Put(c, p, b)']],
  ] as const) {
    const bytes = await Bun.file(resolve(repo, path)).bytes();
    const row = manifest.assertions.find(a => a.id === id)!;
    const bindings = [...row.bdd, ...row.bdd.flatMap(d => d.checks ?? [])].filter(c => c.path === path);
    expect(bindings.some(c => c.bodies.some(b => markers.every(marker => Buffer.from(bytes.subarray(b.start, b.end)).includes(Buffer.from(marker)))))).toBe(true);
  }
});

test('worker queue pins delegated browser assertions and fixtures', async () => {
  const row = manifest.assertions.find(a => a.id === 'A-SC006-006')!;
  const checks = row.bdd.flatMap(d => d.checks ?? []);
  for (const [path, constants] of [
    ['tests/bdd/reactor_stub_test.go', ['reactorStub', 'reactorBrowserHarness']],
    ['tests/bdd/worker_lifecycle_test.go', ['lifecycleAssertions']],
  ] as [string, string[]][]) {
    const check = checks.find(c => c.path === path);
    expect(check).toBeDefined();
    const bytes = await Bun.file(resolve(repo, path)).bytes();
    for (const name of constants) {
      const declaration = Buffer.from(`const ${name} = `);
      const start = Buffer.from(bytes).indexOf(declaration) + declaration.length;
      expect(start).toBeGreaterThan(declaration.length);
      expect(check!.bodies.some(p => p.start === start && p.end > start)).toBe(true);
    }
  }
});
