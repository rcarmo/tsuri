package format

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"
)

type golden struct {
	Name       string          `json:"name"`
	File       string          `json:"file"`
	Descriptor Descriptor      `json:"descriptor"`
	Context    Context         `json:"context"`
	Record     json.RawMessage `json:"record"`
	Code       Code            `json:"code"`
	CBORSHA256 string          `json:"cbor_sha256"`
}

func goldens(t *testing.T) []golden {
	t.Helper()
	b, err := os.ReadFile("../testdata/fixtures/format/cases.json")
	if err != nil {
		t.Fatal(err)
	}
	var suite struct {
		Format string
		Cases  []golden
	}
	if err = json.Unmarshal(b, &suite); err != nil {
		t.Fatal(err)
	}
	if suite.Format != "tsuri-format-2" || len(suite.Cases) < 80 {
		t.Fatal("incomplete independent fixtures")
	}
	return suite.Cases
}
func fixture(t *testing.T, g golden) []byte {
	t.Helper()
	b, e := os.ReadFile(filepath.Join("../testdata/fixtures/format", g.File))
	if e != nil {
		t.Fatal(e)
	}
	return b
}

// Reviewed records may specify a subset of fields but every listed array is exact.
func reviewed(t *testing.T, want, got any, path string) {
	t.Helper()
	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)
		if !ok {
			t.Fatalf("%s: expected object, got %v", path, got)
		}
		for k, v := range w {
			reviewed(t, v, g[k], path+"."+k)
		}
	case []any:
		g, ok := got.([]any)
		if !ok || len(w) != len(g) {
			t.Fatalf("%s: expected %v got %v", path, w, got)
		}
		for i := range w {
			reviewed(t, w[i], g[i], path)
		}
	default:
		if !reflect.DeepEqual(want, got) {
			t.Fatalf("%s: expected %v got %v", path, want, got)
		}
	}
}
func TestSC025IndependentGoldens(t *testing.T) {
	kinds := map[Kind]bool{}
	for _, g := range goldens(t) {
		t.Run(g.Name, func(t *testing.T) {
			r, err := DecodeRecord(fixture(t, g), g.Descriptor, g.Context)
			if g.Code != "" {
				if CodeOf(err) != g.Code || r != nil {
					t.Fatalf("want %s and no record, got %v, %v", g.Code, r, err)
				}
				return
			}
			if err != nil {
				t.Fatal(err)
			}
			kinds[r.Kind()] = true
			b, e := json.Marshal(r)
			if e != nil {
				t.Fatal(e)
			}
			var want, got any
			_ = json.Unmarshal(g.Record, &want)
			_ = json.Unmarshal(b, &got)
			reviewed(t, want, got, g.Name)
			raw, e := CanonicalCBOR(r)
			if e != nil {
				t.Fatal(e)
			}
			h := sha256.Sum256(raw)
			if hex.EncodeToString(h[:]) != g.CBORSHA256 {
				t.Fatal("CBOR differs from independent encoder")
			}
			stored, d, e := Encode(r)
			if e != nil {
				t.Fatal(e)
			}
			again, e := DecodeRecord(stored, d, g.Context)
			if e != nil {
				t.Fatal(e)
			}
			other, e := CanonicalCBOR(again)
			if e != nil || !bytes.Equal(raw, other) {
				t.Fatal("round trip changed CBOR", e)
			}
		})
	}
	for _, k := range []Kind{1, 2, 3, 4, 5, 6, 7, 8, 9, 10, 64, 65, 66} {
		if !kinds[k] {
			t.Errorf("kind %d has no valid independent fixture", k)
		}
	}
}
func TestSC025EncodeRejectsInvalid(t *testing.T) {
	cases := []struct {
		name string
		r    Record
		code Code
	}{
		{"nil", nil, CodeInvalid}, {"typed nil", (*Fragment)(nil), CodeInvalid},
		{"UTF8", Fragment{URL: "/", Title: string([]byte{255})}, CodeMalformed},
		{"URL", Fragment{URL: "//evil/"}, CodeInvalid},
		{"empty leaf", TermLeaf{Analyser: Analyser, Profile: "en", Field: "body"}, CodeInvalid},
		{"bad interval", IntervalLeaf{Rows: []IntervalRow{{Digest: Digest(strings.Repeat("a", 64)), Intervals: []Interval{{Added: 2, Released: 1}}}}}, CodeInvalid},
	}
	for _, tt := range cases {
		t.Run(tt.name, func(t *testing.T) {
			b, d, e := Encode(tt.r)
			if CodeOf(e) != tt.code || b != nil || d != (Descriptor{}) {
				t.Fatalf("want %s, got %v %v %v", tt.code, b, d, e)
			}
		})
	}
}
func TestSC025EncodedBackingAllocation(t *testing.T) {
	for _, tc := range goldens(t) {
		if tc.Code != "" {
			continue
		}
		raw := fixture(t, tc)
		record, err := DecodeRecord(raw, tc.Descriptor, tc.Context)
		if err != nil {
			t.Fatalf("%s: %v", tc.Name, err)
		}
		encoded, descriptor, err := Encode(record)
		if err != nil {
			t.Fatalf("%s: encoding failed: %v", tc.Name, err)
		}
		if _, err := DecodeRecord(encoded, descriptor, tc.Context); err != nil {
			t.Fatalf("%s: encoded result invalid: %v", tc.Name, err)
		}
		if cap(encoded) != len(encoded) {
			t.Fatalf("%s: retained buffer capacity %d exceeds stored length %d", tc.Name, cap(encoded), len(encoded))
		}
	}
}

func TestSC025CodecOwnership(t *testing.T) {
	gs := goldens(t)
	var valid golden
	var bad golden
	for _, g := range gs {
		if g.Name == "fragment" {
			valid = g
		}
		if g.Name == "gzip-crc" {
			bad = g
		}
	}
	raw := fixture(t, valid)
	r, e := DecodeRecord(raw, valid.Descriptor, valid.Context)
	if e != nil {
		t.Fatal(e)
	}
	first, d, e := Encode(r)
	if e != nil {
		t.Fatal(e)
	}
	saved := bytes.Clone(first)
	var wg sync.WaitGroup
	for worker := 0; worker < 8; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for i := 0; i < 30; i++ {
				if got, e := DecodeRecord(fixture(t, bad), bad.Descriptor, bad.Context); got != nil || CodeOf(e) != CodeTruncated {
					t.Errorf("bad CRC: %v %v", got, e)
					return
				}
				b, dd, e := Encode(r)
				if e != nil || dd != d || !bytes.Equal(b, saved) {
					t.Errorf("non-deterministic encode %v", e)
					return
				}
				b[0] ^= 255
				got, e := DecodeRecord(raw, valid.Descriptor, valid.Context)
				if e != nil {
					t.Error(e)
					return
				}
				got.(*Fragment).Spans[0].Start = 1
			}
		}()
	}
	wg.Wait()
	if !bytes.Equal(first, saved) {
		t.Fatal("returned gzip overwritten")
	}
	if r.(*Fragment).Spans[0].Start != 0 {
		t.Fatal("decoded record aliases another result")
	}
	for i := range raw {
		raw[i] = 0
	}
	if r.(*Fragment).Text != "Gone fishing 🐟 today" {
		t.Fatal("decoded record aliases input")
	}
}
