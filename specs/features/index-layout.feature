Feature: One content-defined layout supports updates and reads
  @TSURI-006 @TSURI-007 @SC-070 @native
  Scenario: Incremental generations equal a full rebuild of the same live set
    Given reviewed fixtures for all ten ordered collection roles
    When random upserts and removals retain the same document ID assignment
    Then incremental roots and reachable object bytes equal a full rebuild after every generation
    And applying only exact additions and releases yields the complete reachable closure for every role
    And earlier roots remain readable and unchanged after edits and complete removal
    And unchanged effective documents emit no object or release delta and retain the head
    And full verification accepts each incremental generation and its rebuild
    And a streamed build preserves the canonical roots and object bytes for every collection role
    And collection items validate typed rows without decoding their newly encoded bytes
    And streamed builds reject invalid ordering source errors sink errors and cancellation
    And streamed occurrence assembly preserves canonical term and posting bytes
    And invalid occurrence order word counts and callbacks fail without a root
    And bounded external sorting preserves occurrence output and removes its scratch on every exit
    And the final sorted merge feeds term assembly without a full merged scratch run
    And exhausted final merge runs are removed before later term objects are emitted
    And initial preparation uses external term sorting and preserves complete-generation bytes
    And initial preparation spools analysed fields without retaining corpus term arrays
    And initial scratch is disjoint and a new dry run scratch directory is created safely
    And independent initial publication verification externally sorts analysed occurrences
    And independent verification retains no corpus-wide analysed term arrays
    And a change spool snapshots inputs selects last winners and validates them before ordered bounded walks
    And fingerprinting preserves canonical bytes and caller data within one hundred allocations for 300 tokens and anchors
    And extraction bounds temporary style storage and preserves styled inline tokens and anchors
    And gzip decoding allocates exact-size output and preserves bounded failure precedence
    And posting and membership body parsing validates malformed input without copying canonical payload bytes
    And a complete site scan spools each page and seals only after successful enumeration
    And spooled initial preparation reads one extracted document at a time and preserves canonical output and failure safety
    And spooled initial preparation installs emitted fragments and field objects before profile composition finishes
    And completed initial field occurrence streams are removed before the next field is sorted
    And spooled initial document records are streamed from disposable scratch into the private tree
    And independent verification reads spooled inputs and rejects altered or missing inputs before publication
    And independent verification streams derived initial document records without retaining their field keys
    And a durable private input snapshot is streamed verified and never replaces an existing handoff on failure
    And a saved spooled plan reopens and verifies from its private snapshot without retaining all extracted inputs
    And the initial CLI site build uses the spooled path through a separate prepare and publish
    And repeated native statistics lookups use bounded validated rows without weakening contextual checks
    And publication envelope checks release decoded object payloads after validation

  @TSURI-006 @SC-071 @native
  Scenario: Content-defined edits preserve canonical shape and bounded windows
    Given independent role-specific chunk boundary vectors and a tree of at least 10000 rows
    When I apply 1000 deterministic random single-row edits and separate edit windows
    Then cuts match the reviewed role level keys and canonical row bytes
    And chunk limits root size depth ranges counts and aggregates obey the format rules
    And additions and removals each average at most three chunks per level across all 1000 edits
    And intervening unchanged payloads are neither read nor rewritten
    And root growth collapse and descriptor-only diff preserve the exact live collection

  @TSURI-006 @SC-072 @native @benchmark
  Scenario: The full reference corpus meets ratified layout budgets
    Given the complete seeded 65536-page R65k corpus with its reproducible digest
    When the initial build eight mutation batches and seven queries are measured
    Then the corpus binary commands resources and required request traces are identified
    And the retained initial site contains exactly the seeded corpus files
    And the retained mutation inputs match the seeded operation stream
    And retained head manifest and cold query and data phase traces bind the measured generation
    And stored manifest query data and one-page edit costs meet the ratified budgets
    And no-op adds zero public objects or bytes and retains the exact head
    And slices missing measurements mismatched identities and unratified budgets fail acceptance

  @TSURI-006 @TSURI-007 @SC-073 @native
  Scenario: Sparse preparation and delta verification avoid unchanged payloads
    Given a published 10000-page generation and one changed page
    When I prepare and independently verify its candidate delta
    Then one document is analysed and no unchanged document record or fragment is read
    And only changed routes edit windows and permitted transition probes are read
    And roots and exact object and release sets equal the independently rebuilt result
    And forged rows copied children stale totals and incorrect deltas fail before publication
    And snapshot conflicts and incomplete configuration changes fail without mutation

  @TSURI-007 @TSURI-008 @SC-074 @native @fault
  Scenario: Durable operation failures resolve without mixed generations
    Given returned-error and abrupt-exit injection at every durable operation boundary
    When preparation publication commit and collection are interrupted and reopened
    Then Settle Recover or Rollback resolves exactly the parent or candidate generation
    And a visible unverified candidate blocks publication and rollback revokes its receipt first
    And collection resumes its exact durable intent and deletes only owned unreferenced objects
    And dry runs preserve source and host bytes and unresolved intents block incompatible operations

  @TSURI-007 @TSURI-008 @SC-075 @native
  Scenario: Retention quarantines IDs and preserves returning holders
    Given removed IDs and retained generations on both sides of their release revisions
    When returning holders and new source keys are allocated together
    Then retained generations prevent protected IDs passing to another holder
    And returning protected holders restore their IDs before new-key allocation
    And eligible IDs are allocated lowest first to new keys in byte order without a record scan
    And uint32 exhaustion returns id_exhausted without partial assignments or registry changes
