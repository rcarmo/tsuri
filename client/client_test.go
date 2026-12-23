package client

import (
	"bytes"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/rcarmo/tsuri/internal/clientsrc"
)

func TestFilesMatchProvenance(t *testing.T) {
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	p, err := ReadProvenance()
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != len(Names) {
		t.Fatalf("asset count %d", len(files))
	}
	for i, file := range files {
		if file.Name != Names[i] || AssetOf(file.Data) != p.Assets[file.Name] {
			t.Fatalf("asset %d differs from its provenance", i)
		}
	}
	if p.Runtime != "tinygo-wasip1" || p.Go != "go1.27.5" || p.GoExperiment != "nojsonv2" || p.TinyGo != "0.45.0" || p.LLVM != "22.1.4" || p.Binaryen != "wasm-opt version 134" || len(p.Command) == 0 || len(p.OptimiseCommand) == 0 {
		t.Fatalf("provenance lacks the toolchain: %+v", p)
	}
}

// TestDistIsCurrent fails when client sources changed after the last
// make client, or when the JavaScript assets differ from their sources.
func TestDistIsCurrent(t *testing.T) {
	p, err := ReadProvenance()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join("..")
	got, err := clientsrc.Digest(root)
	if err != nil {
		t.Fatal(err)
	}
	if got != p.Sources {
		t.Fatalf("client sources digest %s, dist built from %s: run make client", got, p.Sources)
	}
	files, err := Files()
	if err != nil {
		t.Fatal(err)
	}
	byName := map[string][]byte{}
	siblings := map[string]Asset{}
	for _, f := range files {
		byName[f.Name] = f.Data
		if f.Name != Entry {
			siblings[f.Name] = AssetOf(f.Data)
		}
	}
	entry, err := AssembleEntry(siblings)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(entry, byName["tsuri.js"]) {
		t.Fatal("dist/tsuri.js is not the entry assembled from client/src: run make client")
	}
	for _, name := range []string{"worker.js", "wasm_exec.js"} {
		if source, _ := Source(name); !bytes.Equal(source, byName[name]) {
			t.Fatalf("dist/%s differs from source: run make client", name)
		}
	}
}

func TestBootstrapAndPreview(t *testing.T) {
	b := Bootstrap()
	if bytes.Contains(b, []byte("/*@")) || !bytes.Contains(b, []byte(BootstrapVersion)) || !bytes.Contains(b, []byte("function sha256js")) {
		t.Fatal("bootstrap is not assembled")
	}
	ui := UI()
	if !bytes.Contains(ui, []byte("customElements.define('tsuri-search'")) {
		t.Fatal("UI web component is not assembled")
	}
	page := PreviewPage()
	if bytes.Contains(page, []byte("/*@")) || bytes.Count(page, []byte("</script")) != 2 || !bytes.Contains(page, []byte("<tsuri-search")) {
		t.Fatal("preview page is not assembled, or the bootstrap/UI closes its script element")
	}
}

// TestCoreHasNoHTTP keeps network and regexp packages out of the
// query path the browser core links (TSURI-012.5), including the generic CBOR codec.
func TestCoreHasNoHTTP(t *testing.T) {
	for _, pkg := range []string{"../search", "../client/go-core"} {
		cmd := exec.Command("go", "list", "-race=false", "-deps", pkg)
		cmd.Env = append(cmd.Environ(), "GOOS=wasip1", "GOARCH=wasm")
		out, err := cmd.Output()
		if err != nil {
			t.Fatal(err)
		}
		for _, dep := range strings.Fields(string(out)) {
			if dep == "github.com/fxamacker/cbor/v2" || dep == "encoding/json" || dep == "github.com/rivo/uniseg" || dep == "net/http" || dep == "crypto/tls" || dep == "regexp" || dep == "regexp/syntax" {
				t.Fatalf("%s depends on %s", pkg, dep)
			}
		}
	}
	modCmd := exec.Command("go", "list", "-m", "all")
	modOut, err := modCmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(modOut), "fxamacker/cbor") {
		t.Fatalf("module graph still contains fxamacker/cbor:\n%s", modOut)
	}
}

func TestBootstrapFitsItsLimit(t *testing.T) {
	if n := len(Bootstrap()); n > BootstrapLimit {
		t.Fatalf("bootstrap is %d bytes, limit %d", n, BootstrapLimit)
	}
}
