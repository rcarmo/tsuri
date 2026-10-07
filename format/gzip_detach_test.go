package format

import "testing"

func TestEncodeIdleDestinationDetached(t *testing.T) {
	if _, _, err := Encode(gzipCostRecords()[0]); err != nil {
		t.Fatal(err)
	}
	select {
	case compressor := <-idleCompressor:
		defer func() { idleCompressor <- compressor }()
		if compressor.destination.target != nil {
			t.Fatal("A-SC025-009 idle compressor retains caller destination")
		}
	default:
		t.Fatal("idle compressor missing")
	}
}
