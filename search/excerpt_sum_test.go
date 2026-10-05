package search

import (
	"math"
	"math/big"
	"math/rand"
	"testing"
)

// Use rational conversion independently of the production bit decoder.
func excerptSumOracleUnits(weight float64) *big.Int {
	r := new(big.Rat).SetFloat64(weight)
	n := new(big.Int).Lsh(new(big.Int).Set(r.Num()), 1074)
	return n.Quo(n, r.Denom())
}

func excerptSumOracleValue(s *excerptSum) *big.Int {
	n := new(big.Int)
	for i := len(s) - 1; i >= 0; i-- {
		n.Lsh(n, 64)
		n.Add(n, new(big.Int).SetUint64(s[i]))
	}
	return n
}

func TestExcerptSumArithmetic(t *testing.T) {
	var sum excerptSum
	want := new(big.Int)
	check := func() {
		t.Helper()
		if got := excerptSumOracleValue(&sum); got.Cmp(want) != 0 {
			t.Fatalf("sum %x, want %x", got, want)
		}
	}
	add := func(w float64) {
		t.Helper()
		sum.add(w)
		want.Add(want, excerptSumOracleUnits(w))
		check()
	}
	remove := func(w float64) {
		t.Helper()
		sum.remove(w)
		want.Sub(want, excerptSumOracleUnits(w))
		check()
	}

	// Every normal shift, including offset zero and split mantissas.
	for exponent := uint64(1); exponent <= 2046; exponent++ {
		w := math.Float64frombits(exponent<<52 | ((uint64(1) << 52) - 1))
		add(w)
		remove(w)
	}
	for _, w := range []float64{0, math.Copysign(0, -1), math.SmallestNonzeroFloat64,
		math.Float64frombits((uint64(1) << 52) - 1), math.MaxFloat64} {
		add(w)
		remove(w)
	}

	// Fill bits 0..2097 with valid powers of two. Adding one unit carries
	// across 32 full words; removing it borrows across the same words.
	for bit := 0; bit <= 2097; bit++ {
		add(math.Ldexp(1, bit-1074))
	}
	add(math.SmallestNonzeroFloat64)
	remove(math.SmallestNonzeroFloat64)
	for bit := 2097; bit >= 0; bit-- {
		remove(math.Ldexp(1, bit-1074))
	}

	// Interleave additions and removals, then drain in a different order.
	rng := rand.New(rand.NewSource(0x34_1074))
	var live []float64
	for step := 0; step < 4096; step++ {
		if len(live) > 0 && rng.Intn(3) == 0 {
			i := rng.Intn(len(live))
			remove(live[i])
			live[i] = live[len(live)-1]
			live = live[:len(live)-1]
		} else {
			raw := rng.Uint64() & ((uint64(1) << 63) - 1)
			if (raw>>52)&0x7ff == 0x7ff {
				raw -= uint64(1) << 52
			}
			w := math.Float64frombits(raw)
			add(w)
			live = append(live, w)
		}
	}
	for _, w := range live {
		remove(w)
	}
	if sum != (excerptSum{}) {
		t.Fatal("full removal did not return zero")
	}
}

func TestExcerptSumCompare(t *testing.T) {
	rng := rand.New(rand.NewSource(34))
	for trial := 0; trial < 256; trial++ {
		var a, b excerptSum
		for i := 0; i < 32; i++ {
			exponent := uint64(rng.Intn(2047))
			w := math.Float64frombits(exponent<<52 | rng.Uint64()&((uint64(1)<<52)-1))
			if i%2 == 0 {
				a.add(w)
			} else {
				b.add(w)
			}
		}
		want := excerptSumOracleValue(&a).Cmp(excerptSumOracleValue(&b))
		if got := a.compare(&b); got != want || b.compare(&a) != -want || a.compare(&a) != 0 {
			t.Fatalf("comparison %d, want %d", got, want)
		}
	}
	var a, b excerptSum
	a.add(1)
	b.add(0.5)
	b.add(0.5)
	if a.compare(&b) != 0 {
		t.Fatal("different decompositions of an exact tie differ")
	}
	b.add(math.SmallestNonzeroFloat64)
	if a.compare(&b) >= 0 {
		t.Fatal("smallest represented difference was lost")
	}
}

func TestExcerptSumCapacityBound(t *testing.T) {
	// Prove the maximum count bound without allocating 2^32 positions.
	bound := new(big.Int).Lsh(excerptSumOracleUnits(math.MaxFloat64), 32)
	limit := new(big.Int).Lsh(big.NewInt(1), uint(64*len(excerptSum{})))
	if bound.BitLen() != 2130 || bound.Cmp(limit) >= 0 {
		t.Fatal("34 words do not cover the distinct uint32 position bound")
	}
}
