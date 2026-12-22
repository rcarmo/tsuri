package refcorpus

import "fmt"

// Op identifies one changed page or an explicit removal.
type Op struct {
	Kind  string `json:"kind"`
	Index int    `json:"index"`
	Rev   Rev    `json:"revision"`
	Key   string `json:"key"`
}

// Mutator selects live pages deterministically for caller-chosen operations.
type Mutator struct {
	profile   Profile
	seed      uint64
	step      uint64
	next      int
	live      []int
	revisions map[int]Rev
}

// NewMutator starts with the unmodified prefix of a validated profile.
func NewMutator(p Profile, seed uint64) (*Mutator, error) {
	if _, err := New(p); err != nil {
		return nil, err
	}
	m := &Mutator{profile: p, seed: seed, next: p.Pages, revisions: map[int]Rev{}}
	for i := range p.Pages {
		m.live = append(m.live, i)
	}
	return m, nil
}

// Snapshot returns live pages in source-key order.
func (m *Mutator) Snapshot() []Op {
	out := make([]Op, len(m.live))
	for j, i := range m.live {
		out[j] = Op{Kind: "upsert", Index: i, Rev: m.revisions[i], Key: fmt.Sprintf("p/%06d/index.html", i)}
	}
	return out
}

// Apply returns the next operation, without changing state on error.
func (m *Mutator) Apply(kind string) (Op, error) {
	switch kind {
	case "body", "typo", "insert3", "meta", "tag", "add", "remove":
	default:
		return Op{}, fmt.Errorf("refcorpus: unknown mutation %q", kind)
	}
	if kind == "add" {
		if m.next >= 1000000 {
			return Op{}, fmt.Errorf("refcorpus: page index exhausted")
		}
		i := m.next
		m.next++
		m.live = append(m.live, i)
		m.step++
		return Op{Kind: kind, Index: i, Key: fmt.Sprintf("p/%06d/index.html", i)}, nil
	}
	if len(m.live) == 0 {
		return Op{}, fmt.Errorf("refcorpus: no live pages")
	}
	j := newRNG(m.seed, purposeMutate, m.step).intn(len(m.live))
	i := m.live[j]
	rev := m.revisions[i]
	switch kind {
	case "body":
		if rev.Body >= 100000 {
			return Op{}, fmt.Errorf("refcorpus: body revision exhausted")
		}
		rev.Body++
	case "typo":
		if rev.Typo == ^uint32(0) {
			return Op{}, fmt.Errorf("refcorpus: typo revision exhausted")
		}
		rev.Typo++
	case "insert3":
		if rev.Insert3 == ^uint32(0) {
			return Op{}, fmt.Errorf("refcorpus: insert3 revision exhausted")
		}
		rev.Insert3++
	case "meta":
		if rev.Meta == ^uint32(0) {
			return Op{}, fmt.Errorf("refcorpus: metadata revision exhausted")
		}
		rev.Meta++
	case "tag":
		if rev.Tag == ^uint32(0) {
			return Op{}, fmt.Errorf("refcorpus: tag revision exhausted")
		}
		rev.Tag++
	case "remove":
		m.live = append(m.live[:j], m.live[j+1:]...)
		delete(m.revisions, i)
	}
	if kind != "remove" {
		m.revisions[i] = rev
	}
	m.step++
	return Op{Kind: kind, Index: i, Rev: rev, Key: fmt.Sprintf("p/%06d/index.html", i)}, nil
}
