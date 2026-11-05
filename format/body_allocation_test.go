package format

import (
	"bytes"
	"testing"
)

func TestBodyPartsCanonicalAndMalformed(t *testing.T) {
	for _, tag := range []byte{0, 1} {
		raw := append([]byte{0x82, tag, 0x59, 0x10, 0x00}, bytes.Repeat([]byte{0x61}, 4096)...)
		gotTag, payload, err := bodyParts(raw)
		if err != nil || gotTag != tag || len(payload) != len(raw)-2 {
			t.Fatalf("tag %d: %v", tag, err)
		}
		if &payload[0] != &raw[2] {
			t.Fatal("body parsing copied canonical payload")
		}
	}
	for name, raw := range map[string][]byte{
		"empty": {}, "short": {0x82, 0x00}, "third": {0x83, 0x00, 0x80, 0x00},
		"extra": {0x82, 0x00, 0x80, 0x00}, "unknown": {0x82, 0x02, 0x80},
		"bad-tag": {0x82, 0x60, 0x80}, "bad-payload": {0x82, 0x00, 0x61},
	} {
		t.Run(name, func(t *testing.T) {
			if _, _, err := bodyParts(raw); err == nil {
				t.Fatalf("accepted %x", raw)
			}
		})
	}
}
