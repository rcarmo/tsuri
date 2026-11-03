package formatdriver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/clientsrc"
)

func TestMain(m *testing.M) {
	if os.Getenv("TSURI_HARNESS") != "codec-bdd" {
		repo, err := filepath.Abs("../..")
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		cmd, err := clientsrc.HarnessCommand(repo, "codec-bdd", "tests")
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
