package format

import (
	"bytes"
	"compress/gzip"
	"runtime"
	"testing"
)

func TestGunzipExactAllocationAndFailures(t *testing.T) {
	payload := bytes.Repeat([]byte("garça-🐟-marsh "), 4096)
	var encoded bytes.Buffer
	writer := gzip.NewWriter(&encoded)
	if _, err := writer.Write(payload); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	stored := encoded.Bytes()
	for _, size := range []int{1, 23, 1000, len(payload) - 1, len(payload)} {
		var input bytes.Buffer
		writer := gzip.NewWriter(&input)
		if _, err := writer.Write(payload[:size]); err != nil {
			t.Fatal(err)
		}
		if err := writer.Close(); err != nil {
			t.Fatal(err)
		}
		decoded, _, err := gunzip(input.Bytes(), uint32(size))
		if err != nil || !bytes.Equal(decoded, payload[:size]) {
			t.Fatalf("decode %d: %v", size, err)
		}
		if cap(decoded) != len(decoded) {
			t.Fatalf("decoded capacity = %d, want %d", cap(decoded), len(decoded))
		}
	}
	tests := []struct {
		name string
		data []byte
		size uint32
		code Code
	}{
		{"undersized", stored, uint32(len(payload) - 1), CodeSize},
		{"oversized", stored, uint32(len(payload) + 1), CodeTruncated},
		{"truncated", stored[:len(stored)-3], uint32(len(payload)), CodeTruncated},
		{"trailing", append(bytes.Clone(stored), 1), uint32(len(payload)), CodeMalformed},
	}
	crc := bytes.Clone(stored)
	crc[len(crc)-8] ^= 1
	tests = append(tests, struct {
		name string
		data []byte
		size uint32
		code Code
	}{"crc", crc, uint32(len(payload)), CodeTruncated})
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, _, err := gunzip(tc.data, tc.size)
			if got != nil || CodeOf(err) != tc.code {
				t.Fatalf("got %d bytes and %v, want %s", len(got), err, tc.code)
			}
		})
	}
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	for range 3 {
		got, _, err := gunzip(stored, MaxDecodedSize)
		if got != nil || CodeOf(err) != CodeTruncated {
			t.Fatalf("short declared output: %v", err)
		}
	}
	runtime.ReadMemStats(&after)
	if allocated := after.TotalAlloc - before.TotalAlloc; allocated > 2<<20 {
		t.Fatalf("short streams with maximum declared size allocated %d bytes", allocated)
	}
}
