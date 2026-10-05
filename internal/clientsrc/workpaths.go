package clientsrc

import (
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// WorkRoot uses the same maintainer resolver as Make, including CI fallbacks.
// An inherited Make root is already scoped; do not append another namespace.
// HarnessCommand runs the current executable inside a locked scratch slot.
// Callers re-enter only when TSURI_HARNESS differs from their harness name.
func HarnessCommand(repo, name, area string) (*exec.Cmd, error) {
	executable, err := os.Executable()
	if err != nil {
		return nil, err
	}
	args := append([]string{filepath.Join(repo, "tools", "run-harness.sh"), name, area, executable}, os.Args[1:]...)
	cmd := exec.Command("bash", args...)
	cmd.Stdin, cmd.Stdout, cmd.Stderr = os.Stdin, os.Stdout, os.Stderr
	if name == "client" || name == "benchmark" {
		cmd.Env = append(os.Environ(), "TSURI_HARNESS_EXCLUSIVE=1")
	}
	return cmd, nil
}

// RequireWorkPath rejects diagnostic outputs outside the resolved work root.
func RequireWorkPath(root, output string) error {
	if !filepath.IsAbs(root) {
		return fmt.Errorf("absolute work root required")
	}
	absolute, err := filepath.Abs(output)
	if err != nil {
		return err
	}
	relative, err := filepath.Rel(root, absolute)
	if err != nil || relative == "." || !filepath.IsLocal(relative) {
		return fmt.Errorf("diagnostic output outside work root: %s", output)
	}
	return nil
}

func WorkRoot(repo string) (string, error) {
	if root := os.Getenv("TSURI_TMP_ROOT"); root != "" {
		if !filepath.IsAbs(root) {
			return "", fmt.Errorf("temporary root must be absolute")
		}
		return root, nil
	}
	out, err := exec.Command("sh", filepath.Join(repo, "tools", "workpaths.sh"), repo).Output()
	if err != nil {
		return "", fmt.Errorf("resolve temporary root: %w", err)
	}
	root := strings.TrimSpace(string(out))
	if !filepath.IsAbs(root) {
		return "", fmt.Errorf("resolver returned invalid temporary root")
	}
	return root, nil
}
