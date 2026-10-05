//go:build bdd

package bdd

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/internal/clientsrc"
)

// TestMain keeps browser profiles and os.MkdirTemp scratch beneath the project
// root even when the diagnostic suite is invoked without Make.
func TestMain(m *testing.M) {
	repo, err := filepath.Abs("../..")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	harness := "bdd"
	if os.Getenv("TSURI_BENCH_REPORT") != "" {
		harness = "benchmark"
	}
	if os.Getenv("TSURI_HARNESS") != harness {
		cmd, err := clientsrc.HarnessCommand(repo, harness, "tests")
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
		"TMPDIR":                filepath.Join(os.Getenv("TSURI_SCRATCH_DIR"), "tmp"),
		"XDG_CACHE_HOME":        filepath.Join(root, "cache", "xdg"),
		"TSURI_TMP_ROOT":        root,
		"GOCACHE":               filepath.Join(root, "cache", "go-build"),
		"GOMODCACHE":            filepath.Join(root, "cache", "go-mod"),
		"GOTMPDIR":              filepath.Join(os.Getenv("TSURI_SCRATCH_DIR"), "go"),
		"TINYGOCACHE":           filepath.Join(root, "cache", "tinygo"),
		"BUN_INSTALL_CACHE_DIR": filepath.Join(root, "cache", "bun"),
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
	dir := t.TempDir()
	root := os.Getenv("TSURI_TMP_ROOT")
	scratch := os.Getenv("TSURI_SCRATCH_DIR")
	owned, err := filepath.Rel(filepath.Join(root, "tests"), scratch)
	if err != nil || !filepath.IsLocal(owned) {
		t.Fatalf("invalid harness scratch: %q", scratch)
	}
	rel, err := filepath.Rel(scratch, dir)
	if err != nil || !filepath.IsLocal(rel) {
		t.Fatalf("test scratch outside project root: %q, %v", dir, err)
	}
	if got := os.Getenv("XDG_CACHE_HOME"); got != filepath.Join(root, "cache", "xdg") {
		t.Fatalf("browser/tool cache outside project root: %q", got)
	}
}
