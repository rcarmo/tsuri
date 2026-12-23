// Package client embeds the prebuilt browser client, its bootstrap and the
// preview page (TSURI-012). The assets in dist are built by
// cmd/client-build with TinyGo and Binaryen; PROVENANCE.json records how.
package client

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"
)

//go:embed src/bootstrap.js src/sha256.js src/tsuri.js src/worker.js src/wasm_exec.js src/ui.js src/preview.html
var src embed.FS

//go:embed dist
var dist embed.FS

// BootstrapVersion names the bootstrap contract (TSURI-012.6).
const BootstrapVersion = "tsuri-bootstrap-v1"

// Asset is the size and SHA-256 of one client asset.
type Asset struct {
	Digest string `json:"digest"`
	Size   int    `json:"size"`
}

// Provenance is dist/PROVENANCE.json.
type Provenance struct {
	Schema          string           `json:"schema"`
	BuildID         string           `json:"build_id"`
	Runtime         string           `json:"runtime"`
	Go              string           `json:"go"`
	GoExperiment    string           `json:"go_experiment"`
	TinyGo          string           `json:"tinygo"`
	LLVM            string           `json:"llvm"`
	Binaryen        string           `json:"binaryen"`
	Command         []string         `json:"command"`
	OptimiseCommand []string         `json:"optimise_command"`
	Sources         string           `json:"sources"`
	Assets          map[string]Asset `json:"assets"`
}

// ProvenanceSchema is the schema of PROVENANCE.json.
const ProvenanceSchema = "tsuri-client-provenance-v3"

func mustSource(name string) []byte {
	b, err := src.ReadFile("src/" + name)
	if err != nil {
		panic(err) // embedded at build time
	}
	return b
}

// Source returns an embedded client source file.
func Source(name string) ([]byte, error) { return src.ReadFile("src/" + name) }

func inlineSHA256(b []byte) []byte {
	return bytes.Replace(b, []byte("/*@SHA256JS*/"), mustSource("sha256.js"), 1)
}

// BootstrapLimit is the most bytes Bootstrap may return (TSURI-012.5).
const BootstrapLimit = 4096

// Bootstrap returns the tsuri-bootstrap-v1 script for inlining in a page,
// without comment lines, indentation or blank lines.
func Bootstrap() []byte { return compact(inlineSHA256(mustSource("bootstrap.js"))) }

// UI returns the standalone <tsuri-search> Web Component script for inlining or
// serving beside Bootstrap().
func UI() []byte { return compact(mustSource("ui.js")) }

// compact drops whole-line // comments, indentation and blank lines. The
// client sources keep every comment on a line of its own, so no string or
// regular expression changes.
func compact(b []byte) []byte {
	var out []byte
	for _, l := range bytes.Split(b, []byte("\n")) {
		l = bytes.TrimSpace(l)
		if len(l) == 0 || bytes.HasPrefix(l, []byte("//")) {
			continue
		}
		out = append(append(out, l...), '\n')
	}
	return out
}

// AssembleEntry returns tsuri.js for the given sibling assets
// (core.wasm, wasm_exec.js and worker.js).
func AssembleEntry(siblings map[string]Asset) ([]byte, error) {
	for _, n := range Names {
		if _, ok := siblings[n]; !ok && n != Entry {
			return nil, fmt.Errorf("client: no %s", n)
		}
	}
	if len(siblings) != len(Names)-1 {
		return nil, errors.New("client: the entry names exactly three siblings")
	}
	a, err := json.Marshal(siblings) // sorted keys
	if err != nil {
		return nil, err
	}
	b := inlineSHA256(mustSource("tsuri.js"))
	if !bytes.Contains(b, []byte("/*@ASSETS*/{}")) {
		return nil, errors.New("client: tsuri.js has no asset marker")
	}
	return bytes.Replace(b, []byte("/*@ASSETS*/{}"), a, 1), nil
}

// AssetOf returns the size and digest of b.
func AssetOf(b []byte) Asset {
	sum := sha256.Sum256(b)
	return Asset{Digest: hex.EncodeToString(sum[:]), Size: len(b)}
}

// ReadProvenance returns the embedded build provenance.
func ReadProvenance() (Provenance, error) {
	var p Provenance
	b, err := dist.ReadFile("dist/PROVENANCE.json")
	if err != nil {
		return p, errors.New("client: assets are not built; run make client")
	}
	return decodeProvenance(b)
}

func decodeProvenance(b []byte) (Provenance, error) {
	var p Provenance
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&p); err != nil {
		return p, fmt.Errorf("client: PROVENANCE.json: %w", err)
	}
	if err := dec.Decode(new(any)); err != io.EOF {
		return p, errors.New("client: trailing provenance data")
	}
	if p.Schema != ProvenanceSchema {
		return p, fmt.Errorf("client: provenance schema %q", p.Schema)
	}
	if p.Runtime != "tinygo-wasip1" || p.Go != "go1.27.5" || p.GoExperiment != "nojsonv2" || p.TinyGo != "0.45.0" || p.LLVM != "22.1.4" || p.Binaryen != "wasm-opt version 134" || len(p.Command) == 0 || len(p.OptimiseCommand) == 0 {
		return p, errors.New("client: unsupported runtime provenance")
	}
	for _, command := range [][]string{p.Command, p.OptimiseCommand} {
		for _, arg := range command {
			if arg == "" {
				return p, errors.New("client: empty provenance command argument")
			}
		}
	}
	return p, nil
}

// Files returns the client assets to publish with a generation. It fails
// when an embedded asset does not match the provenance record.
func Files() ([]File, error) {
	p, err := ReadProvenance()
	if err != nil {
		return nil, err
	}
	var out []File
	digests := map[string]string{}
	for _, n := range Names {
		b, err := dist.ReadFile("dist/" + n)
		if err != nil {
			return nil, fmt.Errorf("client: %s is not built; run make client", n)
		}
		if AssetOf(b) != p.Assets[n] {
			return nil, fmt.Errorf("client: %s does not match PROVENANCE.json", n)
		}
		digests[n] = p.Assets[n].Digest
		out = append(out, File{Name: n, Data: b})
	}
	if len(p.Assets) != len(Names) || BuildID(digests) != p.BuildID {
		return nil, errors.New("client: PROVENANCE.json build ID does not match the assets")
	}
	return out, nil
}

// PreviewPage returns the page web.Handler serves at / when the output
// has no index.html (TSURI-012.4).
func PreviewPage() []byte {
	page := mustSource("preview.html")
	page = bytes.Replace(page, []byte("/*@BOOTSTRAP*/"), []byte(strings.TrimSpace(string(Bootstrap()))), 1)
	return bytes.Replace(page, []byte("/*@UI*/"), []byte(strings.TrimSpace(string(UI()))), 1)
}
