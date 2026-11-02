package state

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

func TestStoreReadOnlyAndDiscard(t *testing.T) {
	for _, phase := range []Phase{PhasePrepared, PhaseObjectsVerified, PhaseSwapPending, PhaseVisible, PhaseVerified, PhaseConflict} {
		t.Run(string(phase), func(t *testing.T) {
			s := freshStore(t)
			commitFixture(t, s, pointerFixture(t, 1))
			parent, e := s.Root(ctx)
			if e != nil {
				t.Fatal(e)
			}
			r := prepareFixture(t, s, pointerFixture(t, 2))
			if e = s.WithLock(ctx, func(tx *Locked) error {
				if phase == PhaseVerified {
					return tx.RecordVerified(r)
				}
				j, e := tx.Journal()
				if e != nil {
					return e
				}
				j.Phase = phase
				return tx.WriteJournal(*j)
			}); e != nil {
				t.Fatal(e)
			}
			before, e := os.ReadFile(filepath.Join(s.Dir(), "journal.json"))
			if e != nil {
				t.Fatal(e)
			}
			read, e := s.Journal(ctx)
			if e != nil || read.Phase != phase {
				t.Fatal("read-only journal", e)
			}
			candidate, e := s.Candidate(ctx)
			if e != nil || candidate.Pointer.Revision != 2 {
				t.Fatal("read-only candidate", e)
			}
			after, e := os.ReadFile(filepath.Join(s.Dir(), "journal.json"))
			if e != nil || !bytes.Equal(before, after) {
				t.Fatal("read-only access changed journal", e)
			}
			if e = s.WithLock(ctx, func(tx *Locked) error {
				ready := tx.CheckReady()
				if phase != PhasePrepared && phase != PhaseObjectsVerified {
					if CodeOf(ready) != CodeBlocked {
						t.Fatal("pending publication not blocked", ready)
					}
					if e := tx.Discard(); CodeOf(e) != CodeBlocked {
						t.Fatal("discarded pending publication", e)
					}
					return nil
				}
				if ready != nil {
					return ready
				}
				if e := tx.Discard(); e != nil {
					return e
				}
				j, e := tx.Journal()
				if e != nil {
					return e
				}
				candidate, e := tx.Candidate()
				if j != nil || candidate != nil {
					t.Fatal("abandoned preparation still present")
				}
				return e
			}); e != nil {
				t.Fatal(e)
			}
			root, e := s.Root(ctx)
			if e != nil || root.Digest != parent.Digest {
				t.Fatal("discard or blocked operation changed parent", e)
			}
		})
	}
}
func TestStoreReceiptCannotPrecedeParent(t *testing.T) {
	s := freshStore(t)
	commitFixture(t, s, pointerFixture(t, 1))
	r := prepareFixture(t, s, pointerFixture(t, 2))
	r.VerifiedAt = "2026-11-02T01:00:00Z"
	if e := s.WithLock(ctx, func(tx *Locked) error { return tx.RecordVerified(r) }); CodeOf(e) != CodeInvalidReceipt {
		t.Fatal("receipt predates parent", e)
	}
}
