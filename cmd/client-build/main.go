// Command client-build builds the browser client into client/dist with
// TinyGo and records its provenance (TSURI-012.2). Run it from the module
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
	"regexp"
	"strings"

	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/internal/clientsrc"
)

// tinygoArgs are the core's build flags after "build -o <file>".
var tinygoArgs = []string{"-target", "wasm", "-opt", "z", "-no-debug", "-scheduler", "none", "-buildmode", "c-shared", "./client/core"}

var versionRE = regexp.MustCompile(`tinygo version (\S+) .*\(using go version (go\S+) and LLVM version (\S+)\)`)

func run(dir, name string, args ...string) ([]byte, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("%s %s: %v: %s", name, strings.Join(args, " "), err, stderr.Bytes())
	}
	return out, nil
}

func build(root, tinygo string) error {
	ver, err := run(root, tinygo, "version")
	if err != nil {
		return err
	}
	m := versionRE.FindStringSubmatch(string(ver))
	if m == nil {
		return fmt.Errorf("unrecognised tinygo version %q", ver)
	}
	troot, err := run(root, tinygo, "env", "TINYGOROOT")
	if err != nil {
		return err
	}
	tmp := os.Getenv("TSURI_SCRATCH_DIR")
	if !filepath.IsAbs(tmp) {
		return fmt.Errorf("client build requires absolute harness scratch")
	}
	wasmPath := filepath.Join(tmp, "core.wasm")
	if _, err := run(root, tinygo, append([]string{"build", "-o", wasmPath}, tinygoArgs...)...); err != nil {
		return err
	}
	files := map[string][]byte{}
	if files["core.wasm"], err = os.ReadFile(wasmPath); err != nil {
		return err
	}
	if files["wasm_exec.js"], err = os.ReadFile(filepath.Join(strings.TrimSpace(string(troot)), "targets", "wasm_exec.js")); err != nil {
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
	p := client.Provenance{Schema: client.ProvenanceSchema, TinyGo: m[1], Go: m[2], LLVM: m[3],
		Command: append([]string{"tinygo", "build", "-o", "core.wasm"}, tinygoArgs...), Sources: sources, Assets: map[string]client.Asset{}}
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
	fmt.Printf("client %s: core.wasm %d bytes, tinygo %s\n", p.BuildID, len(files["core.wasm"]), m[1])
	return nil
}

func main() {
	root := flag.String("root", ".", "module root")
	tinygo := flag.String("tinygo", "tinygo", "TinyGo executable")
	diagnosticGC := flag.Bool("diagnostic-gc", false, "diagnostic-only reactor collection and heap scalar exports")
	flag.Parse()
	if *diagnosticGC {
		tinygoArgs = append(tinygoArgs[:len(tinygoArgs)-1], "-tags", "tsurireactorgc", "./client/core")
	}
	if _, err := os.Stat(filepath.Join(*root, "client", "core", "main.go")); err != nil {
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
	if err := build(*root, *tinygo); err != nil {
		fmt.Fprintln(os.Stderr, "client-build:", err)
		os.Exit(1)
	}
}
