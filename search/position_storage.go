package search

import "gitea.local/rcarmo/tsuri/format"

// reserveTermPositions gives previously unseen documents disjoint views into
// one term-local array. Existing documents keep their independently owned view.
func reserveTermPositions(tp *format.TermPostings, into hits) {
	limit := int(^uint(0)>>1) / 16
	total := 0
	var id uint32
	for _, doc := range tp.Docs {
		id += doc.DocDelta
		if _, exists := into[id]; exists {
			continue
		}
		for _, run := range doc.Runs {
			if len(run.Positions) > limit-total {
				return
			}
			total += len(run.Positions)
		}
	}
	if total == 0 {
		return
	}
	storage := make(positionHits, total)
	offset := 0
	id = 0
	for _, doc := range tp.Docs {
		id += doc.DocDelta
		if _, exists := into[id]; exists {
			continue
		}
		count := 0
		for _, run := range doc.Runs {
			count += len(run.Positions)
		}
		end := offset + count
		into[id] = storage[offset:offset:end]
		offset = end
	}
}
