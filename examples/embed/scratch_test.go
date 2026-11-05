package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestConsumerScratchLeavesNoParents(t *testing.T) {
	base := t.TempDir()
	t.Setenv("TSURI_TMP_ROOT", "")
	t.Setenv("WORKSPACE_TMP_BASE", base)
	scratch, err := exampleScratch(filepath.Join(t.TempDir(), "state"))
	if err != nil {
		t.Fatal(err)
	}
	if filepath.Dir(scratch) != base {
		t.Fatalf("scratch outside disposable base: %s", scratch)
	}
	if err := os.RemoveAll(scratch); err != nil {
		t.Fatal(err)
	}
	entries, err := os.ReadDir(base)
	if err != nil || len(entries) != 0 {
		t.Fatalf("left scratch parents: %v %v", entries, err)
	}
}
