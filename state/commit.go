package state

import "time"

func matchParent(parent *Snapshot, j Journal) error {
	if parent == nil {
		if j.ParentRevision != 0 || j.ParentPointer != "" {
			return fail(CodeCorruptState, "journal parent is missing")
		}
		return nil
	}
	p := parent.Pointer
	if parent.Digest != j.ParentPointer || p.Lineage != j.Lineage || p.Revision != j.ParentRevision || p.Manifest.Digest != j.ParentManifest || p.HeadTag != j.ParentHeadTag {
		return fail(CodeCorruptState, "published parent differs from journal")
	}
	return nil
}
func matchCandidate(candidate *Snapshot, j Journal) error {
	if candidate == nil {
		return fail(CodeCorruptState, "journal candidate is missing")
	}
	p := candidate.Pointer
	content, e := ContentDigest(p)
	if e != nil {
		return e
	}
	if p.Lineage != j.Lineage || p.Revision != j.Revision || p.Manifest != j.Manifest || p.HeadTag != j.HeadTag || content != j.ContentDigest {
		return fail(CodeCorruptState, "candidate differs from journal")
	}
	if j.Phase == PhaseVerified {
		if candidate.Digest != j.CandidatePointer {
			return fail(CodeCorruptState, "verified candidate bytes differ")
		}
		if e = p.Validate(true); e != nil {
			return e
		}
		last := p.Retained[len(p.Retained)-1]
		if last.PublishedAt != j.Receipt.VerifiedAt {
			return fail(CodeCorruptState, "publication date differs from receipt")
		}
		if j.ParentRevision == 0 {
			if len(p.Retained) != 1 {
				return fail(CodeCorruptState, "first publication has earlier retention")
			}
		} else {
			if len(p.Retained) < 2 {
				return fail(CodeCorruptState, "verified parent is not retained")
			}
			previous := p.Retained[len(p.Retained)-2]
			if previous.Revision != j.ParentRevision || previous.Manifest.Digest != j.ParentManifest || previous.SupersededAt != j.Receipt.VerifiedAt {
				return fail(CodeCorruptState, "retained parent differs from receipt")
			}
		}
	}
	return nil
}
func finalisePointer(parent *Snapshot, p Pointer, receipt Receipt) (Pointer, error) {
	if parent != nil {
		at, _ := time.Parse(time.RFC3339Nano, receipt.VerifiedAt)
		published, _ := time.Parse(time.RFC3339Nano, parent.Pointer.Retained[len(parent.Pointer.Retained)-1].PublishedAt)
		if at.Before(published) {
			return Pointer{}, fail(CodeInvalidReceipt, "verification precedes parent publication")
		}
	}
	p.Retained = nil
	if parent != nil {
		p.Retained = append([]Generation(nil), parent.Pointer.Retained...)
		p.Retained[len(p.Retained)-1].SupersededAt = receipt.VerifiedAt
	}
	p.Retained = append(p.Retained, Generation{Revision: p.Revision, Manifest: p.Manifest, Docs: p.Docs, Keys: p.Keys, URLs: p.URLs, PublishedAt: receipt.VerifiedAt})
	return p, nil
}
func matchFinalPointer(parent, candidate *Snapshot, receipt Receipt) error {
	p, e := finalisePointer(parent, candidate.Pointer, receipt)
	if e != nil {
		return corrupt(e)
	}
	data, e := EncodePointer(p)
	if e != nil {
		return e
	}
	if sum(data) != candidate.Digest {
		return fail(CodeCorruptState, "verified retention differs from published parent and receipt")
	}
	return nil
}

// Settle finishes only a promotion whose exact bound bytes are already root.
// It never turns a pending candidate into a published root on its own.
func (tx *Locked) Settle() error {
	if e := tx.check(); e != nil {
		return e
	}
	if e := tx.settleGC(); e != nil {
		return e
	}
	parent, e := tx.Root()
	if e != nil {
		return e
	}
	j, e := tx.Journal()
	if e != nil {
		return e
	}
	if j == nil {
		// A prior interruption may have removed the journal before its
		// directory sync. Seal that namespace before trusting the root.
		if parent != nil {
			return tx.syncDir(".", "root.json")
		}
		return nil
	}
	if j.Phase == PhaseVerified && parent != nil && parent.Digest == j.CandidatePointer {
		if e = matchCandidate(parent, *j); e != nil {
			return e
		}
		return tx.ClearJournal()
	}
	if e = matchParent(parent, *j); e != nil {
		return e
	}
	candidate, e := tx.Candidate()
	if e != nil {
		return e
	}
	if candidate == nil {
		return nil
	}
	if e = matchCandidate(candidate, *j); e != nil {
		return e
	}
	if j.Phase == PhaseVerified {
		return matchFinalPointer(parent, candidate, j.Receipt)
	}
	return nil
}

// RecordVerified binds the final retention metadata and the receipt before
// Commit can rename the candidate. Repeating finalisation uses the parent,
// never an already amended candidate retention list.
func (tx *Locked) RecordVerified(receipt Receipt) error {
	if e := tx.check(); e != nil {
		return e
	}
	if e := tx.gcReady(); e != nil {
		return e
	}
	j, e := tx.Journal()
	if e != nil {
		return e
	}
	if j == nil || !receipt.validVerified(*j) || (j.Phase != PhaseVisible && j.Phase != PhaseVerified) {
		return fail(CodeInvalidReceipt, "receipt or journal is not verified")
	}
	parent, e := tx.Root()
	if e != nil {
		return e
	}
	if e = matchParent(parent, *j); e != nil {
		return e
	}
	candidate, e := tx.Candidate()
	if e != nil {
		return e
	}
	if e = matchCandidate(candidate, *j); e != nil {
		return e
	}
	if j.Phase == PhaseVerified {
		if j.Receipt != receipt {
			return fail(CodeInvalidReceipt, "receipt differs from verified journal")
		}
		return matchFinalPointer(parent, candidate, receipt)
	}
	p, e := finalisePointer(parent, candidate.Pointer, receipt)
	if e != nil {
		return e
	}
	if e = tx.WriteCandidate(p); e != nil {
		return e
	}
	final, e := tx.Candidate()
	if e != nil {
		return e
	}
	j.Phase, j.CandidatePointer, j.Receipt = PhaseVerified, final.Digest, receipt
	return tx.WriteJournal(*j)
}
func (tx *Locked) Commit(receipt Receipt) error {
	if e := tx.check(); e != nil {
		return e
	}
	if e := tx.gcReady(); e != nil {
		return e
	}
	j, e := tx.Journal()
	if e != nil {
		return e
	}
	if j == nil || j.Phase != PhaseVerified || j.Receipt != receipt || !receipt.validVerified(*j) {
		return fail(CodeInvalidReceipt, "commit requires its verified non-dry-run receipt")
	}
	parent, e := tx.Root()
	if e != nil {
		return e
	}
	if e = matchParent(parent, *j); e != nil {
		return e
	}
	candidate, e := tx.Candidate()
	if e != nil {
		return e
	}
	if candidate == nil {
		return fail(CodeInvalidReceipt, "candidate is missing")
	}
	if e = matchCandidate(candidate, *j); e != nil {
		return e
	}
	if e = matchFinalPointer(parent, candidate, receipt); e != nil {
		return e
	}
	if e = tx.promote(); e != nil {
		return e
	}
	return tx.ClearJournal()
}
