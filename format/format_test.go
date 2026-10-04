package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"testing"
)

// store gzips an envelope given as raw CBOR and returns its descriptor.
func store(t *testing.T, kind Kind, raw []byte) (Descriptor, []byte) {
	t.Helper()
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	zw.Write(raw)
	zw.Close()
	sum := sha256.Sum256(buf.Bytes())
	return Descriptor{Kind: kind, Digest: hex.EncodeToString(sum[:]), StoredSize: uint32(buf.Len()), DecodedSize: uint32(len(raw))}, buf.Bytes()
}

func TestRejectedCBORTypes(t *testing.T) {
	// Envelope prefix: array(5) "tsuri" 1 0 kind=3; then the document-values payload.
	prefix := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 0x01, 0x00, 0x03}
	for name, payload := range map[string][]byte{
		"map":         {0xa1, 0x01, 0x80},
		"negative":    {0x81, 0x81, 0x87, 0x20, 0x60, 0x60, 0x00, 0x60, 0x00, 0x00},
		"float":       {0x81, 0x81, 0x87, 0xf9, 0x3c, 0x00, 0x60, 0x60, 0x00, 0x60, 0x00, 0x00},
		"byte string": {0x81, 0x81, 0x87, 0x00, 0x41, 'x', 0x60, 0x00, 0x60, 0x00, 0x00},
		"tag":         {0xc0, 0x81, 0x80},
		"indefinite":  {0x9f, 0x80, 0xff},
		"bad UTF-8":   {0x81, 0x81, 0x87, 0x00, 0x61, 0xff, 0x60, 0x00, 0x60, 0x00, 0x00},
	} {
		d, stored := store(t, KindDocValues, append(append([]byte{}, prefix...), payload...))
		r, err := DecodeRecord(d, stored)
		if code := CodeOf(err); r != nil || (code != CodeMalformed && code != CodeOverflow) {
			t.Errorf("%s: got %v, %v", name, r, err)
		}
	}
	// The empty document-values record is accepted with the same prefix.
	d, stored := store(t, KindDocValues, append(prefix, 0x81, 0x80))
	if _, err := DecodeRecord(d, stored); err != nil {
		t.Fatal(err)
	}
}

func TestChecksumFailure(t *testing.T) {
	d, stored := store(t, KindDocValues, []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 0x01, 0x00, 0x03, 0x81, 0x80})
	stored = append([]byte{}, stored...)
	stored[len(stored)-5] ^= 0xff // CRC-32
	sum := sha256.Sum256(stored)
	d.Digest = hex.EncodeToString(sum[:])
	if _, err := DecodeRecord(d, stored); CodeOf(err) != CodeTruncated {
		t.Fatalf("got %v", err)
	}
}
