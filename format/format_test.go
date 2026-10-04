package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"io"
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
	// Envelope prefix: array(5) "tsuri" 1 0 kind=4, then a fragment payload
	// [doc_id, url, title, text, spans, anchors].
	prefix := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 0x01, 0x00, 0x04}
	empty := []byte{0x86, 0x00, 0x61, 'u', 0x60, 0x60, 0x80, 0x80}
	for name, payload := range map[string][]byte{
		"map":           {0xa1, 0x01, 0x80},
		"negative":      {0x86, 0x20, 0x61, 'u', 0x60, 0x60, 0x80, 0x80},
		"float":         {0x86, 0xf9, 0x3c, 0x00, 0x61, 'u', 0x60, 0x60, 0x80, 0x80},
		"byte string":   {0x86, 0x00, 0x41, 'u', 0x60, 0x60, 0x80, 0x80},
		"tag":           {0xc0, 0x86, 0x00, 0x61, 'u', 0x60, 0x60, 0x80, 0x80},
		"indefinite":    {0x9f, 0x00, 0x61, 'u', 0x60, 0x60, 0x80, 0x80, 0xff},
		"bad UTF-8":     {0x86, 0x00, 0x61, 0xff, 0x60, 0x60, 0x80, 0x80},
		"null title":    {0x86, 0x00, 0x61, 'u', 0xf6, 0x60, 0x80, 0x80},
		"null spans":    {0x86, 0x00, 0x61, 'u', 0x60, 0x60, 0xf6, 0x80},
		"null anchors":  {0x86, 0x00, 0x61, 'u', 0x60, 0x60, 0x80, 0xf6},
		"undefined":     {0x86, 0x00, 0x61, 'u', 0x60, 0x60, 0x80, 0xf7},
		"false":         {0x86, 0x00, 0x61, 'u', 0x60, 0x60, 0x80, 0xf4},
		"trailing item": append(append([]byte{}, empty...), 0x00),
		"short payload": {0x85, 0x00, 0x61, 'u', 0x60, 0x60, 0x80},
		"null payload":  {0xf6},
	} {
		d, stored := store(t, KindFragment, append(append([]byte{}, prefix...), payload...))
		r, err := DecodeRecord(d, stored)
		if code := CodeOf(err); r != nil || (code != CodeMalformed && code != CodeOverflow) {
			t.Errorf("%s: got %v, %v", name, r, err)
		}
	}
	d, stored := store(t, KindFragment, append(append([]byte{}, prefix...), empty...))
	if _, err := DecodeRecord(d, stored); err != nil {
		t.Fatal(err)
	}
}

func TestNilSlicesEncodeAsEmptyArrays(t *testing.T) {
	stored, d, err := Encode(&Fragment{URL: "u"})
	if err != nil {
		t.Fatal(err)
	}
	zr, _ := gzip.NewReader(bytes.NewReader(stored))
	raw, _ := io.ReadAll(zr)
	if want := []byte{0x85, 0x65, 't', 's', 'u', 'r', 'i', 0x01, 0x00, 0x04, 0x86, 0x00, 0x61, 'u', 0x60, 0x60, 0x80, 0x80}; !bytes.Equal(raw, want) {
		t.Fatalf("encoded % x", raw)
	}
	if _, err := DecodeRecord(d, stored); err != nil {
		t.Fatal(err)
	}
	for _, r := range []Record{&DocValues{}, &Directory{}, &PostingsLeaf{Analyser: "a", Profile: "p"}} {
		if _, _, err := Encode(r); CodeOf(err) != CodeInvalid {
			t.Errorf("%T: %v", r, err)
		}
	}
}

func TestSharedPositionsAcrossRuns(t *testing.T) {
	leaf := &PostingsLeaf{Analyser: "a", Profile: "en", Terms: []TermPostings{{
		Key: "run", Surfaces: []string{"running", "runs"},
		Docs: []DocPosting{{DocDelta: 1, WordCount: 1, Runs: []Run{
			{Weight: 12, Flags: KindCompoundFlag, Surface: 0, Positions: []uint32{0}},
			{Weight: 12, Flags: KindCompoundFlag, Surface: 1, Positions: []uint32{0}},
		}}},
	}}}
	stored, d, err := Encode(leaf)
	if err != nil {
		t.Fatal(err)
	}
	r, err := DecodeRecord(d, stored)
	if err != nil {
		t.Fatal(err)
	}
	occ := r.(*PostingsLeaf).Terms[0].Occurrences()
	if len(occ) != 2 || occ[0].Surface != "running" || occ[1].Surface != "runs" || len(Distinct(occ)) != 1 {
		t.Fatalf("occurrences %+v", occ)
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
