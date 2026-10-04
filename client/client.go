// Package client embeds the prebuilt browser client and bootstrap
// (TSURI-012).
package client

import (
	"errors"

	"gitea.local/rcarmo/tsuri/format"
)

// Files returns the client assets to publish with a generation.
func Files() ([]format.ClientFile, error) {
	return nil, errors.New("client: assets are not built")
}

// Bootstrap returns the tsuri-bootstrap-v1 script.
func Bootstrap() []byte { return nil }
