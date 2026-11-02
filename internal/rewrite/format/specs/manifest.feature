@SC-025 @SC-005 @TSURI-006.9
Feature: Open a manifest using its head reference
  Scenario: Head references open only bounded verified manifests
    Given a canonical manifest and its public file reference
    When the manifest loader validates stored bytes
    Then it accepts the manifest without a decoded size in the head
    And wrong paths sizes digests trailers and kinds return typed errors
