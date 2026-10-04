package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"testing"
)

const goldenDir = "../testdata/fixtures/format"

type goldenCase struct {
	Name            string          `json:"name"`
	File            string          `json:"file"`
	Descriptor      Descriptor      `json:"descriptor"`
	Code            Code            `json:"code"`
	RequireAnalyser []string        `json:"require_analyser"`
	Record          json.RawMessage `json:"record"`
	CBORSHA256      string          `json:"cbor_sha256"`
}

func TestGoldens(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join(goldenDir, "cases.json"))
	if err != nil {
		t.Fatal(err)
	}
	var set struct{ Cases []goldenCase }
	if err := json.Unmarshal(raw, &set); err != nil {
		t.Fatal(err)
	}
	for _, c := range set.Cases {
		t.Run(c.Name, func(t *testing.T) {
			stored, err := os.ReadFile(filepath.Join(goldenDir, c.File))
			if err != nil {
				t.Fatal(err)
			}
			r, err := DecodeRecord(c.Descriptor, stored)
			if c.Record == nil {
				if CodeOf(err) != c.Code || r != nil {
					t.Fatalf("got %v, %v; want code %s", r, err, c.Code)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			want := NewRecord(c.Descriptor.Kind)
			if err := json.Unmarshal(c.Record, want); err != nil {
				t.Fatal(err)
			}
			got, _ := json.Marshal(r)
			exp, _ := json.Marshal(want)
			if !bytes.Equal(got, exp) {
				t.Fatalf("record\n got %s\nwant %s", got, exp)
			}
			again, d, err := Encode(r)
			if err != nil {
				t.Fatal(err)
			}
			zr, _ := gzip.NewReader(bytes.NewReader(again))
			plain, _ := io.ReadAll(zr)
			if sum := sha256.Sum256(plain); hex.EncodeToString(sum[:]) != c.CBORSHA256 {
				t.Fatalf("re-encoded CBOR differs from golden")
			}
			if _, err := DecodeRecord(d, again); err != nil {
				t.Fatal(err)
			}
			if len(c.RequireAnalyser) == 2 {
				if err := r.(*PostingsLeaf).RequireAnalyser(c.RequireAnalyser[0], c.RequireAnalyser[1]); CodeOf(err) != c.Code {
					t.Fatalf("analyser check: %v, want %s", err, c.Code)
				}
			}
		})
	}
}
