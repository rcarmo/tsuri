package main

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
)

// Standalone commands cannot depend on checkout scripts. Maintainer harnesses
// provide the shared worktree root; other runs use project-named disposable work.
func newCLIScratch(protected ...string) (string, error) {
	root := os.Getenv("TSURI_TMP_ROOT")
	if root != "" {
		if !filepath.IsAbs(root) {
			return "", fail(codeUsage, "TSURI_TMP_ROOT must be absolute")
		}
		return makeCLIScratch(root, protected)
	}
	if base := os.Getenv("WORKSPACE_TMP_BASE"); base != "" {
		return makeCLIScratch(filepath.Join(base, "tsuri"), protected)
	}
	inherited := os.Getenv("TMPDIR")
	generic := inherited
	if generic == "" {
		generic = os.TempDir()
	}
	ci := strings.ToLower(os.Getenv("CI"))
	if ci != "" && ci != "0" && ci != "false" {
		base := os.Getenv("RUNNER_TEMP")
		if base == "" {
			base = generic
		}
		return makeCLIScratch(filepath.Join(base, "tsuri"), protected)
	}
	if info, err := os.Stat("/workspace/tmp"); err == nil && info.IsDir() {
		path, err := makeCLIScratch("/workspace/tmp/tsuri", protected)
		if err == nil || !errors.Is(err, os.ErrPermission) {
			return path, err
		}
	}
	return makeCLIScratch(filepath.Join(generic, "tsuri"), protected)
}

func makeCLIScratch(root string, protected []string) (string, error) {
	if !filepath.IsAbs(root) {
		return "", fail(codeUsage, "scratch root must be absolute")
	}
	parent, err := resolve(filepath.Join(root, "build", "cli"))
	if err != nil {
		return "", err
	}
	for _, path := range protected {
		if path == "" {
			continue
		}
		if within(parent, path) || within(path, parent) {
			return "", fail(codeUnsafePath, "disposable CLI work overlaps %s", path)
		}
	}
	if err := os.MkdirAll(parent, 0700); err != nil {
		return "", err
	}
	return os.MkdirTemp(parent, "run-")
}
