package client

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"
)

// Names is the distribution's canonical asset order.
var Names = [...]string{"core.wasm", "tsuri.js", "wasm_exec.js", "worker.js"}

// Entry names the browser's ES module.
const Entry = "tsuri.js"

// IsPath recognises a content-addressed distribution asset.
func IsPath(path string) bool {
	parts := strings.Split(path, "/")
	if len(parts) != 3 || parts[0] != "client" || len(parts[1]) != 16 {
		return false
	}
	for _, char := range parts[1] {
		if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
			return false
		}
	}
	for _, name := range Names {
		if parts[2] == name {
			return true
		}
	}
	return false
}

// File is one client asset ready for publication.
type File struct {
	Name string
	Data []byte
}

// BuildID hashes the ordered name and digest lines and uses 16 hex digits.
func BuildID(digests map[string]string) string {
	hash := sha256.New()
	for _, name := range Names {
		hash.Write([]byte(name + " " + digests[name] + "\n"))
	}
	return hex.EncodeToString(hash.Sum(nil))[:16]
}
