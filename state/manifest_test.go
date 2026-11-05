package state

import (
	"gitea.local/rcarmo/tsuri/format"
	"testing"
)

// TSURI-006.6 caps stored manifest bytes; decoded bytes use TSURI-005.5.
func TestStateManifestStoredBudget(t *testing.T) {
	p := pointerFixture(t, 1)
	p.Manifest.StoredSize = format.MaxManifestStoredSize + 1
	if _, e := EncodePointer(p); CodeOf(e) != CodeCorruptState {
		t.Fatal("oversized stored manifest accepted", e)
	}
	p.Manifest.StoredSize = format.MaxManifestStoredSize
	if _, e := EncodePointer(p); e != nil {
		t.Fatal("manifest at stored limit rejected", e)
	}
	p.Manifest.StoredSize = 128
	p.Manifest.DecodedSize = (256 << 10) + 1
	if _, e := EncodePointer(p); e != nil {
		t.Fatal("valid decoded manifest size rejected", e)
	}
}
