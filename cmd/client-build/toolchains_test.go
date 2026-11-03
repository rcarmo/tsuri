package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestBuildRequiresPinnedTools(t *testing.T) {
	for _, c := range []struct{ name, file, from, to string }{
		{"tinygo", "tinygo", "0.44.0", "0.42.0"},
		{"go", "tinygo", "go1.27.1", "go1.26.0"},
		{"llvm", "tinygo", "22.1.4", "21.1.0"},
		{"binaryen", "wasm-opt", "131 (version_131)", "130 (version_130)"},
		{"missing compiler", "tinygo", "", ""},
		{"missing optimiser", "wasm-opt", "", ""},
	} {
		t.Run(c.name, func(t *testing.T) {
			root, compiler, _ := compilerFixture(t)
			path := filepath.Join(root, c.file)
			if c.from == "" {
				if err := os.Remove(path); err != nil {
					t.Fatal(err)
				}
			} else {
				data, err := os.ReadFile(path)
				if err != nil {
					t.Fatal(err)
				}
				if !bytes.Contains(data, []byte(c.from)) {
					t.Fatal("version fixture missing")
				}
				if err := os.WriteFile(path, bytes.ReplaceAll(data, []byte(c.from), []byte(c.to)), 0755); err != nil {
					t.Fatal(err)
				}
			}
			if err := build(root, compiler, false); err == nil {
				t.Fatal("unsupported toolchain accepted")
			}
			if _, err := os.Stat(filepath.Join(root, "client/dist")); !os.IsNotExist(err) {
				t.Fatalf("failed toolchain created distribution: %v", err)
			}
		})
	}
}
