package index

import (
	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
)

type singletonFields struct {
	positions [1]uint32
	runs      [1]format.DocRun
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
func (a *singletonArena) posting(id uint32, term analysis.Term) (format.DocPosting, error) {
	flags, err := termFlags(term)
	if err != nil {
		return format.DocPosting{}, err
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
	slot.positions[0] = term.Position
	slot.runs[0] = format.DocRun{Weight: term.Weight, Flags: flags, Surface: term.Surface, Positions: slot.positions[:1:1]}
	return format.DocPosting{DocID: id, Runs: slot.runs[:1:1]}, nil
}
