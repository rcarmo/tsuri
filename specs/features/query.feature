Feature: TSURI-009 filters, negation, facets and typed sorts

  Builds a generation from HTML pages with metadata, filter and sort
  attributes (TSURI-002.12–002.15) and queries it with the native search
  engine (docs/spec/TSURI-009-query.md, filters and sorts).

  @TSURI-002 @TSURI-007 @TSURI-009 @SC-027 @filters @native
  Scenario: Filters, negation, facets and typed sorts follow reviewed expectations across updates
    Given the filter fixture pages in "testdata/fixtures/filters"
    When I extract them and publish a verified generation
    Then each page's fields equal the reviewed fields in "testdata/fixtures/filters/expected.json"
    And the reviewed requests return the reviewed URLs in the reviewed order
    And result occurrence slices are exact-sized and isolated across results and repeated queries
    And the reviewed facet and whole-profile counts are returned
    And a separate filter fixture with at least three leaves reads only the descriptor route for "tag" "birds"
    When I apply the reviewed update and rebuild incrementally
    Then the reviewed post-update requests and counts are returned
    And every reviewed request returns the same results as a full rebuild of the updated pages
    And giving a live number sort field a string value fails with "sort_type_conflict"

  @TSURI-009 @TSURI-012 @SC-030 @compact @native
  Scenario: Compact text results defer all page data until requested
    Given a compact query fixture with three identical matching pages
    When I query every matching page without a display lookup
    Then initial results contain document IDs scores and owned body and field-local matching locations but no URLs
    And equal scores are ordered by document ID ascending
    And a filter-only engine page reads membership without stats values or fragments
    And requesting one result fetches only its stats and values routes and fragment with the original generation reference
    And an explicit engine page returns only selected matching locations while retaining the exact total
