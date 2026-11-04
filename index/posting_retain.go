package index

import "gitea.local/rcarmo/tsuri/format"

// postingMatches compares an absolute-ID canonical row without constructing it.
// A field-key group contains only one retrieval key. Term ordering and duplicate
// occurrences are immaterial; every canonical position and every input term
// must match in both directions.
func postingMatches(id uint32, old format.Posting, doc *termDocument) bool {
	if doc == nil || old.DocDelta != id || old.WordCount != doc.words || len(doc.terms) == 0 || len(old.Runs) == 0 {
		return false
	}
	for _, surface := range old.Surfaces {
		found := false
		for _, term := range doc.terms {
			if term.Surface == surface {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	for _, run := range old.Runs {
		if uint64(run.Surface) >= uint64(len(old.Surfaces)) || len(run.Positions) == 0 {
			return false
		}
		var pos uint64
		for _, delta := range run.Positions {
			pos += uint64(delta)
			found := false
			for _, term := range doc.terms {
				flags, err := termFlags(term)
				if err == nil && uint64(term.Position) == pos && term.Weight == run.Weight && flags == run.Flags && term.Surface == old.Surfaces[run.Surface] {
					found = true
					break
				}
			}
			if !found {
				return false
			}
		}
	}
	for _, term := range doc.terms {
		flags, err := termFlags(term)
		if err != nil {
			return false
		}
		found := false
		for _, run := range old.Runs {
			if run.Weight != term.Weight || run.Flags != flags || uint64(run.Surface) >= uint64(len(old.Surfaces)) || old.Surfaces[run.Surface] != term.Surface {
				continue
			}
			var pos uint64
			for _, delta := range run.Positions {
				pos += uint64(delta)
				if pos == uint64(term.Position) {
					found = true
					break
				}
			}
			if found {
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}
