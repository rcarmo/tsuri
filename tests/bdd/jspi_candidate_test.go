//go:build bdd && jspi

package bdd

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"

	"gitea.local/rcarmo/tsuri/format"
)

// An explicit build tag keeps diagnostic scenario results out of normal gates.
// Lifecycle-only tests need no assets because they do not publish a client site.
func init() {
	scenarioClientFiles = func() ([]format.ClientFile, error) {
		files, provenance, err := diagnosticClientFiles(os.Getenv("TSURI_TEST_CLIENT_DIR"))
		if err != nil {
			return nil, err
		}
		var p struct {
			BuildID string `json:"build_id"`
		}
		if err := json.Unmarshal(provenance, &p); err != nil {
			return nil, err
		}
		sum := sha256.Sum256(provenance)
		fmt.Fprintf(os.Stderr, "DIAGNOSTIC candidate scenarios: build=%s provenance_sha256=%s; no release acceptance\n", p.BuildID, hex.EncodeToString(sum[:]))
		return files, nil
	}
}
