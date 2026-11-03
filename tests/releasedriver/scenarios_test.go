//go:build bdd

package releasedriver

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/clientsrc"
	"github.com/cucumber/godog"
)

func TestMain(m *testing.M) {
	if os.Getenv("TSURI_HARNESS") != "release-bdd" {
		repo, err := filepath.Abs("../..")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		cmd, err := clientsrc.HarnessCommand(repo, "release-bdd", "tests")
		if err == nil {
			err = cmd.Run()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			if exit, ok := err.(*exec.ExitError); ok {
				os.Exit(exit.ExitCode())
			}
			os.Exit(1)
		}
		os.Exit(0)
	}
	os.Exit(m.Run())
}

func TestReleaseScenario(t *testing.T) {
	selected := 0
	suite := godog.TestSuite{
		Name: "release-validator",
		ScenarioInitializer: func(ctx *godog.ScenarioContext) {
			Initialise(ctx)
			ctx.Before(func(c context.Context, _ *godog.Scenario) (context.Context, error) { selected++; return c, nil })
		},
		Options: &godog.Options{
			Format: "pretty", Paths: []string{filepath.Join("..", "..", "specs", "features", "tsuri-acceptance.feature")},
			Tags: "@SC-017", Strict: true, TestingT: t,
		},
	}
	if suite.Run() != 0 {
		t.Fatal("release-validator scenario failed")
	}
	if selected != 1 {
		t.Fatalf("selected %d release scenarios, want one", selected)
	}
}
