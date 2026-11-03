package main

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLayoutScratchSelectionAndBoundaries(t *testing.T) {
	for _, mode := range []string{"worktree", "override", "runner", "inherited", "relative", "overlap"} {
		t.Run(mode, func(t *testing.T) {
			base := t.TempDir()
			protected := filepath.Join(base, "input")
			if err := os.Mkdir(protected, 0700); err != nil {
				t.Fatal(err)
			}
			t.Setenv("TSURI_TMP_ROOT", "")
			t.Setenv("WORKSPACE_TMP_BASE", "")
			t.Setenv("RUNNER_TEMP", "")
			t.Setenv("CI", "true")
			t.Setenv("TMPDIR", filepath.Join(base, "inherited"))
			expected := filepath.Join(base, "inherited", "tsuri")
			switch mode {
			case "worktree":
				t.Setenv("TSURI_TMP_ROOT", filepath.Join(base, "worktree"))
				t.Setenv("WORKSPACE_TMP_BASE", filepath.Join(base, "ignored"))
				expected = filepath.Join(base, "worktree")
			case "override":
				t.Setenv("WORKSPACE_TMP_BASE", filepath.Join(base, "override"))
				t.Setenv("RUNNER_TEMP", filepath.Join(base, "ignored"))
				expected = filepath.Join(base, "override", "tsuri")
			case "runner":
				t.Setenv("RUNNER_TEMP", filepath.Join(base, "runner"))
				expected = filepath.Join(base, "runner", "tsuri")
			case "relative":
				t.Setenv("WORKSPACE_TMP_BASE", "relative")
			case "overlap":
				t.Setenv("TSURI_TMP_ROOT", protected)
			}
			scratch, err := newCLIScratch(protected)
			if mode == "relative" || mode == "overlap" {
				if err == nil || scratch != "" {
					t.Fatalf("unsafe disposable root: %s %v", scratch, err)
				}
				if entries, err := os.ReadDir(protected); err != nil || len(entries) != 0 {
					t.Fatal("unsafe work touched protected input")
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			defer os.RemoveAll(scratch)
			prefix := filepath.Join(expected, "build", "cli") + string(filepath.Separator)
			if !strings.HasPrefix(scratch, prefix) {
				t.Fatalf("scratch %s outside %s", scratch, prefix)
			}
			info, err := os.Stat(scratch)
			if err != nil || info.Mode().Perm() != 0700 {
				t.Fatalf("disposable directory mode: %v %v", info, err)
			}
		})
	}
}
