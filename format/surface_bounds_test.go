package format

import (
	"encoding/hex"
	"testing"
)

func TestSurfaceIndexUnsignedBounds(t *testing.T) {
	for _, field := range []string{"7fffffff", "80000000", "ffffffff"} {
		t.Run(field, func(t *testing.T) {
			// Independent canonical envelope with one surface and one occurrence.
			raw, err := hex.DecodeString("8565747375726901000183616162656e8183616181616181830001818400001a" + field + "8100")
			if err != nil {
				t.Fatal(err)
			}
			d, stored := store(t, KindPostings, raw)
			r, err := DecodeRecord(d, stored)
			if r != nil || CodeOf(err) != CodeInvalid {
				t.Fatalf("surface %s accepted or wrong code: %v, %v", field, r, err)
			}
		})
	}
}
