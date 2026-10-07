package state

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"io"
	"testing"
)

func TestStreamingSnapshotPreservesJSONBytes(t *testing.T) {
	s := candidate(1, "a")
	expected, err := json.Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	stored, err := Marshal(s)
	if err != nil {
		t.Fatal(err)
	}
	zr, err := gzip.NewReader(bytes.NewReader(stored))
	if err != nil {
		t.Fatal(err)
	}
	actual, err := io.ReadAll(zr)
	if err != nil {
		t.Fatal(err)
	}
	if err := zr.Close(); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(actual, expected) {
		t.Fatal("A-SC029-053 streaming JSON differs")
	}
	if _, err := Unmarshal(stored); err != nil {
		t.Fatal(err)
	}
}
