package index

import (
	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

// A streaming term owns singleton posting fields until that term is encoded.
// Share allocations in small pages; reuse only the first page after encoding.
// Additional pages remain owned by the active posting slices and then expire.
type singletonFields struct {
	surfaces  [1]string
	positions [1]uint32
	runs      [1]format.Run
}
type singletonArena struct {
	first, current []singletonFields
	at             int
}

const singletonPage = 64

func (a *singletonArena) reset() {
	clear(a.first)
	a.current = a.first
	a.at = 0
}
func (a *singletonArena) posting(id, words uint32, term analysis.Term) (format.Posting, error) {
	flags, err := termFlags(term)
	if err != nil {
		return format.Posting{}, err
	}
	if a.at == len(a.current) {
		a.current = make([]singletonFields, singletonPage)
		if a.first == nil {
			a.first = a.current
		}
		a.at = 0
	}
	slot := &a.current[a.at]
	a.at++
	slot.surfaces[0], slot.positions[0] = term.Surface, term.Position
	slot.runs[0] = format.Run{Weight: term.Weight, Flags: flags, Positions: slot.positions[:]}
	return format.Posting{DocDelta: id, WordCount: words, Surfaces: slot.surfaces[:], Runs: slot.runs[:]}, nil
}
