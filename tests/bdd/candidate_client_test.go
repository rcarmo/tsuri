//go:build bdd

package bdd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"

	"gitea.local/rcarmo/tsuri/client"
	"gitea.local/rcarmo/tsuri/format"
)

// benchmarkIsolation accepts only an explicit diagnostic opt-out.
func benchmarkIsolation(raw string) (bool, error) {
	switch raw {
	case "":
		return true, nil
	case "1":
		return false, nil
	default:
		return false, fmt.Errorf("TSURI_BENCH_NO_ISOLATION must be empty or 1")
	}
}

func benchmarkQueryMode(fields, limit string) (bool, int, error) {
	if fields != "" && fields != "1" {
		return false, 0, fmt.Errorf("TSURI_BENCH_FIELDS must be empty or 1")
	}
	page := 0
	if limit != "" {
		var err error
		page, err = strconv.Atoi(limit)
		if err != nil || page < 1 || page > 1000 || strconv.Itoa(page) != limit {
			return false, 0, fmt.Errorf("TSURI_BENCH_PAGE_LIMIT must be an integer from 1 to 1000")
		}
	}
	return fields == "1", page, nil
}

// Scenario overrides are installed only by an explicit diagnostic build tag.
var scenarioClientFiles = client.Files

// Explicit diagnostics only. Normal scenarios use the embedded, validated assets.
// An override carries its own asset digests/build ID and never modifies dist.
func benchmarkClientFiles() ([]format.ClientFile, []byte, error) {
	dir := os.Getenv("TSURI_BENCH_CLIENT_DIR")
	if dir == "" {
		files, err := client.Files()
		if err != nil {
			return nil, nil, err
		}
		provenance, err := client.ReadProvenance()
		if err != nil {
			return nil, nil, err
		}
		raw, err := json.Marshal(provenance)
		return files, raw, err
	}
	return diagnosticClientFiles(dir)
}

func diagnosticClientFiles(dir string) ([]format.ClientFile, []byte, error) {
	if !filepath.IsAbs(dir) {
		return nil, nil, fmt.Errorf("diagnostic client directory must be absolute")
	}
	raw, err := os.ReadFile(filepath.Join(dir, "PROVENANCE.json"))
	if err != nil {
		return nil, nil, err
	}
	var p struct {
		Schema  string                  `json:"schema"`
		BuildID string                  `json:"build_id"`
		Assets  map[string]client.Asset `json:"assets"`
	}
	if err = json.Unmarshal(raw, &p); err != nil {
		return nil, nil, err
	}
	if p.Schema != "tsuri-diagnostic-client-v1" || len(p.Assets) != len(format.ClientNames) {
		return nil, nil, fmt.Errorf("invalid diagnostic client metadata")
	}
	files := make([]format.ClientFile, 0, len(format.ClientNames))
	digests := map[string]string{}
	for _, name := range format.ClientNames {
		b, e := os.ReadFile(filepath.Join(dir, name))
		if e != nil {
			return nil, nil, e
		}
		a, ok := p.Assets[name]
		sum := sha256.Sum256(b)
		d := hex.EncodeToString(sum[:])
		if !ok || a.Size != len(b) || a.Digest != d {
			return nil, nil, fmt.Errorf("candidate digest mismatch: %s", name)
		}
		files = append(files, format.ClientFile{Name: name, Data: b})
		digests[name] = d
	}
	if format.ClientBuildID(digests) != p.BuildID {
		return nil, nil, fmt.Errorf("candidate build ID mismatch")
	}
	return files, raw, nil
}
