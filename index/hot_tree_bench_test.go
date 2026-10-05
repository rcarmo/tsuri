package index

import (
	"runtime"
	"testing"
)

func BenchmarkAssemblePostings(b *testing.B) {
	fixture := partitionSparseFixture()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		tree, err := AssemblePostings(partitionTestAnalyser, partitionTestProfile, fixture, 1, 4, 2)
		if err != nil {
			b.Fatal(err)
		}
		runtime.KeepAlive(tree)
	}
}
