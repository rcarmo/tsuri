// Command client-build builds the browser client into client/dist with
// Go 1.27.1 and records its provenance (TSURI-012.2). Run it from the module
// root, or through make client.
package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"

	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/clientsrc"
)

var goArgs = []string{"build", "-trimpath", "-buildmode=c-shared", "-ldflags=-s -w"}

func run(dir, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, stderr.Bytes())
	}
	return out, nil
}

func build(root, goTool string, diagnostic bool) error {
	ver, err := run(root, goTool, "version")
	if err != nil {
		return err
	}
	parts := strings.Fields(string(ver))
	if len(parts) < 3 || parts[2] != "go1.27.1" {
		return fmt.Errorf("client requires Go 1.27.1, got %q", ver)
	}
	tmp := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(tmp) {
		return fmt.Errorf("client build requires absolute harness scratch")
	}
	wasmPath := filepath.Join(tmp, "core.wasm")
	args := append([]string{}, goArgs...)
	args = append(args, "-o", wasmPath)
	if diagnostic {
		args = append(args, "-tags=tsurireactorheap")
	}
	args = append(args, "./client/go-core")
	if _, err := run(root, goTool, args...); err != nil {
		return err
	}
	files := map[string][]byte{}
	if files["core.wasm"], err = os.ReadFile(wasmPath); err != nil {
		return err
	}
	if files["wasm_exec.js"], err = client.Source("wasm_exec.js"); err != nil {
		return err
	}
	if files["worker.js"], err = client.Source("worker.js"); err != nil {
		return err
	}
	siblings := map[string]client.Asset{}
	for n, b := range files {
		siblings[n] = client.AssetOf(b)
	}
	if files["tsuri.js"], err = client.AssembleEntry(siblings); err != nil {
		return err
	}
	sources, err := clientsrc.Digest(root)
	if err != nil {
		return err
	}
	p := client.Provenance{Schema: client.ProvenanceSchema, Runtime: "go-wasip1-jspi", Go: parts[2],
		Command: append([]string{"go"}, args...), Sources: sources, Assets: map[string]client.Asset{}}
	// Scratch paths do not identify reproducible build inputs.
	for i := range p.Command {
		if p.Command[i] == wasmPath {
			p.Command[i] = "core.wasm"
		}
	}
	digests := map[string]string{}
	for _, n := range format.ClientNames {
		p.Assets[n] = client.AssetOf(files[n])
		digests[n] = p.Assets[n].Digest
	}
	p.BuildID = format.ClientBuildID(digests)
	pj, err := json.MarshalIndent(p, "", "  ")
	if err != nil {
		return err
	}
	dist := filepath.Join(root, "client", "dist")
	if err := os.MkdirAll(dist, 0o755); err != nil {
		return err
	}
	for n, b := range files {
		if err := os.WriteFile(filepath.Join(dist, n), b, 0o644); err != nil {
			return err
		}
	}
	if err := os.WriteFile(filepath.Join(dist, "PROVENANCE.json"), append(pj, '\n'), 0o644); err != nil {
		return err
	}
	fmt.Printf("client %s: core.wasm %d bytes, Go %s\n", p.BuildID, len(files["core.wasm"]), parts[2])
	return nil
}

func main() {
	root := flag.String("root", ".", "module root")
	goTool := flag.String("go", "go", "Go 1.27.1 executable")
	diagnostic := flag.Bool("diagnostic-heap", false, "diagnostic-only heap and automatic GC counters")
	flag.Parse()
	if _, err := os.Stat(filepath.Join(*root, "client", "go-core", "main.go")); err != nil {
		fmt.Fprintln(os.Stderr, errors.New("client-build: run from the module root"))
		os.Exit(2)
	}
	if os.Getenv("TSURI_HARNESS") != "client" {
		cmd, err := clientsrc.HarnessCommand(*root, "client", "build")
		if err == nil {
			err = cmd.Run()
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, "client-build:", err)
			if exit, ok := err.(*exec.ExitError); ok {
				os.Exit(exit.ExitCode())
			}
			os.Exit(1)
		}
		return
	}
	if err := build(*root, *goTool, *diagnostic); err != nil {
		fmt.Fprintln(os.Stderr, "client-build:", err)
		os.Exit(1)
	}
}
