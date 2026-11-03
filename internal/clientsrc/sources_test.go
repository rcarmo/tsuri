package clientsrc

import (
	"slices"
	"sort"
	"strings"
	"testing"
)

func TestClientBuildInputs(t *testing.T) {
	files, err := Files("../..")
	if err != nil {
		t.Fatal(err)
	}
	if !sort.StringsAreSorted(files) {
		t.Fatal("source inputs are not sorted")
	}
	t.Setenv("GOFLAGS", "-race")
	raced, err := Files("../..")
	if err != nil || !slices.Equal(files, raced) {
		t.Fatalf("host race flag changed WASM inputs: %v", err)
	}
	seen := map[string]bool{}
	for _, path := range files {
		if seen[path] {
			t.Fatalf("duplicate input %s", path)
		}
		seen[path] = true
		if strings.HasPrefix(path, "client/dist/") {
			t.Fatalf("generated output is a source input: %s", path)
		}
	}
	for _, path := range []string{"client/assets.go", "client/client.go", "cmd/client-build/main.go", "internal/clientsrc/clientsrc.go", "format/codec.go", "search/snapshot.go", "go.mod", "go.sum", "client/src/worker.js"} {
		if !seen[path] {
			t.Errorf("client build input omitted: %s", path)
		}
	}
}
