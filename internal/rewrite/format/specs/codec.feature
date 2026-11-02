Feature: TSURI-005 object codec
  Every stored object has a deterministic envelope, reviewed typed payload
  and descriptor. Invalid input returns one typed failure and no record.

  @TSURI-005 @SC-025 @A-SC025-001 @A-SC025-002 @A-SC025-003 @A-SC025-004 @A-SC025-005 @A-SC025-008 @A-SC025-009 @A-SC025-010
  Scenario: Independent object fixtures preserve records and failure precedence
    Given independently encoded fixtures for every object kind
    When the codec is exercised against "independent fixtures"
    Then every reviewed codec assertion holds

  @TSURI-005 @SC-025 @A-SC025-006
  Scenario: Encode rejects records that a reader would reject
    Given independently encoded fixtures for every object kind
    When the codec is exercised against "invalid records"
    Then every reviewed codec assertion holds

  @TSURI-005 @SC-025 @A-SC025-007
  Scenario: Concurrent codec reuse keeps caller-owned results independent
    Given independently encoded fixtures for every object kind
    When the codec is exercised against "concurrent ownership"
    Then every reviewed codec assertion holds
