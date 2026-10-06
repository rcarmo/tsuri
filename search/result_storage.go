package search

// rankedOccurrenceCount bounds both element counts and byte sizes on wasm32.
// A false result keeps the existing independently allocated result slices.
func rankedOccurrenceCount(ranked map[uint32]*scored) (int, bool) {
	limit := int(^uint(0)>>1) / 8
	n := 0
	for _, doc := range ranked {
		count := len(doc.positions)
		if count > limit-n {
			return 0, false
		}
		n += count
	}
	return n, true
}
