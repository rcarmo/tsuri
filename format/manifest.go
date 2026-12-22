package format

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

func decodeReferencedRecord(ref FileRef, kind Kind, stored []byte, ctx Context) (Record, error) {
	if !ref.Digest.Valid() {
		return nil, fail(CodeDescriptor, "invalid reference digest")
	}
	if ref.Size == 0 || ref.Size > MaxManifestStoredSize {
		return nil, fail(CodeSize, "reference size outside manifest limits")
	}
	if ref.Path != "manifests/"+string(ref.Digest)+".cbor.gz" {
		return nil, fail(CodeInvalid, "invalid manifest path")
	}
	if len(stored) != int(ref.Size) {
		return nil, fail(CodeSize, "stored manifest length differs")
	}
	sum := sha256.Sum256(stored)
	if hex.EncodeToString(sum[:]) != string(ref.Digest) {
		return nil, fail(CodeDigest, "stored manifest digest differs")
	}
	if len(stored) < 18 {
		return nil, fail(CodeTruncated, "short gzip manifest")
	}
	size := binary.LittleEndian.Uint32(stored[len(stored)-4:])
	d := Descriptor{Kind: kind, Digest: ref.Digest, StoredSize: ref.Size, DecodedSize: size}
	return DecodeRecord(stored, d, ctx)
}

// DecodeManifest opens a top-level manifest referenced by head.json.
func DecodeManifest(ref FileRef, stored []byte) (*Manifest, error) {
	record, err := decodeReferencedRecord(ref, KindManifest, stored, Context{})
	if err != nil {
		return nil, err
	}
	return record.(*Manifest), nil
}

// DecodeProfileIndex opens a per-language ProfileIndex referenced by head.json or Manifest.
func DecodeProfileIndex(ref FileRef, profile string, stored []byte) (*ProfileIndex, error) {
	record, err := decodeReferencedRecord(ref, KindProfileIndex, stored, Context{Analyser: Analyser, Profile: profile})
	if err != nil {
		return nil, err
	}
	return record.(*ProfileIndex), nil
}
