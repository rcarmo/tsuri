// Package refcorpus generates the deterministic reference corpus and its
// mutation streams (TSURI-006.17 to TSURI-006.19). It is maintainer tooling:
// nothing in the public API or the tsuri binary imports it.
package refcorpus

import "math/bits"

// Purposes separate the random streams derived from one seed and page.
const (
	purposeVocab uint64 = iota + 1
	purposeStruct
	purposePara
	purposeEdit
	purposeMeta
	purposeTag
	purposeMutate
	purposeHeading
)

// rng is SplitMix64. It is used instead of math/rand so that output depends
// only on the seed, on every platform and Go release.
type rng struct{ s uint64 }

func mix64(z uint64) uint64 {
	z = (z ^ (z >> 30)) * 0xbf58476d1ce4e5b9
	z = (z ^ (z >> 27)) * 0x94d049bb133111eb
	return z ^ (z >> 31)
}

// newRNG derives a stream from the given parts. Different part lists give
// independent streams.
func newRNG(parts ...uint64) *rng {
	s := uint64(0x6a09e667f3bcc909)
	for _, p := range parts {
		s = mix64(s + 0x9e3779b97f4a7c15 + p)
	}
	return &rng{s: s}
}

func (r *rng) next() uint64 {
	r.s += 0x9e3779b97f4a7c15
	return mix64(r.s)
}

// intn returns a value in [0, n) using the high word of a 128-bit product.
func (r *rng) intn(n int) int {
	if n <= 0 {
		panic("refcorpus: intn with non-positive bound")
	}
	hi, _ := bits.Mul64(r.next(), uint64(n))
	return int(hi)
}

// between returns a value in [lo, hi].
func (r *rng) between(lo, hi int) int { return lo + r.intn(hi-lo+1) }

// chance reports true with probability num/den.
func (r *rng) chance(num, den int) bool { return r.intn(den) < num }

// weighted draws an index from a cumulative weight table.
func (r *rng) weighted(cum []uint64) int {
	u := r.next() % cum[len(cum)-1]
	lo, hi := 0, len(cum)-1
	for lo < hi {
		m := (lo + hi) / 2
		if cum[m] > u {
			hi = m
		} else {
			lo = m + 1
		}
	}
	return lo
}

// cumulative turns integer weights into a cumulative table.
func cumulative(w []uint64) []uint64 {
	out := make([]uint64, len(w))
	var t uint64
	for i, v := range w {
		t += v
		out[i] = t
	}
	return out
}

// zipfTable returns a cumulative Zipf(1) table over n ranks, in integers so
// that it is identical on every platform.
func zipfTable(n int) []uint64 {
	w := make([]uint64, n)
	for k := range w {
		w[k] = (1 << 40) / uint64(k+1)
	}
	return cumulative(w)
}
