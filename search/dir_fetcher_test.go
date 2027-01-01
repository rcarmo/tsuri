//go:build !wasm

package search

import (
	"errors"
	"io/fs"
	"math"
	"os"
	"path/filepath"
	"testing"

	"github.com/rcarmo/tsuri/format"
)

func TestDirFetcher(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(nested, "file"), []byte("fish"), 0o644); err != nil {
		t.Fatal(err)
	}
	f := NewDirFetcher(dir)
	for _, limit := range []int64{4, math.MaxInt64} {
		if b, err := f.Fetch(t.Context(), "nested/file", limit); err != nil || string(b) != "fish" {
			t.Fatalf("Fetch(%d) = %q, %v", limit, b, err)
		}
	}
	for _, limit := range []int64{-1, 0, 3} {
		if _, err := f.Fetch(t.Context(), "nested/file", limit); format.CodeOf(err) != format.CodeSize {
			t.Errorf("Fetch(%d) = %v, want CodeSize", limit, err)
		}
	}
	if _, err := f.Fetch(t.Context(), "nested/missing", 4); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("missing file: %v", err)
	}
	for _, p := range []string{"", ".", "../file", "/file", "nested/../file", "nested\\file", "nested/\x00file", "nested", "nested/file/child"} {
		if _, err := f.Fetch(t.Context(), p, 4); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Fetch(%q) = %v, want fs.ErrInvalid", p, err)
		}
	}
}

func TestDirFetcherRejectsSymlinks(t *testing.T) {
	dir := t.TempDir()
	nested := filepath.Join(dir, "nested")
	if err := os.Mkdir(nested, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(nested, "file")
	if err := os.WriteFile(file, []byte("fish"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(file, filepath.Join(dir, "file-link")); err != nil {
		t.Skipf("cannot create symlinks: %v", err)
	}
	if err := os.Symlink(nested, filepath.Join(dir, "dir-link")); err != nil {
		t.Fatal(err)
	}
	f := NewDirFetcher(dir)
	for _, p := range []string{"file-link", "dir-link/file"} {
		if _, err := f.Fetch(t.Context(), p, 4); !errors.Is(err, fs.ErrInvalid) {
			t.Errorf("Fetch(%q) = %v, want fs.ErrInvalid", p, err)
		}
	}
}
