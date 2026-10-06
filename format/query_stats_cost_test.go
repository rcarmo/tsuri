package format

import (
	"fmt"
	"strings"
	"testing"
)

func statsCostFixture(n int) *QueryStats {
	q := &QueryStats{Profile: "en", Docs: make([]uint32, n), WordCounts: make([]uint32, n)}
	for i := range q.Docs {
		q.Docs[i] = 17
		q.WordCounts[i] = uint32(100 + i%100)
	}
	return q
}

func TestQueryStatsTypedAllocationCeiling(t *testing.T) {
	q := statsCostFixture(4096)
	b, d, err := Encode(q)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := gunzip(b, d.DecodedSize)
	if err != nil {
		t.Fatal(err)
	}
	n := testing.AllocsPerRun(20, func() {
		r := &QueryStats{}
		ok, err := decodeTyped(raw, d, r)
		if !ok || err != nil {
			panic("typed decode")
		}
	})
	if n > 4 {
		t.Fatalf("typed query stats %.0f allocations, want <=4", n)
	}
	t.Logf("4096 rows raw=%d stored=%d typed allocations=%.0f", d.DecodedSize, d.StoredSize, n)
}

func TestQueryStatsSizeComparison(t *testing.T) {
	for _, n := range []int{1, 64, 4096} {
		q := statsCostFixture(n)
		values := &QueryValues{Profile: q.Profile, Docs: q.Docs, WordCounts: q.WordCounts, URLs: make([]string, n)}
		for i := range values.URLs {
			values.URLs[i] = fmt.Sprintf("/articles/%08d/%s", i, strings.Repeat("distinct-page-name-", 8))
		}
		_, stats, err := Encode(q)
		if err != nil {
			t.Fatal(err)
		}
		_, page, err := Encode(values)
		if err != nil {
			t.Fatal(err)
		}
		if stats.DecodedSize >= page.DecodedSize || stats.StoredSize >= page.StoredSize {
			t.Fatal("stats did not remove URL cost")
		}
		t.Logf("rows=%d stats raw/stored=%d/%d page values=%d/%d", n, stats.DecodedSize, stats.StoredSize, page.DecodedSize, page.StoredSize)
	}
}

func BenchmarkQueryStatsDecode(b *testing.B) {
	q := statsCostFixture(4096)
	stored, d, err := Encode(q)
	if err != nil {
		b.Fatal(err)
	}
	raw, err := gunzip(stored, d.DecodedSize)
	if err != nil {
		b.Fatal(err)
	}
	for _, name := range []string{"typed", "reflection"} {
		b.Run(name, func(b *testing.B) {
			b.ReportAllocs()
			b.SetBytes(int64(len(raw)))
			for i := 0; i < b.N; i++ {
				if name == "typed" {
					r := &QueryStats{}
					_, err := decodeTyped(raw, d, r)
					if err != nil {
						b.Fatal(err)
					}
				} else {
					if _, err := legacyDecodeRaw(raw, KindQueryStats); err != nil {
						b.Fatal(err)
					}
				}
			}
		})
	}
}
