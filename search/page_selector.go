package search

import (
	"container/heap"
	"strconv"

	"gitea.local/rcarmo/tsuri/format"
)

// pageSelector retains the best offset+limit candidates, worst first.
type pageSelector struct {
	items   []Result
	sort    *Sort
	numeric bool
	bound   int
}

func (h *pageSelector) Len() int { return len(h.items) }
func (h *pageSelector) better(a, b Result) bool {
	if h.sort == nil {
		if a.Score != b.Score {
			return a.Score > b.Score
		}
		return a.DocID < b.DocID
	}
	var av, bv string
	for _, v := range a.sorts {
		if v.Field == h.sort.Field {
			av = v.Value
		}
	}
	for _, v := range b.sorts {
		if v.Field == h.sort.Field {
			bv = v.Value
		}
	}
	if (av != "") != (bv != "") {
		return av != ""
	}
	if av != bv {
		less := av < bv
		if h.numeric {
			an, _ := strconv.ParseFloat(av, 64)
			bn, _ := strconv.ParseFloat(bv, 64)
			if an == bn {
				return a.DocID < b.DocID
			}
			less = an < bn
		}
		if h.sort.Descending {
			return !less
		}
		return less
	}
	return a.DocID < b.DocID
}
func (h *pageSelector) Less(i, j int) bool { return h.better(h.items[j], h.items[i]) }
func (h *pageSelector) Swap(i, j int)      { h.items[i], h.items[j] = h.items[j], h.items[i] }
func (h *pageSelector) Push(x any)         { h.items = append(h.items, x.(Result)) }
func (h *pageSelector) Pop() any {
	i := len(h.items) - 1
	r := h.items[i]
	h.items[i] = Result{}
	h.items = h.items[:i]
	return r
}
func (h *pageSelector) offer(r Result) (uint32, bool) {
	if h.bound == 0 {
		return r.DocID, true
	}
	if len(h.items) < h.bound {
		heap.Push(h, r)
		return 0, false
	}
	if !h.better(r, h.items[0]) {
		return r.DocID, true
	}
	dropped := h.items[0].DocID
	h.items[0] = r
	heap.Fix(h, 0)
	return dropped, true
}
func newPageSelector(p *Page, s *Sort, types map[string]string, maximum int) *pageSelector {
	limit := p.Limit
	if limit == 0 {
		limit = 20
	}
	bound := maximum
	if p.Offset < maximum && limit < maximum-p.Offset {
		bound = p.Offset + limit
	}
	return &pageSelector{items: make([]Result, 0, bound), sort: s, numeric: s != nil && types[s.Field] == format.SortNumber, bound: bound}
}
