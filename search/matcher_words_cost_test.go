package search

import (
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func TestMatcherWordCountReservation(t *testing.T) {
	tp := &format.TermPostings{}
	for i := 0; i < 10000; i++ {
		tp.Docs = append(tp.Docs, format.DocPosting{DocDelta: 3, WordCount: 7})
	}
	result := testing.Benchmark(func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			m := &matcher{words: map[uint32]uint32{}}
			if err := m.record("heron", tp); err != nil || len(m.words) != 10000 || m.words[30000] != 7 {
				b.Fatal("word-count membership changed", err)
			}
		}
	})
	t.Logf("word-count map bytes=%d allocs=%d ns=%d", result.AllocedBytesPerOp(), result.AllocsPerOp(), result.NsPerOp())
	if result.AllocedBytesPerOp() > 200000 {
		t.Fatalf("A-SC029-069 first-block word counts allocated%d;want<=200000B", result.AllocedBytesPerOp())
	}
	m := &matcher{words: map[uint32]uint32{}}
	if err := m.record("heron", tp); err != nil {
		t.Fatal(err)
	}
	if err := m.record("river", &format.TermPostings{Docs: []format.DocPosting{{DocDelta: ^uint32(0), WordCount: 2}}}); err != nil || m.words[^uint32(0)] != 2 {
		t.Fatal("later sparse block could not extend membership", err)
	}
	if err := m.record("marsh", &format.TermPostings{Docs: []format.DocPosting{{DocDelta: 3, WordCount: 8}}}); err == nil {
		t.Fatal("conflicting cross-term length accepted")
	}
	if m.words[3] != 7 || len(m.words) != 10001 {
		t.Fatal("failed recording replaced established lengths")
	}
}
