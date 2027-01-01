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

func TestRestoreHeadWithProfiles(t *testing.T) {
	head := headFixture()
	manifest := Descriptor{Digest: head.Manifest.Digest, StoredSize: head.Manifest.Size, DecodedSize: 100, Kind: KindManifest}
	profileDigest := Digest(fmt.Sprintf("%x", sha256.Sum256([]byte("en profile"))))
	head.Profiles = []HeadProfile{{Name: "en", Path: "manifests/" + string(profileDigest) + ".cbor.gz", Digest: profileDigest, Size: 80}}
	want, err := EncodeHead(head)
	if err != nil {
		t.Fatal(err)
	}
	tag := Digest(fmt.Sprintf("%x", sha256.Sum256(want)))
	assets := []Asset{{Path: head.Client.Path, Digest: head.Client.Digest, Size: head.Client.Size}}
	raw, err := RestoreHead(manifest, assets, tag, head.Profiles...)
	if err != nil || !bytes.Equal(raw, want) {
		t.Fatalf("RestoreHead = %s, %v", raw, err)
	}
	got, err := DecodeHead(raw)
	if err != nil || got.FormatMajor != 3 || len(got.Profiles) != 1 || got.Profiles[0] != head.Profiles[0] {
		t.Fatalf("DecodeHead = %+v, %v", got, err)
	}
	if _, err := RestoreHead(manifest, assets, tag); CodeOf(err) != CodeDigest {
		t.Fatalf("RestoreHead without profiles = %v, want CodeDigest", err)
	}
}
