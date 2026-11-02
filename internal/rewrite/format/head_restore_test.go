package format

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestRestoreHeadUsesStoredTag(t *testing.T) {
	head := headFixture()
	manifest := Descriptor{Digest: head.Manifest.Digest, StoredSize: head.Manifest.Size, DecodedSize: 100, Kind: KindManifest}
	assets := []Asset{{Path: head.Client.Path, Digest: head.Client.Digest, Size: head.Client.Size}}
	for _, client := range []*FileRef{nil, head.Client} {
		head.Client = client
		want, err := EncodeHead(head)
		if err != nil {
			t.Fatal(err)
		}
		tag := Digest(fmt.Sprintf("%x", sha256.Sum256(want)))
		got, err := RestoreHead(manifest, assets, tag)
		if err != nil || !bytes.Equal(got, want) {
			t.Fatal("wrong reconstructed head", err)
		}
	}
	if _, err := RestoreHead(manifest, assets, Digest(fmt.Sprintf("%x", sha256.Sum256([]byte("wrong"))))); CodeOf(err) != CodeDigest {
		t.Fatal("foreign tag accepted", err)
	}
	manifest.Kind = KindFragment
	if _, err := RestoreHead(manifest, assets, head.Manifest.Digest); err == nil {
		t.Fatal("non-manifest accepted")
	}
}
