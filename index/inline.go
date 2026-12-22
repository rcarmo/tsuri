package index

import "math"

// cborWidth is the byte width of a uint32 or a definite array's length header.
func cborWidth(value uint32) int {
	switch {
	case value < 24:
		return 1
	case value <= math.MaxUint8:
		return 2
	case value <= math.MaxUint16:
		return 3
	default:
		return 5
	}
}
