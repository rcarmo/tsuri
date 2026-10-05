package format

import (
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sync"
	"testing"
	"time"
)

var (
	encodeCostStoredSink     []byte
	encodeCostDescriptorSink Descriptor
)

func gzipCostRecords() []Record {
	leaf := &PostingsLeaf{Analyser: "tsuri-analysis-v1", Profile: "en"}
	for term := 0; term < 32; term++ {
		key := fmt.Sprintf("term%03d", term)
		t := TermPostings{Key: key, Surfaces: []string{key, key + "s"}}
		for doc := 0; doc < 16; doc++ {
			delta := uint32(3)
			if doc == 0 {
				delta = uint32(term + 1)
			}
			t.Docs = append(t.Docs, DocPosting{DocDelta: delta, WordCount: 128, Runs: []Run{
				{Weight: 24, Surface: 0, Positions: []uint32{uint32(term), 3, 5, 7}},
				{Weight: 168, Flags: OriginHeading, Surface: 1, Positions: []uint32{0, 2}},
			}})
		}
		leaf.Terms = append(leaf.Terms, t)
	}
	return []Record{
		&Fragment{DocID: 7, URL: "/fish", Title: "Fish", Text: "fish", Spans: []Span{{End: 4}}},
		leaf,
		&Fragment{DocID: 19, URL: "/water", Title: "Water 🐟", Text: "water", Spans: []Span{{End: 5}}},
	}
}

func BenchmarkEncodeCost(b *testing.B) {
	records := gzipCostRecords()
	for i, name := range []string{"small-fragment", "medium-postings"} {
		b.Run(name, func(b *testing.B) {
			rec := records[i]
			if err := rec.Validate(); err != nil {
				b.Fatal(err)
			}
			b.ReportAllocs()
			for b.Loop() {
				stored, d, err := Encode(rec)
				if err != nil {
					b.Fatal(err)
				}
				encodeCostStoredSink = stored
				encodeCostDescriptorSink = d
			}
		})
	}
}

// freshGzipCostEncode preserves the fresh-writer compression path independently
// of Encode. Exact gzip equality is a same-toolchain optimisation regression,
// not a requirement that Go output equal the Bun-generated goldens.
func freshGzipCostEncode(t *testing.T, r Record) ([]byte, Descriptor) {
	t.Helper()
	if err := r.Validate(); err != nil {
		t.Fatal(err)
	}
	payload, err := encMode.Marshal(r)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := encMode.Marshal(envelope{Magic: Magic, Major: Major, Minor: Minor, Kind: r.Kind(), Payload: payload})
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	zw, err := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	if err != nil {
		t.Fatal(err)
	}
	zw.Header.ModTime = time.Time{}
	zw.Header.OS = 255
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(buf.Bytes())
	return buf.Bytes(), Descriptor{Kind: r.Kind(), Digest: hex.EncodeToString(sum[:]), StoredSize: uint32(buf.Len()), DecodedSize: uint32(len(raw))}
}

type gzipCostExpected struct {
	stored []byte
	d      Descriptor
}

func gzipCostExpectations(t *testing.T, records []Record) []gzipCostExpected {
	t.Helper()
	out := make([]gzipCostExpected, len(records))
	for i, r := range records {
		out[i].stored, out[i].d = freshGzipCostEncode(t, r)
	}
	return out
}

func checkGzipCostOutput(t *testing.T, r Record, want gzipCostExpected) []byte {
	t.Helper()
	stored, d, err := Encode(r)
	if err != nil {
		t.Error(err)
		return nil
	}
	if d != want.d || !bytes.Equal(stored, want.stored) {
		t.Errorf("%T: stored bytes or descriptor differ from fresh writer: got %+v, want %+v", r, d, want.d)
		return nil
	}
	decoded := NewRecord(d.Kind)
	if err := Decode(d, stored, decoded); err != nil {
		t.Error(err)
		return nil
	}
	// Canonical payload comparison treats nil and empty slices equally.
	gotPayload, err := encMode.Marshal(decoded)
	if err != nil {
		t.Error(err)
		return nil
	}
	wantPayload, err := encMode.Marshal(r)
	if err != nil {
		t.Error(err)
		return nil
	}
	if !bytes.Equal(gotPayload, wantPayload) {
		t.Errorf("%T: decoded payload differs", r)
		return nil
	}
	return stored
}

func checkGzipCostRetained(t *testing.T, retained [][]byte, expected []gzipCostExpected, indices []int) {
	t.Helper()
	for i, stored := range retained {
		want := expected[indices[i]]
		if !bytes.Equal(stored, want.stored) {
			t.Fatalf("previous output %d changed after another Encode", i)
		}
		if err := Decode(want.d, stored, NewRecord(want.d.Kind)); err != nil {
			t.Fatalf("previous output %d: %v", i, err)
		}
	}
}

func TestEncodeGzipEqualityAndOwnership(t *testing.T) {
	records := gzipCostRecords()
	expected := gzipCostExpectations(t, records)
	var retained [][]byte
	var indices []int
	for i := 0; i < 12; i++ {
		index := i % len(records)
		retained = append(retained, checkGzipCostOutput(t, records[index], expected[index]))
		indices = append(indices, index)
		checkGzipCostRetained(t, retained, expected, indices)
	}
}

func TestEncodeGzipConcurrent(t *testing.T) {
	records := gzipCostRecords()
	expected := gzipCostExpectations(t, records)
	const workers, iterations = 4, 6
	retained := make([][]byte, workers*iterations)
	indices := make([]int, len(retained))
	start := make(chan struct{})
	var wg sync.WaitGroup
	for worker := 0; worker < workers; worker++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			for i := 0; i < iterations; i++ {
				index := (worker + i) % len(records)
				slot := worker*iterations + i
				indices[slot] = index
				retained[slot] = checkGzipCostOutput(t, records[index], expected[index])
			}
		}()
	}
	close(start)
	wg.Wait()
	if t.Failed() {
		return
	}
	checkGzipCostRetained(t, retained, expected, indices)
}

func TestEncodeGzipErrorRecovery(t *testing.T) {
	records := gzipCostRecords()
	expected := gzipCostExpectations(t, records)
	previous := checkGzipCostOutput(t, records[0], expected[0])
	for _, tc := range []struct {
		record Record
		code   Code
	}{
		{&Fragment{URL: "/bad", Text: "a", Spans: []Span{{End: 2}}}, CodeInvalidSpan},
		{&Fragment{URL: "/bad", Title: string([]byte{255})}, CodeMalformed},
	} {
		stored, d, err := Encode(tc.record)
		if CodeOf(err) != tc.code || stored != nil || d != (Descriptor{}) {
			t.Fatalf("error output: bytes=%x descriptor=%+v err=%v; want %s and empty output", stored, d, err, tc.code)
		}
		for i, r := range records {
			checkGzipCostOutput(t, r, expected[i])
		}
		checkGzipCostRetained(t, [][]byte{previous}, expected, []int{0})
	}
}
