package state

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"os"
	"sort"
	"time"

	"gitea.local/rcarmo/tsuri/format"
)

// HistorySchema identifies history.json.
const HistorySchema = "tsuri-history-v1"

// MaxHistory bounds the stored history.
const MaxHistory = 64 << 20

// Generation is one committed generation (TSURI-008.4).
type Generation struct {
	Revision     uint64         `json:"revision"`
	Manifest     format.FileRef `json:"manifest"`
	Paths        []string       `json:"paths"`
	PublishedAt  time.Time      `json:"published_at"`
	SupersededAt *time.Time     `json:"superseded_at,omitempty"`
}

// History lists the committed generations of a lineage in revision order.
// The last generation is current.
type History struct {
	Schema      string       `json:"schema"`
	Lineage     string       `json:"lineage,omitempty"`
	Generations []Generation `json:"generations"`
}

// Validate checks a history's structure.
func (h *History) Validate() error {
	if h.Schema != HistorySchema {
		return fail(CodeCorrupt, "history schema %q", h.Schema)
	}
	if (h.Lineage == "") != (len(h.Generations) == 0) {
		return fail(CodeCorrupt, "history lineage and generations disagree")
	}
	for i, g := range h.Generations {
		if g.Revision == 0 || g.Manifest.Path == "" || !isTag(g.Manifest.Digest) || g.Manifest.Size == 0 {
			return fail(CodeCorrupt, "history generation %d is incomplete", i)
		}
		if i > 0 && g.Revision <= h.Generations[i-1].Revision {
			return fail(CodeCorrupt, "history revisions are not increasing at %d", g.Revision)
		}
		if g.PublishedAt.IsZero() || g.PublishedAt.Location() != time.UTC {
			return fail(CodeCorrupt, "history revision %d has no UTC publication time", g.Revision)
		}
		last := i == len(h.Generations)-1
		if last != (g.SupersededAt == nil) {
			return fail(CodeCorrupt, "history revision %d: only the current generation is not superseded", g.Revision)
		}
		if g.SupersededAt != nil && (g.SupersededAt.Before(g.PublishedAt) || g.SupersededAt.Location() != time.UTC) {
			return fail(CodeCorrupt, "history revision %d is superseded before it was published", g.Revision)
		}
		if !sort.StringsAreSorted(g.Paths) || !containsSorted(g.Paths, g.Manifest.Path) {
			return fail(CodeCorrupt, "history revision %d paths are unsorted or omit its manifest", g.Revision)
		}
		for j, p := range g.Paths {
			if p == "" || p == "head.json" || (j > 0 && p == g.Paths[j-1]) {
				return fail(CodeCorrupt, "history revision %d has an invalid path %q", g.Revision, p)
			}
		}
	}
	return nil
}

func containsSorted(s []string, v string) bool {
	i := sort.SearchStrings(s, v)
	return i < len(s) && s[i] == v
}

// Digest returns the SHA-256 of the history's canonical encoding.
func (h *History) Digest() string {
	b, _ := json.Marshal(h)
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

// Current returns the current generation, if any.
func (h *History) Current() *Generation {
	if len(h.Generations) == 0 {
		return nil
	}
	return &h.Generations[len(h.Generations)-1]
}

// generationOf describes s as published at t.
func generationOf(s *State, t time.Time) Generation {
	paths := make([]string, 0, len(s.Inventory)+1)
	for p := range s.Inventory {
		paths = append(paths, p)
	}
	if _, ok := s.Inventory[s.Manifest.Path]; !ok {
		paths = append(paths, s.Manifest.Path)
	}
	sort.Strings(paths)
	return Generation{Revision: s.Revision, Manifest: s.Manifest, Paths: paths, PublishedAt: t}
}

// reconcile drops trailing generations that pub does not describe: those
// recorded by a commit that was interrupted and then rolled back. The
// remaining last generation becomes current again. It reports whether h
// changed.
func (h *History) reconcile(pub *State) (bool, error) {
	changed := false
	for cur := h.Current(); cur != nil; cur = h.Current() {
		if pub != nil && h.Lineage == pub.Lineage && cur.Revision <= pub.Revision {
			if cur.Revision == pub.Revision && cur.Manifest != pub.Manifest {
				return false, fail(CodeCorrupt, "history records another manifest for published revision %d", pub.Revision)
			}
			break
		}
		if pub != nil && h.Lineage != pub.Lineage {
			return false, fail(CodeCorrupt, "history of lineage %q disagrees with published lineage %q", h.Lineage, pub.Lineage)
		}
		h.Generations = h.Generations[:len(h.Generations)-1]
		changed = true
	}
	if changed {
		if cur := h.Current(); cur != nil {
			cur.SupersededAt = nil
		} else {
			h.Lineage = ""
		}
	}
	return changed, nil
}

// record adds the candidate c, committed at t after published p (nil
// for a first publication). It reports whether h changed.
func (h *History) record(p, c *State, t time.Time) (bool, error) {
	t = t.UTC()
	if cur := h.Current(); cur != nil && h.Lineage == c.Lineage && cur.Revision == c.Revision && cur.Manifest == c.Manifest {
		return false, nil // already recorded by an interrupted commit
	}
	if _, err := h.reconcile(p); err != nil {
		return false, err
	}
	if cur := h.Current(); cur != nil && h.Lineage == c.Lineage && cur.Revision == c.Revision {
		if cur.Manifest != c.Manifest {
			return false, fail(CodeCorrupt, "history records another manifest for revision %d", c.Revision)
		}
		return false, nil // already recorded by an interrupted commit
	}
	if h.Lineage != "" && h.Lineage != c.Lineage {
		return false, fail(CodeCorrupt, "history of lineage %q cannot record lineage %q", h.Lineage, c.Lineage)
	}
	if len(h.Generations) == 0 && p != nil {
		// The published generation predates the history: record it as
		// published when it is superseded, the latest time it can have
		// been published.
		h.Lineage = p.Lineage
		h.Generations = append(h.Generations, generationOf(p, t))
	}
	if cur := h.Current(); cur != nil {
		if p == nil || cur.Revision != p.Revision || cur.Manifest != p.Manifest {
			return false, fail(CodeCorrupt, "history current revision %d is not the published generation", cur.Revision)
		}
		if t.Before(cur.PublishedAt) {
			t = cur.PublishedAt
		}
		cur.SupersededAt = &t
	} else if p != nil {
		return false, fail(CodeCorrupt, "history has no current generation")
	}
	h.Lineage = c.Lineage
	h.Generations = append(h.Generations, generationOf(c, t))
	return true, h.Validate()
}

// History returns the stored history, or an empty one.
func (d DirStore) History() (*History, error) {
	f, err := os.Open(d.path("history.json"))
	if errors.Is(err, os.ErrNotExist) {
		return &History{Schema: HistorySchema}, nil
	}
	if err != nil {
		return nil, err
	}
	defer f.Close()
	b, err := readLimited(f, MaxHistory, "history")
	if err != nil {
		return nil, err
	}
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	var h History
	if err := dec.Decode(&h); err != nil {
		return nil, fail(CodeCorrupt, "history: %v", err)
	}
	if err := dec.Decode(&struct{}{}); err != io.EOF {
		return nil, fail(CodeCorrupt, "history: trailing data")
	}
	if err := h.Validate(); err != nil {
		return nil, err
	}
	return &h, nil
}

// SaveHistory durably stores h. Callers hold the store lock.
func (d DirStore) SaveHistory(h *History) error {
	if err := h.Validate(); err != nil {
		return err
	}
	b, err := json.MarshalIndent(h, "", "  ")
	if err != nil {
		return err
	}
	if len(b)+1 > MaxHistory {
		return fail(CodeCorrupt, "history of %d bytes exceeds %d; collect expired generations first", len(b)+1, MaxHistory)
	}
	return d.write("history.json", append(b, '\n'))
}

// ReconciledHistory returns the stored history, its digest, and the
// history reconciled with the published state (TSURI-008.4). It changes
// nothing; callers hold the store lock.
func (d DirStore) ReconciledHistory() (h *History, stored string, err error) {
	if h, err = d.History(); err != nil {
		return nil, "", err
	}
	stored = h.Digest()
	pub, ok, err := d.Published()
	if err != nil {
		return nil, "", err
	}
	if !ok {
		pub = nil
	}
	if _, err := h.reconcile(pub); err != nil {
		return nil, "", err
	}
	return h, stored, nil
}

// ReconcileHistory stores the reconciled history when it differs.
// Callers hold the store lock.
func (d DirStore) ReconcileHistory() error {
	h, stored, err := d.ReconciledHistory()
	if err != nil || h.Digest() == stored {
		return err
	}
	return d.SaveHistory(h)
}
