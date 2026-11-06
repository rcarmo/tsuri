package main

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/internal/clientsrc"
)

func compilerFixture(t *testing.T) (string, string, string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("controlled command fixtures require a POSIX shell")
	}
	root := t.TempDir()
	put := func(name, text string, mode os.FileMode) {
		t.Helper()
		path := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(text), mode); err != nil {
			t.Fatal(err)
		}
	}
	put("go.mod", "module "+clientsrc.Module+"\n\ngo 1.27.1\n", 0644)
	put("go.sum", "", 0644)
	for _, name := range []string{"client/go-core/main.go", "cmd/client-build/main.go"} {
		put(name, "package main\nfunc main() {}\n", 0644)
	}
	for _, name := range []string{"sha256.js", "tsuri.js", "worker.js", "wasm_exec.js"} {
		data, err := client.Source(name)
		if err != nil {
			t.Fatal(err)
		}
		put("client/src/"+name, string(data), 0644)
	}
	put("tinygo", `#!/bin/sh
set -eu
printf 'tinygo %s\n' "$*" >> "$TOOL_FIXTURE_LOG"
if [ "$1" = version ]; then
 echo 'tinygo version 0.44.0 linux/amd64 (using go version go1.27.1 and LLVM version 22.1.4)'
 exit 0
fi
[ -z "$GOFLAGS" ] || { echo 'native flags leaked into WASM compiler' >&2; exit 8; }
[ "$GOEXPERIMENT" = nojsonv2 ] || { echo 'client JSON implementation is not pinned' >&2; exit 8; }
[ "${TOOL_FIXTURE_FAIL:-}" != compiler ] || exit 9
out=''
while [ "$#" -gt 0 ]; do
 if [ "$1" = -o ]; then shift; out="$1"; fi
 shift
done
printf '\000asm unoptimised' > "$out"
`, 0755)
	put("wasm-opt", `#!/bin/sh
set -eu
printf 'wasm-opt %s\n' "$*" >> "$TOOL_FIXTURE_LOG"
if [ "$1" = --version ]; then echo 'wasm-opt version 131 (version_131)'; exit 0; fi
[ "${TOOL_FIXTURE_FAIL:-}" != optimiser ] || exit 7
out=''
while [ "$#" -gt 0 ]; do
 if [ "$1" = -o ]; then shift; out="$1"; fi
 shift
done
printf '\000asm optimised' > "$out"
`, 0755)
	scratch := filepath.Join(root, "scratch")
	if err := os.Mkdir(scratch, 0755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("TSURI_SCRATCH_DIR", scratch)
	t.Setenv("TOOL_FIXTURE_LOG", filepath.Join(root, "commands.log"))
	t.Setenv("WASM_OPT", filepath.Join(root, "wasm-opt"))
	t.Setenv("GOFLAGS", "-race")
	t.Setenv("GOEXPERIMENT", "jsonv2")
	return root, filepath.Join(root, "tinygo"), scratch
}

func TestBuildTinyGoPipeline(t *testing.T) {
	root, compiler, scratch := compilerFixture(t)
	if err := build(root, compiler, false); err != nil {
		t.Fatalf("A-SC001-002 supported TinyGo build failed: %v", err)
	}
	data, err := os.ReadFile(filepath.Join(root, "client/dist/core.wasm"))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(data, []byte("\x00asm optimised")) {
		t.Fatalf("unoptimised core published: %q", data)
	}
	raw, err := os.ReadFile(filepath.Join(root, "client/dist/PROVENANCE.json"))
	if err != nil {
		t.Fatal(err)
	}
	var p map[string]any
	if err := json.Unmarshal(raw, &p); err != nil {
		t.Fatal(err)
	}
	for key, want := range map[string]string{"schema": "tsuri-client-provenance-v3", "runtime": "tinygo-wasip1-jspi", "tinygo": "0.44.0", "go": "go1.27.1", "llvm": "22.1.4", "binaryen": "wasm-opt version 131 (version_131)", "go_experiment": "nojsonv2"} {
		if p[key] != want {
			t.Fatalf("%s: got %v want %s", key, p[key], want)
		}
	}
	for key, want := range map[string][]string{
		"command":          {"tinygo", "build", "-target=wasip1", "-buildmode=c-shared", "-scheduler=none", "-opt=z", "-panic=trap", "-no-debug", "-trimpath", "-o", "core-unoptimised.wasm", "./client/go-core"},
		"optimise_command": {"wasm-opt", "-Oz", "--converge", "core-unoptimised.wasm", "-o", "core.wasm"},
	} {
		got, _ := json.Marshal(p[key])
		expected, _ := json.Marshal(want)
		if !bytes.Equal(got, expected) {
			t.Fatalf("%s: got %s want %s", key, got, expected)
		}
	}
	if bytes.Contains(raw, []byte(scratch)) {
		t.Fatal("provenance contains disposable paths")
	}
	sources, err := clientsrc.Digest(root)
	if err != nil {
		t.Fatal(err)
	}
	if p["sources"] != sources {
		t.Fatal("source closure not recorded")
	}
	log, err := os.ReadFile(filepath.Join(root, "commands.log"))
	if err != nil {
		t.Fatal(err)
	}
	for _, s := range []string{"tinygo build -target=wasip1 -buildmode=c-shared -scheduler=none -opt=z -panic=trap -no-debug -trimpath", "wasm-opt -Oz --converge"} {
		if !strings.Contains(string(log), s) {
			t.Fatalf("missing command %s: %s", s, log)
		}
	}
}

func TestBuildToolFailurePreservesAssets(t *testing.T) {
	for _, stage := range []string{"compiler", "optimiser"} {
		t.Run(stage, func(t *testing.T) {
			root, compiler, _ := compilerFixture(t)
			t.Setenv("TOOL_FIXTURE_FAIL", stage)
			dist := filepath.Join(root, "client/dist")
			if err := os.MkdirAll(dist, 0755); err != nil {
				t.Fatal(err)
			}
			before := map[string][]byte{}
			for _, name := range append([]string{"PROVENANCE.json"}, client.Names[:]...) {
				before[name] = []byte("preserved " + name)
				if err := os.WriteFile(filepath.Join(dist, name), before[name], 0644); err != nil {
					t.Fatal(err)
				}
			}
			if err := build(root, compiler, false); err == nil {
				t.Fatalf("%s failure accepted", stage)
			}
			after := map[string][]byte{}
			for name := range before {
				data, err := os.ReadFile(filepath.Join(dist, name))
				if err != nil {
					t.Fatal(err)
				}
				after[name] = data
			}
			if !reflect.DeepEqual(before, after) {
				t.Fatal("failed tool changed distribution assets")
			}
			log, err := os.ReadFile(filepath.Join(root, "commands.log"))
			if err != nil {
				t.Fatal(err)
			}
			command := "tinygo build "
			if stage == "optimiser" {
				command = "wasm-opt -Oz "
			}
			if !strings.Contains(string(log), command) {
				t.Fatalf("%s failure was never exercised: %s", stage, log)
			}
		})
	}
}
