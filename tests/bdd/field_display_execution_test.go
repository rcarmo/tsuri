//go:build bdd

package bdd

import (
	"io"
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/tests/querydriver"
	"github.com/cucumber/godog"
)

// A successful go command with no matching tests must not satisfy acceptance.
func TestFieldDisplayRejectsMissingNativeExecution(t *testing.T) {
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "go"), []byte("#!/bin/sh\nprintf '%s\\n' '{\"Action\":\"pass\",\"Package\":\"gitea.local/rcarmo/tsuri/search\"}'\n"), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	for _, step := range []string{"lazy title display extraction preserves 300 token coordinates within five hundred allocations", "browser query dependencies exclude HTTP TLS and runtime regular expressions"} {
		feature := []byte("Feature: Native display execution admission\n Scenario: Reject absent native execution\n Then " + step + "\n")
		suite := godog.TestSuite{Name: "display-native-admission", ScenarioInitializer: querydriver.InitialiseFieldStorage, Options: &godog.Options{Format: "progress", Output: io.Discard, Strict: true, FeatureContents: []godog.Feature{{Name: "display-native-admission.feature", Contents: feature}}}}
		if suite.Run() == 0 {
			t.Fatalf("accepted successful command without matching native test: %s", step)
		}
	}
}
