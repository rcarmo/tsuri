//go:build bdd

package clidriver

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/clientsrc"
)

func TestMain(m *testing.M) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	if os.Getenv("TSURI_HARNESS") != "cli-bdd" {
		cmd, err := clientsrc.HarnessCommand(repo, "cli-bdd", "tests")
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
	root, err := clientsrc.WorkRoot(repo)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for name, value := range map[string]string{
		"GOCACHE":        filepath.Join(root, "cache", "go-build"),
		"GOMODCACHE":     filepath.Join(root, "cache", "go-mod"),
		"TSURI_TMP_ROOT": root,
	} {
		if err := os.MkdirAll(value, 0o755); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
		if err := os.Setenv(name, value); err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	}
	os.Exit(m.Run())
}

func TestTemporaryDirectoryPolicy(t *testing.T) {
	scratch := os.Getenv("TSURI_SCRATCH_DIR")
	root := os.Getenv("TSURI_TMP_ROOT")
	for _, pair := range [][2]string{{filepath.Join(root, "tests"), scratch}, {scratch, t.TempDir()}} {
		rel, err := filepath.Rel(pair[0], pair[1])
		if err != nil || !filepath.IsLocal(rel) {
			t.Fatalf("temporary path %s is outside %s: %v", pair[1], pair[0], err)
		}
	}
}
