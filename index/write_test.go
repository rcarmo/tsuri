package index

import (
	"os"
	"path/filepath"
	"testing"

	"gitea.local/rcarmo/tsuri/analysis"
)

func TestNoOpWriteLeavesHeadUntouched(t *testing.T) {
	e, err := analysis.ExtractHTML("a", []byte(`<html lang="en"><body><p>Salmon river</p></body></html>`))
	if err != nil {
		t.Fatal(err)
	}
	out, err := Build([]Document{{ID: 1, URL: "/a", Extraction: e}}, Options{Lineage: "t"})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	if err := out.Write(dir); err != nil {
		t.Fatal(err)
	}
	head := filepath.Join(dir, "head.json")
	before, err := os.Stat(head)
	if err != nil {
		t.Fatal(err)
	}
	if err := out.Write(dir); err != nil {
		t.Fatal(err)
	}
	after, err := os.Stat(head)
	if err != nil {
		t.Fatal(err)
	}
	if !os.SameFile(before, after) || !before.ModTime().Equal(after.ModTime()) {
		t.Fatal("a no-op write replaced head.json")
	}
	entries, _ := os.ReadDir(dir)
	for _, en := range entries {
		if !en.IsDir() && en.Name() != "head.json" {
			t.Fatalf("stray file %s", en.Name())
		}
	}
}
