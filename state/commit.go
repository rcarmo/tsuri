package state

import (
	"errors"
	"os"
	"path/filepath"
)

func (s *Store) headTagOnDisk() string {
	raw, err := os.ReadFile(filepath.Join(s.indexDir, "head.json"))
	if err != nil {
		return ""
	}
	return string(sum(raw))
}

// Settle reconciles an interrupted local publication on store open:
// if head.json in IndexDir already matches the journal's HeadTag (or Phase ==
// PhaseHeadReplaced), candidate files are promoted to live root state;
// otherwise uncommitted staging stays uncommitted while parent state remains intact.
func (tx *Locked) Settle() error {
	if e := tx.check(); e != nil {
		return e
	}
	j, e := tx.Journal()
	if e != nil || j == nil {
		return e
	}
	parent, e := tx.Root()
	if e != nil {
		return e
	}
	// Already promoted before journal removal completed.
	if parent != nil && parent.Digest == j.CandidatePointer {
		_ = tx.RemoveStaging()
		return tx.ClearJournal()
	}
	liveTag := tx.store.headTagOnDisk()
	if j.Phase == PhaseHeadReplaced || (liveTag != "" && liveTag == string(j.HeadTag)) {
		return tx.PromoteCandidate(*j)
	}
	return nil
}

// PromoteCandidate atomically renames candidate caches and candidate.json into live root state.
func (tx *Locked) PromoteCandidate(j Journal) error {
	if e := tx.check(); e != nil {
		return e
	}
	cand, e := tx.Candidate()
	if e != nil {
		return e
	}
	if cand == nil || cand.Digest != j.CandidatePointer {
		return fail(CodeCorruptState, "candidate pointer missing or mismatched during promotion")
	}
	for _, pair := range [][2]string{
		{"candidate.ids.bin", "ids.bin"},
		{"candidate.records.bin", "records.bin"},
		{"candidate.terms.bin", "terms.bin"},
	} {
		if _, statErr := tx.root.Lstat(pair[0]); statErr == nil {
			if e := tx.root.Rename(pair[0], pair[1]); e != nil {
				return corrupt(e)
			}
		} else if !errors.Is(statErr, os.ErrNotExist) {
			return corrupt(statErr)
		}
	}
	if e := tx.root.Rename("candidate.json", "root.json"); e != nil {
		return corrupt(e)
	}
	if e := tx.store.event("renamed", "root.json"); e != nil {
		return e
	}
	if e := tx.syncDir(".", "root.json"); e != nil {
		return e
	}
	_ = tx.RemoveStaging()
	return tx.ClearJournal()
}

// DiscardCandidate removes uncommitted candidate files when head.json was not replaced.
func (tx *Locked) DiscardCandidate() error {
	if e := tx.check(); e != nil {
		return e
	}
	j, e := tx.Journal()
	if e != nil {
		return e
	}
	if j != nil && (j.Phase == PhaseHeadReplaced || tx.store.headTagOnDisk() == string(j.HeadTag)) {
		return fail(CodeBlocked, "cannot discard a candidate whose head is already live")
	}
	for _, name := range []string{"journal.json", "candidate.json", "candidate.ids.bin", "candidate.records.bin", "candidate.terms.bin"} {
		if e := tx.remove(name); e != nil {
			return e
		}
	}
	return tx.RemoveStaging()
}
