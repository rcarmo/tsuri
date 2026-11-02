@TSURI-007.6 @SC-073
Feature: Prepare a stored candidate without changing the published generation
  Scenario: A first candidate is stored with full-build-equivalent roots
    Given a disjoint source store and public destination
    When a complete initial set is prepared
    Then the unpublished candidate equals a complete build with its assigned IDs

  @TSURI-007.4 @SC-008
  Scenario: Equal fingerprints leave the store unchanged
    Given a committed generation
    When the same documents are prepared again
    Then no object candidate or published pointer is rewritten

  @TSURI-007.3 @SC-007
  Scenario: URL swaps and complete omissions preserve exact roots
    Given a committed generation
    When URLs are swapped and a complete set omits an existing holder
    Then the public and private roots equal a complete build of the final holders

  @TSURI-007.16
  Scenario: A dry run uses only its disjoint scratch store
    Given a committed generation
    When a changed document is prepared as a dry run
    Then the source files are unchanged and the scratch candidate is usable

  @TSURI-007.5 @SC-075
  Scenario: Published retention protects and restores removed holders
    Given a committed generation
    When a holder is removed and restored alongside unknown keys
    Then retained IDs are reserved before allocating the lowest free IDs

  @TSURI-007.1 @SC-074
  Scenario: Shared lookup objects remain live across one-root edits
    Given a committed generation with shared source-key and URL-owner objects
    When one lookup root changes and returns to its previous rows
    Then the global delta and intervals match both complete root closures

  @TSURI-007.2
  Scenario: Configuration changes require complete input
    Given a committed generation
    When the stored metadata selection changes
    Then incomplete input fails and complete input rebuilds exact roots

  @TSURI-007.8
  Scenario: Client declarations and library heads preserve their identity
    Given a generation declaring client files
    When client declarations are inherited or explicitly replaced
    Then entries are not inferred and published paths cannot change bytes

  @TSURI-007.1 @SC-074
  Scenario: Safe candidates survive rejected replacement requests
    Given a prepared journal and candidate
    When malformed no-op and effective replacement requests are submitted
    Then only a validated effective replacement abandons the old journal

  @TSURI-007.3
  Scenario: Invalid identities are rejected without creating the source
    Given a disjoint source store and public destination
    When a source key or URL contains a NUL character
    Then preparation fails before opening the source for mutation

  @TSURI-007.16
  Scenario: A changed source snapshot is reconciled after a read failure
    Given a committed generation
    When a newer committed pointer retires an object from the dry-run snapshot
    Then the stale snapshot fails with conflict instead of source corruption
