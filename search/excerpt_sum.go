package search

import (
	"math"
	"math/bits"
)

// excerptSum holds exact multiples of 2^-1074. After duplicate MAX, at most
// 2^32 distinct uint32 positions contribute. Each finite weight is below
// 2^2098 units, so every sum is below 2^2130; 34 words provide 2176 bits.
// Callers must use validWeights and remove only previously added weights.
type excerptSum [34]uint64

// excerptOperand splits a validated nonnegative float64 into two words.
// The sign bit is ignored so negative zero contributes zero.
func excerptOperand(weight float64) (bin int, low, high uint64) {
	raw := math.Float64bits(weight)
	exponent := (raw >> 52) & 0x7ff
	mantissa := raw & ((uint64(1) << 52) - 1)
	shift := uint64(0)
	if exponent != 0 {
		mantissa |= uint64(1) << 52
		shift = exponent - 1
	}
	bin = int(shift / 64)
	offset := shift % 64
	low = mantissa << offset
	if offset != 0 {
		high = mantissa >> (64 - offset)
	}
	return
}

func (s *excerptSum) add(weight float64) {
	bin, low, high := excerptOperand(weight)
	var carry uint64
	s[bin], carry = bits.Add64(s[bin], low, 0)
	s[bin+1], carry = bits.Add64(s[bin+1], high, carry)
	for i := bin + 2; carry != 0 && i < len(s); i++ {
		s[i], carry = bits.Add64(s[i], 0, carry)
	}
	if carry != 0 {
		panic("excerpt sum overflow: distinct-position bound violated")
	}
}

func (s *excerptSum) remove(weight float64) {
	bin, low, high := excerptOperand(weight)
	var borrow uint64
	s[bin], borrow = bits.Sub64(s[bin], low, 0)
	s[bin+1], borrow = bits.Sub64(s[bin+1], high, borrow)
	for i := bin + 2; borrow != 0 && i < len(s); i++ {
		s[i], borrow = bits.Sub64(s[i], 0, borrow)
	}
	if borrow != 0 {
		panic("excerpt sum underflow: weight was not present")
	}
}

func (s *excerptSum) compare(other *excerptSum) int {
	for i := len(s) - 1; i >= 0; i-- {
		if s[i] < other[i] {
			return -1
		}
		if s[i] > other[i] {
			return 1
		}
	}
	return 0
}
