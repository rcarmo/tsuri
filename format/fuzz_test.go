package format

import (
	"crypto/sha256"
	"fmt"
	"reflect"
	"testing"
)

func FuzzDecodeRecord(f *testing.F) {
	stored, d, err := Encode(&PostingsLeaf{Analyser: "tsuri-analysis-v1", Profile: "en", Terms: []TermPostings{{Key: "heron", Surfaces: []string{"heron"}, Docs: []DocPosting{{DocDelta: 1, WordCount: 1, Runs: []Run{{Weight: 24, Positions: []uint32{0}}}}}}}})
	if err != nil {
		f.Fatal(err)
	}
	f.Add(stored, uint8(d.Kind), d.DecodedSize)
	f.Add([]byte("invalid gzip"), uint8(KindPostings), uint32(16))
	f.Fuzz(func(t *testing.T, data []byte, kind uint8, size uint32) {
		if len(data) > 64<<10 || size > 64<<10 {
			t.Skip()
		}
		desc := Descriptor{Kind: Kind(kind), StoredSize: uint32(len(data)), DecodedSize: size, Digest: fmt.Sprintf("%x", sha256.Sum256(data))}
		record, err := DecodeRecord(desc, data)
		if err != nil {
			if record != nil {
				t.Fatal("failed decode returned partial record")
			}
			return
		}
		encoded, next, err := Encode(record)
		if err != nil {
			t.Fatalf("accepted record cannot encode: %v", err)
		}
		decoded, err := DecodeRecord(next, encoded)
		if err != nil || !reflect.DeepEqual(record, decoded) {
			t.Fatalf("accepted record differs after round trip: %v", err)
		}
	})
}
