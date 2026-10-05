package format

import (
	"bytes"
	"compress/gzip"
	"sync"
	"testing"
)

func gunzipFixture(t testing.TB) ([]byte, []byte) {
	return gunzipPayload(t, bytes.Repeat([]byte("bounded decoder input "), 64))
}

func gunzipPayload(t testing.TB, raw []byte) ([]byte, []byte) {
	t.Helper()
	var buf bytes.Buffer
	w := gzip.NewWriter(&buf)
	if _, err := w.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes(), raw
}

func TestGunzipReuseAllocations(t *testing.T) {
	stored, raw := gunzipFixture(t)
	allocs := testing.AllocsPerRun(20, func() {
		got, err := gunzip(stored, uint32(len(raw)))
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("decode: %v", err)
		}
	})
	if allocs > 7 {
		t.Fatalf("gzip reader work buffers allocated per decode: %.0f; want <=7", allocs)
	}
}

// A-SC025-007: a known decoded bound must not require ReadAll growth buffers.
// This ceiling applies to the same fixture with and without race instrumentation.
func TestGunzipBoundedOutputAllocations(t *testing.T) {
	stored, raw := gunzipFixture(t)
	allocs := testing.AllocsPerRun(50, func() {
		got, err := gunzip(stored, uint32(len(raw)))
		if err != nil || !bytes.Equal(got, raw) {
			t.Fatalf("decode: %v", err)
		}
	})
	if allocs > 4 {
		t.Fatalf("bounded output allocated %.0f objects per decode; want <=4", allocs)
	}
}

func TestGunzipReuseFailureRecovery(t *testing.T) {
	stored, raw := gunzipFixture(t)
	crc := bytes.Clone(stored)
	crc[len(crc)-8] ^= 1
	for _, tc := range []struct {
		name   string
		stored []byte
		size   uint32
		code   Code
	}{
		{"header", []byte("bad"), uint32(len(raw)), CodeTruncated},
		{"trailer", stored[:len(stored)-1], uint32(len(raw)), CodeTruncated},
		{"crc", crc, uint32(len(raw)), CodeTruncated},
		{"small", stored, uint32(len(raw) - 1), CodeSize},
		{"large", stored, uint32(len(raw) + 1), CodeTruncated},
		{"concat", append(bytes.Clone(stored), stored...), uint32(len(raw)), CodeMalformed},
		{"trailing", append(bytes.Clone(stored), 0), uint32(len(raw)), CodeMalformed},
	} {
		t.Run(tc.name, func(t *testing.T) {
			for i := 0; i < 3; i++ {
				if got, err := gunzip(tc.stored, tc.size); got != nil || CodeOf(err) != tc.code {
					t.Fatalf("failure returned %d bytes, %v", len(got), err)
				}
				got, err := gunzip(stored, uint32(len(raw)))
				if err != nil || !bytes.Equal(got, raw) {
					t.Fatalf("recovery: %v", err)
				}
			}
		})
	}
	saved, err := gunzip(stored, uint32(len(raw)))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 8; i++ {
		input, want := gunzipPayload(t, bytes.Repeat([]byte{byte('a' + i)}, 1024+i*512))
		wg.Add(1)
		go func() {
			defer wg.Done()
			first, err := gunzip(input, uint32(len(want)))
			if err != nil {
				t.Errorf("initial concurrent decode: %v", err)
				return
			}
			for j := 0; j < 10; j++ {
				got, err := gunzip(input, uint32(len(want)))
				if err != nil || !bytes.Equal(got, want) {
					t.Errorf("concurrent decode: %v", err)
				}
				if _, err := gunzip(stored, uint32(len(raw))); err != nil {
					t.Errorf("alternate decode: %v", err)
				}
				if !bytes.Equal(first, want) {
					t.Error("later decode overwrote concurrent output")
				}
			}
		}()
	}
	wg.Wait()
	if !bytes.Equal(saved, raw) {
		t.Fatal("later decode overwrote prior output")
	}
}

func TestGunzipIdleOwnership(t *testing.T) {
	for len(idleDecoder) > 0 {
		<-idleDecoder
	}
	stored, raw := gunzipFixture(t)
	if _, err := gunzip(stored, uint32(len(raw))); err != nil {
		t.Fatal(err)
	}
	if len(idleDecoder) != 1 || cap(idleDecoder) != 1 {
		t.Fatal("idle reader bound")
	}
	decoder := <-idleDecoder
	if decoder.input.Size() != 0 || decoder.reader.Header.Name != "" || decoder.reader.Header.Comment != "" || decoder.reader.Header.Extra != nil {
		t.Fatal("idle reader retains input/header")
	}
	idleDecoder <- decoder
	if _, err := gunzip([]byte("bad"), 1); err == nil {
		t.Fatal("invalid header accepted")
	}
	if len(idleDecoder) != 0 {
		t.Fatal("failed reader admitted")
	}
}

func BenchmarkGunzipReuse(b *testing.B) {
	stored, raw := gunzipFixture(b)
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := gunzip(stored, uint32(len(raw))); err != nil {
			b.Fatal(err)
		}
	}
}
