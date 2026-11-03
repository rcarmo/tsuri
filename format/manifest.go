package format

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
)

// DecodeManifest opens a manifest referenced by a head, which omits decoded size.
func DecodeManifest(ref FileRef, stored []byte) (*Manifest, error) {
	head := Head{Schema: HeadSchema, FormatMajor: Major, Manifest: ref}
	if err := head.validate(); err != nil {
		return nil, err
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
	// The trailer is untrusted. DecodeRecord checks its bounded claim against
	// decompression, framing and CRC before accepting the record.
	size := binary.LittleEndian.Uint32(stored[len(stored)-4:])
	d := Descriptor{Kind: KindManifest, Digest: ref.Digest, StoredSize: ref.Size, DecodedSize: size}
	record, err := DecodeRecord(stored, d, Context{})
	if err != nil {
		return nil, err
	}
	return record.(*Manifest), nil
}
