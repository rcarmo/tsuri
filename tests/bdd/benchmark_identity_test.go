//go:build bdd

package bdd

import (
	"encoding/json"
	"testing"

	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
)

func TestBenchmarkEmbeddedIdentity(t *testing.T) {
	t.Setenv("TSURI_BENCH_CLIENT_DIR", "")
	// No on-disk dist is available; identity must accompany the embedded bytes.
	t.Chdir(t.TempDir())
	files, raw, err := benchmarkClientFiles()
	if err != nil {
		t.Fatal(err)
	}
	if len(raw) == 0 {
		t.Fatal("benchmark omitted the measured embedded client's provenance")
	}
	var p client.Provenance
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	digests := map[string]string{}
	if len(files) != len(format.ClientNames) || len(p.Assets) != len(files) {
		t.Fatal("incomplete benchmark asset identity")
	}
	for _, f := range files {
		actual := client.AssetOf(f.Data)
		if p.Assets[f.Name] != actual {
			t.Fatalf("benchmark provenance differs from measured %s", f.Name)
		}
		digests[f.Name] = actual.Digest
	}
	if p.BuildID != format.ClientBuildID(digests) {
		t.Fatal("benchmark build ID differs from measured bytes")
	}
}
