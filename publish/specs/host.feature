@SC-012 @SC-013 @SC-074 @TSURI-007.11 @TSURI-007.12
Feature: Confined immutable host and conditional head switches
  Scenario: Immutable files and bounded reads preserve public bytes
    Given a confined local public directory
    When immutable files are written retried read and deleted
    Then bytes limits modification times and path boundaries are enforced

  Scenario: Head switches are guarded across local instances and processes
    Given local hosts sharing one public directory
    When competing conditional head switches run
    Then only one writer wins each precondition and cancellation is honoured

  Scenario: Applied but unsealed head switches report uncertainty
    Given a local host with injected durability failures
    When a head mutation has occurred before failure
    Then read-back resolves its bytes and the failed switch is uncertain
