# Scenario IDs are stable. Execution evidence is recorded separately.
Feature: Tsuri generates and serves a live content-addressed static search index
  Tsuri is usable independently of any hosting application.
  An incremental publication replaces affected trees and publishes only live data.
  Each scenario must be linked to its specification and executable evidence before acceptance.

  @TSURI-001 @TSURI-014 @SC-001 @standalone
  Scenario: A public checkout builds and searches an example without private dependencies
    Given a clean tagged Tsuri checkout with its public example corpus
    And no external application checkout or production credentials are available
    And Cgo is disabled and external Pagefind, Rust and Node executables are unavailable during indexing
    When I build the documented CLI and index the example into a new private state and public output
    And I publish the prepared generation using the documented local-filesystem publisher
    And I serve only the public output over HTTP
    Then the browser query "fishing" returns the fixture's expected document
    And the output is searchable without a search API server
    And no private state, source path or publication receipt is served

  @TSURI-002 @SC-002 @extraction
  Scenario: HTML extraction excludes ignored content while preserving visible text
    Given an HTML fixture with adjacent inline text, entities, image alt text and headings
    And the fixture contains ignored, script and style subtrees
    When I analyse it under the pinned extraction profile
    Then the display text, terms, weights and anchors equal the reviewed fixture
    And ignored, script and style text contributes no searchable occurrence

  @TSURI-003 @SC-003 @analysis @native @browser
  Scenario Outline: Native and browser analysis meet the pinned language contract
    Given the public "<profile>" fixture corpus and reviewed analysis vectors
    When native Go and the selected browser runtime analyse every document and query
    Then tokens, stems, variants, positions and spans equal the reviewed vectors
    And the two runtimes produce identical analysis records
    Examples:
      | profile |
      | unknown |
      | en      |
      | pt      |

  @TSURI-004 @TSURI-013 @SC-004 @excerpts @native @browser
  Scenario: Highlight spans survive Unicode and compound-token expansion
    Given a fragment containing decomposed accents, emoji, camelCase and HTML-like text
    And its reviewed display-token and anchor spans
    When I query terms that share a display-token position
    And I request a result excerpt and its anchor sub-results
    Then the marked tokens and section boundaries equal the reviewed fixture
    And no UTF-8 byte offset is used directly as a JavaScript UTF-16 string offset
    And repeated matches mark each display token only once
    And the HTML-like content is rendered as text rather than executed markup

  @TSURI-005 @SC-005 @codec
  Scenario Outline: Malformed public objects fail before partial search results are accepted
    Given a valid manifest whose next required object has "<defect>"
    When I load and decode that object with the default cache and with retention disabled
    Then the query returns the fixture's typed validation failure at its declared descriptor path
    And no partial result is presented as a complete successful search
    And repeating on the same engines fetches the failed object again without pending cache admission
    Examples:
      | defect                      |
      | unsupported format major    |
      | incorrect digest            |
      | truncated encoded object    |
      | integer overflow            |
      | invalid text span           |
      | duplicate document ID       |
      | excessive decoded size      |

  @TSURI-006 @SC-006 @network @browser
  Scenario: A prefix query loads matching ranges and only requested fragments
    Given a fixture with multiple postings leaves and a prefix spanning two adjacent ranges
    And an unrelated third range and three matching result fragments
    When I search for the boundary-spanning prefix in a fresh browser cache
    Then the query fetches all and only its required directory and postings objects
    And the unrelated postings range is not requested
    And no result fragment is requested before its data is requested
    When I request data for the first result
    Then only that result's fragment is fetched
    And a repeated query reuses verified immutable objects
    And overlapping worker calls run in order and recover after a failed call

  @TSURI-007 @SC-007 @incremental
  Scenario: An edit removes old terms and reuses unaffected segments
    Native continuation A-SC007-007 checks title-only reuse of canonical
    chunked body postings, stale-weight/wrong-field rejection, missing
    reachable posting dependencies and exact inventories before host I/O.

    Given a published fixture with stable document IDs and persisted lexical partitions
    And document "a" contains "obsolete" but not "replacement"
    And a routed unchanged body-term leaf among at least three leaves is owned only by document "b" and absent from both versions of "a"
    When I replace document "a" so it contains "replacement" but not "obsolete"
    And I prepare and publish the updated generation
    Then document "a" is absent from a search for "obsolete"
    And document "a" is present in a search for "replacement"
    And existing document IDs are unchanged
    And the unrelated segment retains its object key and is not uploaded
    And the work report shows that only changed search records were analysed

  @TSURI-007 @SC-008 @incremental @noop
  Scenario: A build with unchanged search content does not publish a new head
    Given a successfully published generation and its private checkpoint
    When a new source revision changes only presentation outside searchable content
    And I prepare the same search records using the same profiles
    Then no search object or head write is planned
    And publishing the unchanged plan returns no receipt, performs no host operation and preserves the manifest
    And a hosting application's verified source revision can advance separately

  @TSURI-008 @TSURI-009 @SC-009 @deletion
  Scenario: Removing a document omits deleted segments rather than publishing tombstones
    Given a published corpus with document "a" owning a routed term leaf among at least three canonical leaves
    And document "a" also belongs to a filter and a shared body-term leaf
    When I explicitly remove document "a" and prepare the next generation
    Then the private plan omits the now-empty leaf from the new manifest
    And no empty leaf, tombstone or deletion-delta file is staged for publication
    And the shared postings and filter leaves are replaced without document "a"
    When I search the new published generation
    Then document "a" contributes no result, phrase, facet count, negated-filter match or sort entry
    And no current result references its obsolete fragment
    And obsolete object keys exist only in the private cleanup plan

  @TSURI-008 @TSURI-010 @SC-010 @cache
  Scenario: Retained snapshots remain usable until their documented expiry
    Snapshot loading preserves paths, limits, validation precedence and clock
    sampling. Failed refresh preserves the old snapshot and request; a verified
    replacement clears cache/history without resetting tokens (A-SC010-005).
    Given an old tab pinned to a retained unexpired manifest
    And a new manifest no longer references a removed segment
    When the old tab lazily requests a previously published object
    Then the retained object is still available without being republished
    And a new tab never selects that object through the new manifest
    When the old snapshot expires
    Then the client refreshes its manifest before further lazy requests
    And interval GC matches independent public and private closures, preserves retained snapshots and permits a completed retry

  @TSURI-007 @TSURI-009 @SC-011 @differential
  Scenario: Incremental output agrees with a full logical rebuild
    Given a fixture sequence with insertion, replacement, removal, language change and new metadata fields
    When I publish the sequence incrementally with verified commits and durable ID roots
    And I build the final live corpus from scratch under the same semantic profile
    Then canonical result URLs, ordering, filter counts, phrase matches and excerpts agree for every fixture query
    And scores agree within the specified numerical tolerance
    And all corpus statistics describe only the final live documents
    And the independent live ID assignments differ and removed p3 remains quarantined

  @TSURI-010 @SC-012 @publication
  Scenario: An upload failure cannot expose a manifest with missing objects
    Given a prepared candidate and an expected published parent head
    When an immutable dependency upload fails
    Then neither the candidate manifest nor head is announced as published
    And the parent remains readable
    And the candidate private checkpoint is not promoted
    When I retry the same validated plan successfully
    Then dependencies are verified before the manifest is published
    And the head is conditionally switched only after manifest verification
    And the retried publication promotes private state only after separate commit

  @TSURI-010 @SC-013 @publication
  Scenario: An uncertain head write is reconciled without overwriting a newer publisher
    Given a verified candidate whose conditional head write returned an uncertain network result
    When publication reconciles the uncertain result by reading back the current head
    Then an exact candidate match permits verification to continue
    And an unchanged parent permits the guarded write to be retried
    And any other generation stops publication without unconditional overwrite
    And a dry-run or unverified receipt cannot promote private state

  @TSURI-001 @TSURI-002 @TSURI-013 @SC-014 @standalone
  Scenario: An incomplete directory scan does not delete unseen documents
    Given a previous complete standalone index
    When a subsequent scan cannot read a configured source subtree
    Then the scan fails with a typed incomplete-input error
    And no missing document is inferred to be deleted
    And no new head or private published checkpoint is committed

  @TSURI-012 @SC-016 @performance
  Scenario: The browser runtime choice is supported by measured evidence
    Given the agreed corpus, query suite, browser device and network profile
    When I benchmark the candidate client against the ratified Tsuri performance budgets
    Then the report records compressed client bytes, language bytes and per-query requests
    And it records cold startup, warm and cold latency percentiles and peak worker memory
    And the chosen runtime meets the ratified thresholds or has an explicit reviewed exception
    And compile-only results are not reported as measured browser performance

  @TSURI-014 @SC-017 @traceability
  Scenario: Release verification rejects unimplemented acceptance claims
    Given the release-required requirement and scenario inventory
    When any linked scenario is undefined, pending, skipped or lacks required runtime evidence
    Then release verification fails
    And no requirement is marked verified solely because its Gherkin or test function exists
    And successful evidence identifies the exact source revision, command, toolchain, result counts and scenario IDs

  @TSURI-010 @SC-018 @publication @recovery
  Scenario: A visible but unverified candidate blocks subsequent publication
    Given immutable candidate objects and a manifest were verified and the head was switched
    When a subsequent smoke test fails
    Then a durable private journal records the visible candidate and retained parent
    And subsequent publication is blocked rather than built from an assumed parent head
    And the candidate's private state and receipts remain recoverable outside the public output
    When verification-only recovery succeeds for the same visible candidate after reopening the store
    Then its private checkpoint can be promoted
    And a conditional rollback alternative must reconcile site state separately

  @TSURI-001 @TSURI-010 @SC-019 @standalone @export
  Scenario: A complete export works on an empty static host
    Given an index with reused objects from several prior incremental publications
    When I request a complete export
    And I copy only that export into a fresh empty static destination
    Then every object reachable from the head and manifest exists with the expected digest
    And the compatible client starts and all fixture queries succeed
    And no request requires any previous destination or generation directory

  @TSURI-001 @TSURI-007 @TSURI-010 @SC-020 @consumer
  Scenario: A generic Go consumer integrates without application-specific dependencies
    Given the public Go embedding example and fixture change records
    When one record's searchable content changes and another record's fingerprint does not
    And the example prepares the update through the public library API
    Then only the changed record is reanalysed and only supplied holders are read
    And no external indexing process or temporary HTML site is required
    And the hosting receipt contract controls checkpoint promotion
    And no consumer-specific package is imported by the example or core

  @TSURI-003 @TSURI-004 @TSURI-009 @SC-021 @analysis
  Scenario: Surface and stem collisions preserve the declared query semantics
    Given reviewed fixtures where distinct surface tokens share a stemmed retrieval key
    And the fixtures include diacritic variants and compound parts at shared positions
    When I run exact, prefix and quoted queries under the pinned profile
    Then matched documents and phrase eligibility equal the reviewed expectations
    And variant ranking and highlight spans retain the correct surface occurrences

  @TSURI-005 @TSURI-010 @SC-022 @bootstrap
  Scenario: The bootstrap chooses a compatible client before decoding its manifest
    Given a supported bootstrap head schema naming a newer format and immutable client entry
    When the page's minimal bootstrap reads the head
    Then it loads the trusted compatible entry before that entry decodes the index manifest
    And incompatible bootstrap versions fail with a clear upgrade error
    And an entry outside the configured trusted asset origin and prefix is rejected
