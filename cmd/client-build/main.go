// Command client-build builds the browser client into client/dist with
// TinyGo and Binaryen and records its provenance (TSURI-012.2). Run it from the module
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
	"gitea.local/rcarmo/tsuri/internal/clientsrc"
)

var tinygoArgs = []string{"build", "-target=wasip1", "-buildmode=c-shared", "-scheduler=none", "-opt=z", "-panic=trap", "-no-debug", "-trimpath"}

func tool(name, fallback string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return fallback
}

func run(dir, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0", "GOFLAGS=", "GOEXPERIMENT=nojsonv2")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, stderr.Bytes())
	}
	return out, nil
}

func build(root, compiler string, diagnostic bool) error {
	ver, err := run(root, compiler, "version")
	if err != nil {
		return err
	}
	parts := strings.Fields(string(ver))
	if len(parts) != 12 || parts[0] != "tinygo" || parts[1] != "version" || parts[2] != "0.44.0" || strings.Join(parts[4:], " ") != "(using go version go1.27.1 and LLVM version 22.1.4)" {
		return fmt.Errorf("client requires TinyGo 0.44.0 with Go 1.27.1 and LLVM 22.1.4, got %q", ver)
	}
	optimiser := tool("WASM_OPT", "wasm-opt")
	optVersion, err := run(root, optimiser, "--version")
	if err != nil {
		return err
	}
	binaryen := strings.TrimSpace(string(optVersion))
	if binaryen != "wasm-opt version 131 (version_131)" {
		return fmt.Errorf("client requires Binaryen 131 (version_131), got %q", binaryen)
	}
	tmp := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(tmp) {
		return fmt.Errorf("client build requires absolute harness scratch")
	}
	wasmPath := filepath.Join(tmp, "core.wasm")
	unoptimised := filepath.Join(tmp, "core-unoptimised.wasm")
	args := append([]string{}, tinygoArgs...)
	args = append(args, "-o", unoptimised)
	if diagnostic {
		args = append(args, "-tags=tsurireactorheap")
	}
	args = append(args, "./client/go-core")
	if _, err := run(root, compiler, args...); err != nil {
		return err
	}
	optimiseArgs := []string{"-Oz", "--converge", unoptimised, "-o", wasmPath}
	if _, err := run(root, optimiser, optimiseArgs...); err != nil {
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
	p := client.Provenance{Schema: client.ProvenanceSchema, Runtime: "tinygo-wasip1-jspi", Go: parts[7], GoExperiment: "nojsonv2", TinyGo: parts[2], LLVM: "22.1.4", Binaryen: binaryen,
		Command: append([]string{"tinygo"}, args...), OptimiseCommand: append([]string{"wasm-opt"}, optimiseArgs...), Sources: sources, Assets: map[string]client.Asset{}}
	// Scratch paths do not identify reproducible build inputs.
	for _, command := range [][]string{p.Command, p.OptimiseCommand} {
		for i := range command {
			if command[i] == wasmPath || command[i] == unoptimised {
				command[i] = filepath.Base(command[i])
			}
		}
	}
	digests := map[string]string{}
	for _, n := range client.Names {
		p.Assets[n] = client.AssetOf(files[n])
		digests[n] = p.Assets[n].Digest
	}
	p.BuildID = client.BuildID(digests)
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
	fmt.Printf("client %s: core.wasm %d bytes, TinyGo %s, %s\n", p.BuildID, len(files["core.wasm"]), p.TinyGo, p.Binaryen)
	return nil
}

func main() {
	root := flag.String("root", ".", "module root")
	compiler := flag.String("tinygo", tool("TINYGO", "tinygo"), "TinyGo 0.44.0 executable")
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
	if err := build(*root, *compiler, *diagnostic); err != nil {
		fmt.Fprintln(os.Stderr, "client-build:", err)
		os.Exit(1)
	}
}
