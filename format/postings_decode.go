package format

import "unsafe"

// postingsPass counts with nil destinations, then fills leaf-owned pools.
// Every counted item has a distinct wire head in structurally checked raw.
type postingsPass struct {
	docsTotal, runsTotal, positionsTotal uint64
	runs                                 []Run
	positions                            []uint32
	runAt, positionAt                    int
}

func (p *postingsPass) add(total *uint64, n int, rawSize int) {
	bound := uint64(rawSize)
	if *total > bound || uint64(n) > bound-*total {
		panic("format: postings count invariant")
	}
	*total += uint64(n)
}

// Check element bytes as well as lengths before converting to target-sized int.
func postingsPoolLength(total uint64, size uintptr) int {
	maxInt := uint64(^uint(0) >> 1)
	if total > maxInt || total > maxInt/uint64(size) {
		panic("format: postings allocation invariant")
	}
	return int(total)
}

func (p *postingsPass) allocate() {
	postingsPoolLength(p.docsTotal, unsafe.Sizeof(DocPosting{}))
	p.runs = make([]Run, postingsPoolLength(p.runsTotal, unsafe.Sizeof(Run{})))
	p.positions = make([]uint32, postingsPoolLength(p.positionsTotal, unsafe.Sizeof(uint32(0))))
}

func (p *postingsPass) runWindow(n int) []Run {
	if p.runAt > len(p.runs) || n > len(p.runs)-p.runAt {
		panic("format: postings run window invariant")
	}
	start := p.runAt
	p.runAt += n
	return p.runs[start:p.runAt:p.runAt]
}

func (p *postingsPass) positionWindow(n int) []uint32 {
	if p.positionAt > len(p.positions) || n > len(p.positions)-p.positionAt {
		panic("format: postings position window invariant")
	}
	start := p.positionAt
	p.positionAt += n
	return p.positions[start:p.positionAt:p.positionAt]
}

func (c *typedCursor) postingsText(dst *string) {
	b := c.textView()
	if dst != nil {
		*dst = string(b)
	}
}

func (c *typedCursor) postingsStrings(dst *[]string) {
	n := c.array(-1)
	if c.err != nil {
		return
	}
	if dst != nil {
		*dst = make([]string, n)
	}
	for i := 0; i < n; i++ {
		var text *string
		if dst != nil {
			text = &(*dst)[i]
		}
		c.postingsText(text)
		if c.err != nil {
			return
		}
	}
}

func (c *typedCursor) readPostingsLeaf(v *PostingsLeaf, p *postingsPass) {
	c.array(3)
	if c.err != nil {
		return
	}
	var analyser, profile *string
	if v != nil {
		analyser, profile = &v.Analyser, &v.Profile
	}
	c.postingsText(analyser)
	c.postingsText(profile)
	if c.err != nil {
		return
	}
	nTerms := c.array(-1)
	if c.err != nil {
		return
	}
	if v != nil {
		v.Terms = make([]TermPostings, nTerms)
	}
	for i := 0; i < nTerms; i++ {
		var term *TermPostings
		if v != nil {
			term = &v.Terms[i]
		}
		c.readTermPostings(term, p)
		if c.err != nil {
			return
		}
	}
}

func (c *typedCursor) readTermPostings(v *TermPostings, p *postingsPass) {
	c.array(3)
	if c.err != nil {
		return
	}
	var key *string
	var surfaces *[]string
	if v != nil {
		key, surfaces = &v.Key, &v.Surfaces
	}
	c.postingsText(key)
	c.postingsStrings(surfaces)
	if c.err != nil {
		return
	}
	nDocs := c.array(-1)
	if c.err != nil {
		return
	}
	if v == nil {
		p.add(&p.docsTotal, nDocs, len(c.raw))
	} else {
		v.Docs = make([]DocPosting, nDocs)
	}
	for i := 0; i < nDocs; i++ {
		var doc *DocPosting
		if v != nil {
			doc = &v.Docs[i]
		}
		c.readDocPosting(doc, p)
		if c.err != nil {
			return
		}
	}
}

func (c *typedCursor) readDocPosting(v *DocPosting, p *postingsPass) {
	c.array(3)
	if c.err != nil {
		return
	}
	delta := uint32(c.unsigned(32))
	words := uint32(c.unsigned(32))
	if v != nil {
		v.DocDelta, v.WordCount = delta, words
	}
	if c.err != nil {
		return
	}
	nRuns := c.array(-1)
	if c.err != nil {
		return
	}
	if v == nil {
		p.add(&p.runsTotal, nRuns, len(c.raw))
	} else {
		v.Runs = p.runWindow(nRuns)
	}
	for i := 0; i < nRuns; i++ {
		var run *Run
		if v != nil {
			run = &v.Runs[i]
		}
		c.readRun(run, p)
		if c.err != nil {
			return
		}
	}
}

func (c *typedCursor) readRun(v *Run, p *postingsPass) {
	c.array(4)
	if c.err != nil {
		return
	}
	weight := uint8(c.unsigned(8))
	flags := uint8(c.unsigned(8))
	surface := uint32(c.unsigned(32))
	if v != nil {
		v.Weight, v.Flags, v.Surface = weight, flags, surface
	}
	// Keep the positions header after scalar reads, including sticky errors.
	n := c.array(-1)
	if c.err != nil {
		return
	}
	if v == nil {
		p.add(&p.positionsTotal, n, len(c.raw))
	} else {
		v.Positions = p.positionWindow(n)
	}
	for i := 0; i < n; i++ {
		position := uint32(c.unsigned(32))
		if v != nil {
			v.Positions[i] = position
		}
		if c.err != nil {
			return
		}
	}
}
