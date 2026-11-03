@SC-014
Feature: Snapshot-bound CLI preparation and publication
  Scenario: A separate command publishes the exact saved candidate
    When the CLI prepares then publishes a canonical generation
    Then its plan is durable and its verified receipt is committed

  Scenario: Complete updates and no-op updates preserve their contracts
    When complete updates replace a site and an unchanged update is repeated
    Then absent sources are removed and the no-op writes nothing

  Scenario: A dry update cannot change private or public state
    When a dry update changes an existing input
    Then the candidate is checked only in disposable scratch

  Scenario: Replaced saved candidates cannot be published
    When a saved CLI plan is replaced before publication
    Then publication reports conflict without creating a host

  Scenario: Visible failures recover or restore their parent
    When an unverified publication is recovered or rolled back
    Then only recovery can commit the verified candidate

  Scenario: An unreadable complete input cannot imply removals
    When a complete scan cannot read a live subtree
    Then private public and saved preparation bytes remain unchanged

  Scenario: JSON Lines contains one unambiguous action per line
    When strict records contain duplicate null-extra or invalid UTF-8 properties
    Then malformed input reports invalid_records with its physical line number
