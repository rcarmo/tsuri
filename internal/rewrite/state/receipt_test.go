package state

import (
	"context"
	"errors"
	"testing"
)

func TestVerifiedJournalBindsRetention(t *testing.T) {
	for _, tamper := range []string{"parent-end", "candidate-publication"} {
		t.Run(tamper, func(t *testing.T) {
			s := freshStore(t)
			commitFixture(t, s, pointerFixture(t, 1))
			r := prepareFixture(t, s, pointerFixture(t, 2))
			if e := s.WithLock(ctx, func(tx *Locked) error {
				parent, e := tx.Root()
				if e != nil {
					return e
				}
				candidate, e := tx.Candidate()
				if e != nil {
					return e
				}
				p := candidate.Pointer
				p.Retained = append([]Generation(nil), parent.Pointer.Retained...)
				p.Retained[0].SupersededAt = r.VerifiedAt
				p.Retained = append(p.Retained, Generation{Revision: p.Revision, Manifest: p.Manifest, Docs: p.Docs, Keys: p.Keys, URLs: p.URLs, PublishedAt: r.VerifiedAt})
				if tamper == "parent-end" {
					p.Retained[0].SupersededAt = "2026-11-02T01:00:01Z"
				} else {
					p.Retained[1].PublishedAt = "2026-11-02T01:00:03Z"
				}
				if e = tx.WriteCandidate(p); e != nil {
					return e
				}
				modified, e := tx.Candidate()
				if e != nil {
					return e
				}
				j, e := tx.Journal()
				if e != nil {
					return e
				}
				j.Phase, j.CandidatePointer, j.Receipt = PhaseVerified, modified.Digest, r
				if e = tx.WriteJournal(*j); CodeOf(e) == CodeCorruptState {
					return nil
				} else if e != nil {
					return e
				}
				if e = tx.Commit(r); CodeOf(e) != CodeCorruptState {
					t.Fatalf("receipt promoted inconsistent %s: %v", tamper, e)
				}
				return nil
			}); e != nil {
				t.Fatal(e)
			}
		})
	}
}
func TestStoreSettleAfterCancelledPromotion(t *testing.T) {
	active := false
	var cancel context.CancelFunc
	s := freshStore(t, WithFaultHook(func(e Event) error {
		if active && e.Operation == "renamed" && e.Path == "root.json" {
			cancel()
		}
		return nil
	}))
	commitFixture(t, s, pointerFixture(t, 1))
	r := prepareFixture(t, s, pointerFixture(t, 2))
	cancelled, c := context.WithCancel(ctx)
	cancel = c
	defer cancel()
	active = true
	if e := s.WithLock(cancelled, func(tx *Locked) error {
		if e := tx.RecordVerified(r); e != nil {
			return e
		}
		return tx.Commit(r)
	}); !errors.Is(e, context.Canceled) {
		t.Fatal("promotion cancellation", e)
	}
	active = false
	if e := s.WithLock(ctx, func(tx *Locked) error {
		root, e := tx.Root()
		if e != nil {
			return e
		}
		j, e := tx.Journal()
		if e != nil {
			return e
		}
		if root.Pointer.Revision != 2 || j != nil {
			t.Fatal("Settle did not finish promotion before callback")
		}
		return nil
	}); e != nil {
		t.Fatal(e)
	}
}
func TestStoreCancelBeforeCandidateRename(t *testing.T) {
	active := false
	var cancel context.CancelFunc
	s := freshStore(t, WithFaultHook(func(e Event) error {
		if active && e.Operation == "file-synced" && e.Path == "candidate.json" {
			cancel()
		}
		return nil
	}))
	commitFixture(t, s, pointerFixture(t, 1))
	r := prepareFixture(t, s, pointerFixture(t, 2))
	cancelled, c := context.WithCancel(ctx)
	cancel = c
	defer cancel()
	active = true
	if e := s.WithLock(cancelled, func(tx *Locked) error { return tx.RecordVerified(r) }); !errors.Is(e, context.Canceled) {
		t.Fatal("candidate cancellation", e)
	}
	active = false
	if e := s.WithLock(ctx, func(tx *Locked) error {
		root, e := tx.Root()
		if e != nil {
			return e
		}
		j, e := tx.Journal()
		if e != nil {
			return e
		}
		if root.Pointer.Revision != 1 || j.Phase != PhaseVisible {
			t.Fatal("cancelled verification changed publication identity")
		}
		if e = tx.RecordVerified(r); e != nil {
			return e
		}
		return tx.Commit(r)
	}); e != nil {
		t.Fatal(e)
	}
}
