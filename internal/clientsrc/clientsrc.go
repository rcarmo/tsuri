// Package clientsrc digests the sources of the browser client, so a test
// can tell when client/dist is stale (TSURI-012.2).
package clientsrc

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
)

// Module is the module path.
const Module = "gitea.local/rcarmo/tsuri"

// Files lists, relative to root and sorted, every input of the client
// build: the module's Go files in packages the core imports for wasip1/wasm,
// go.mod, go.sum and the client/src files built into dist.
func Files(root string) ([]string, error) {
	cmd := exec.Command("go", "list", "-deps", "-f", "{{.ImportPath}}\t{{.Dir}}", "./client/go-core")
	cmd.Dir = root
	cmd.Env = append(os.Environ(), "GOOS=wasip1", "GOARCH=wasm", "CGO_ENABLED=0")
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list: %v: %s", err, stderr.Bytes())
	}
	abs, err := filepath.Abs(root)
	if err != nil {
		return nil, err
	}
	files := []string{"go.mod", "go.sum", "cmd/client-build/main.go", "internal/clientsrc/clientsrc.go"}
	for _, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		pkg, dir, _ := strings.Cut(line, "\t")
		if pkg != Module && !strings.HasPrefix(pkg, Module+"/") {
			continue
		}
		entries, err := os.ReadDir(dir)
		if err != nil {
			return nil, err
		}
		for _, e := range entries {
			n := e.Name()
			if e.Type().IsRegular() && strings.HasSuffix(n, ".go") && !strings.HasSuffix(n, "_test.go") {
				rel, err := filepath.Rel(abs, filepath.Join(dir, n))
				if err != nil {
					return nil, err
				}
				files = append(files, filepath.ToSlash(rel))
			}
		}
	}
	for _, n := range []string{"sha256.js", "tsuri.js", "worker.js", "wasm_exec.js"} {
		files = append(files, "client/src/"+n)
	}
	sort.Strings(files)
	return files, nil
}

// Digest returns the SHA-256 of the lines "<path> <sha256>\n" of Files.
func Digest(root string) (string, error) {
	files, err := Files(root)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	for _, f := range files {
		data, err := os.ReadFile(filepath.Join(root, filepath.FromSlash(f)))
		if err != nil {
			return "", err
		}
		sum := sha256.Sum256(data)
		b.WriteString(f + " " + hex.EncodeToString(sum[:]) + "\n")
	}
	sum := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(sum[:]), nil
}
