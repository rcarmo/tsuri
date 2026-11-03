Feature: Reproducible TinyGo browser assets
  @SC-001 @TSURI-012
  Scenario: The normal client builder compiles and optimises WASM
    When I exercise the client build with controlled TinyGo and Binaryen commands and inherited race flags
    Then it uses the scheduler-free optimised TinyGo pipeline and records both toolchains
    And a failed compiler or optimiser leaves distribution assets unchanged
