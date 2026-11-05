package main

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"gitea.local/rcarmo/tsuri/state"
)

// exampleScratch selects disposable storage without invoking repository tools.
func exampleScratch(protected ...string) (string, error) {
	root := os.Getenv("TSURI_TMP_ROOT")
	ephemeral := root == ""
	fallback := false
	if root == "" {
		base := os.Getenv("WORKSPACE_TMP_BASE")
		ci := strings.ToLower(strings.TrimSpace(os.Getenv("CI")))
		if base == "" && ci != "" && ci != "0" && ci != "false" {
			base = os.Getenv("RUNNER_TEMP")
			if base == "" {
				base = os.TempDir()
			}
		}
		if base == "" {
			if info, err := os.Stat("/workspace/tmp"); err == nil && info.IsDir() {
				base = "/workspace/tmp"
				fallback = true
			}
		}
		if base == "" {
			base = os.TempDir()
		}
		root = filepath.Join(base, "tsuri")
	}
	create := func(root string) (string, error) {
		if !filepath.IsAbs(root) {
			return "", fmt.Errorf("scratch root must be absolute")
		}
		parent := filepath.Join(root, "build", "embed")
		if ephemeral {
			// An unconfigured consumer owns one disposable directory, without
			// leaving an empty maintainer hierarchy in its temporary directory.
			scratch, err := os.MkdirTemp(filepath.Dir(root), "tsuri-embed-")
			if err != nil {
				return "", err
			}
			for _, dir := range protected {
				if _, err := state.Open(scratch, dir); err != nil {
					_ = os.RemoveAll(scratch)
					return "", err
				}
			}
			return scratch, nil
		}
		for _, dir := range protected {
			if _, err := state.Open(parent, dir); err != nil {
				return "", err
			}
		}
		if err := os.MkdirAll(parent, 0700); err != nil {
			return "", err
		}
		return os.MkdirTemp(parent, "run-")
	}
	scratch, err := create(root)
	if fallback && os.IsPermission(err) {
		return create(filepath.Join(os.TempDir(), "tsuri"))
	}
	return scratch, err
}
