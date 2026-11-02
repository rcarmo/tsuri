package publish

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"time"

	"gitea.local/rcarmo/tsuri/internal/rewrite/build"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

// Candidate provides bounded public readers to the native verifier and smoke check.
// Callbacks run under the private store lock and must not acquire it again.
type Candidate struct {
	Head     format.Head
	Manifest format.Manifest
	Parent   *format.Head
	Fetch    tree.Fetch
	Read     func(context.Context, string, uint32) ([]byte, error)
}
type Options struct {
	Verify func(context.Context, Candidate) error
	Smoke  func(context.Context, Candidate) error
	Now    func() time.Time
}

func protocolError(code state.Code, message string, cause error) error {
	return &state.Error{Code: code, Message: message, Cause: cause}
}
func validateOptions(ctx context.Context, s *state.Store, h Host, o Options) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || h == nil || o.Verify == nil {
		return invalid("store, host and native verifier are required")
	}
	return nil
}
func tag(head HeadState) format.Digest {
	if head.Bytes == nil {
		return ""
	}
	return hash(head.Bytes)
}
func markConflict(tx *state.Locked, j *state.Journal, cause error) error {
	j.Phase = state.PhaseConflict
	j.CandidatePointer = ""
	j.Receipt = state.Receipt{}
	err := tx.WriteJournal(*j)
	return errors.Join(protocolError(state.CodeConflict, "host head conflicts with publication", cause), err)
}

// Publish verifies a prepared plan and returns a durable receipt. Commit is separate.
// An unchanged plan returns a nil receipt without writing.
func Publish(ctx context.Context, s *state.Store, h Host, p *build.Plan, o Options) (receipt *state.Receipt, err error) {
	if err = validateOptions(ctx, s, h, o); err != nil {
		return nil, err
	}
	if p == nil || p.DryRun {
		return nil, invalid("publication requires a non-dry-run plan")
	}
	err = s.WithLock(ctx, func(tx *state.Locked) error {
		if e := tx.CheckReady(); e != nil {
			return e
		}
		if e := CheckPlan(ctx, s, p); e != nil {
			return e
		}
		if p.Unchanged {
			return nil
		}
		candidate, e := tx.Candidate()
		if e != nil {
			return e
		}
		raw, e := state.EncodePointer(p.Pointer)
		if e != nil {
			return e
		}
		if candidate == nil || candidate.Digest != hash(raw) {
			return invalid("stored candidate differs from publication plan")
		}
		for _, objects := range [][]tree.Object{p.Public, p.Private} {
			for _, object := range objects {
				stored, e := tx.Fetch(ctx, object.Descriptor)
				if e != nil {
					return e
				}
				if !bytes.Equal(stored, object.Stored) {
					return protocolError(state.CodeCorruptState, "stored candidate addition differs", nil)
				}
			}
		}
		head, e := h.Head(ctx)
		if e != nil {
			return e
		}
		j, e := tx.Journal()
		if e != nil {
			return e
		}
		if j == nil {
			var expected format.Digest
			if p.Parent != nil {
				expected = p.Parent.Pointer.HeadTag
			}
			if tag(head) != expected {
				return protocolError(state.CodeConflict, "host head differs from the published parent", nil)
			}
			jValue, e := state.NewJournal(p.Parent, *candidate, head.ETag)
			if e != nil {
				return e
			}
			j = &jValue
			if e = tx.WriteJournal(*j); e != nil {
				return e
			}
		}
		if tag(head) != j.ParentHeadTag || head.ETag != j.ParentETag {
			return markConflict(tx, j, nil)
		}
		upload := func(name string, raw []byte) error {
			if e := h.Put(ctx, name, raw); e != nil {
				return protocolError("upload", "immutable upload failed", e)
			}
			got, e := h.Read(ctx, name, uint32(len(raw)))
			if e != nil {
				return protocolError("upload", "immutable read-back failed", e)
			}
			if !bytes.Equal(got, raw) {
				return protocolError("upload", "immutable read-back differs", nil)
			}
			return nil
		}
		// The manifest is sent after every object and client dependency, including retries.
		for _, object := range p.Public {
			if object.Descriptor.Kind != format.KindManifest {
				if e = upload(object.Descriptor.Path(), object.Stored); e != nil {
					return e
				}
			}
		}
		for _, file := range p.ClientFiles {
			if e = upload(file.Path, file.Bytes); e != nil {
				return e
			}
		}
		if e = upload(p.ManifestObject.Descriptor.Path(), p.ManifestObject.Stored); e != nil {
			return e
		}
		j.Phase = state.PhaseObjectsVerified
		if e = tx.WriteJournal(*j); e != nil {
			return e
		}
		j.Phase = state.PhaseSwapPending
		if e = tx.WriteJournal(*j); e != nil {
			return e
		}
		if e = guardedSwitch(ctx, tx, h, j, j.ParentETag, p.Head, j.HeadTag, j.ParentHeadTag); e != nil {
			return e
		}
		receipt, e = verifyVisible(ctx, tx, h, j, o)
		return e
	})
	if err != nil {
		return nil, err
	}
	return receipt, nil
}

// guardedSwitch reconciles uncertain responses without replacing a foreign head.
func guardedSwitch(ctx context.Context, tx *state.Locked, h Host, j *state.Journal, etag string, raw []byte, target, origin format.Digest) error {
	for attempt := 0; attempt < 3; attempt++ {
		err := h.SwapHead(ctx, etag, raw)
		if errors.Is(err, ErrPrecondition) {
			return markConflict(tx, j, err)
		}
		if err == nil {
			return nil
		}
		if !errors.Is(err, ErrUncertain) {
			return err
		}
		observed, e := h.Head(ctx)
		if e != nil {
			return errors.Join(err, e)
		}
		switch tag(observed) {
		case target:
			return nil
		case origin:
			if observed.ETag != etag {
				return markConflict(tx, j, err)
			}
		default:
			return markConflict(tx, j, err)
		}
	}
	return protocolError("verification", "head switch remains uncertain after three attempts", ErrUncertain)
}

func parentHead(ctx context.Context, tx *state.Locked) ([]byte, error) {
	parent, err := tx.Root()
	if err != nil || parent == nil {
		return nil, err
	}
	raw, err := tx.Fetch(ctx, parent.Pointer.Manifest)
	if err != nil {
		return nil, err
	}
	record, err := format.DecodeRecord(raw, parent.Pointer.Manifest, format.Context{})
	if err != nil {
		return nil, err
	}
	manifest, ok := record.(*format.Manifest)
	if !ok || manifest.Lineage != parent.Pointer.Lineage || manifest.Revision != parent.Pointer.Revision || manifest.Analyser != parent.Pointer.Analyser {
		return nil, protocolError(state.CodeCorruptState, "parent manifest identity differs", nil)
	}
	raw, err = format.RestoreHead(parent.Pointer.Manifest, manifest.Assets, parent.Pointer.HeadTag)
	if err != nil {
		return nil, protocolError(state.CodeCorruptState, "cannot restore parent head", err)
	}
	return raw, nil
}
func candidateView(ctx context.Context, tx *state.Locked, h Host, j *state.Journal, head HeadState) (Candidate, error) {
	var result Candidate
	decoded, err := format.DecodeHead(head.Bytes)
	if err != nil {
		return result, err
	}
	if decoded.Manifest.Digest != j.Manifest.Digest || decoded.Manifest.Size != j.Manifest.StoredSize {
		return result, invalid("visible head manifest differs from journal")
	}
	result.Head = *decoded
	result.Read = h.Read
	result.Fetch = func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if err := d.Validate(false); err != nil {
			return nil, err
		}
		raw, err := h.Read(ctx, d.Path(), d.StoredSize)
		if err != nil {
			return nil, err
		}
		if _, err = format.DecodeRecord(raw, d, format.Context{}); err != nil {
			return nil, err
		}
		stored, err := tx.Fetch(ctx, d)
		if err != nil {
			return nil, err
		}
		if !bytes.Equal(stored, raw) {
			return nil, protocolError(state.CodeCorruptState, "hosted object differs from durable local bytes", nil)
		}
		return raw, nil
	}
	raw, err := result.Fetch(ctx, j.Manifest)
	if err != nil {
		return result, err
	}
	record, err := format.DecodeRecord(raw, j.Manifest, format.Context{})
	if err != nil {
		return result, err
	}
	m, ok := record.(*format.Manifest)
	if !ok || m.Lineage != j.Lineage || m.Revision != j.Revision || m.Analyser != j.Analyser {
		return result, invalid("visible manifest identity differs from journal")
	}
	if _, err = checkedHead(head.Bytes, j.Manifest, j.HeadTag, m.Assets); err != nil {
		return result, err
	}
	result.Manifest = *m
	raw, err = parentHead(ctx, tx)
	if err != nil {
		return result, err
	}
	if raw != nil {
		result.Parent, err = format.DecodeHead(raw)
	}
	return result, err
}
func verifyVisible(ctx context.Context, tx *state.Locked, h Host, j *state.Journal, o Options) (*state.Receipt, error) {
	head, err := h.Head(ctx)
	if err != nil {
		return nil, err
	}
	if tag(head) != j.HeadTag {
		return nil, markConflict(tx, j, nil)
	}
	verified := j.Phase == state.PhaseVerified
	if !verified {
		j.Phase = state.PhaseVisible
		if err = tx.WriteJournal(*j); err != nil {
			return nil, err
		}
	}
	view, verificationErr := candidateView(ctx, tx, h, j, head)
	if verificationErr == nil {
		verificationErr = verifyPrivateDelta(ctx, tx)
	}
	if verificationErr == nil {
		verificationErr = o.Verify(ctx, view)
	}
	if verificationErr == nil && o.Smoke != nil {
		// Reload models so verifier mutations cannot change the smoke-check input.
		view, verificationErr = candidateView(ctx, tx, h, j, head)
		if verificationErr == nil {
			verificationErr = o.Smoke(ctx, view)
		}
	}
	after, err := h.Head(ctx)
	if err != nil {
		return nil, errors.Join(verificationErr, err)
	}
	if tag(after) != j.HeadTag {
		return nil, markConflict(tx, j, verificationErr)
	}
	if verificationErr != nil {
		return nil, protocolError("verification", "candidate verification failed", verificationErr)
	}
	if verified {
		receipt := j.Receipt
		return &receipt, nil
	}
	now := time.Now()
	if o.Now != nil {
		now = o.Now()
	}
	r := state.Receipt{Lineage: j.Lineage, Revision: j.Revision, ParentManifest: j.ParentManifest, Manifest: j.Manifest.Digest, HeadTag: j.HeadTag, Verified: true, VerifiedAt: now.UTC().Format(time.RFC3339Nano)}
	if err = tx.RecordVerified(r); err != nil {
		return nil, err
	}
	return &r, nil
}

// Recover reconciles persisted publication state without requiring the original plan.
func Recover(ctx context.Context, s *state.Store, h Host, o Options) (receipt *state.Receipt, err error) {
	if err = validateOptions(ctx, s, h, o); err != nil {
		return nil, err
	}
	err = s.WithLock(ctx, func(tx *state.Locked) error {
		j, e := tx.Journal()
		if e != nil {
			return e
		}
		if j == nil {
			return protocolError("nothing_to_recover", "publication journal is absent", nil)
		}
		head, e := h.Head(ctx)
		if e != nil {
			return e
		}
		if tag(head) == j.ParentHeadTag {
			if e = tx.ClearJournal(); e != nil {
				return e
			}
			return protocolError("nothing_to_recover", "parent head is still visible", nil)
		}
		if tag(head) != j.HeadTag {
			return markConflict(tx, j, nil)
		}
		candidate, e := tx.Candidate()
		if e != nil {
			return e
		}
		if candidate == nil {
			return protocolError("nothing_to_recover", "publication candidate is absent", nil)
		}
		// WithLock/Settle and WriteJournal bind all remaining candidate identity fields.
		if e = tx.WriteJournal(*j); e != nil {
			return e
		}
		receipt, e = verifyVisible(ctx, tx, h, j, o)
		return e
	})
	if err != nil {
		return nil, err
	}
	return receipt, nil
}

// Rollback restores only the journal's parent and never promotes private state.
func Rollback(ctx context.Context, s *state.Store, h Host) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || h == nil {
		return invalid("rollback requires store and host")
	}
	return s.WithLock(ctx, func(tx *state.Locked) error {
		j, err := tx.Journal()
		if err != nil {
			return err
		}
		if j == nil {
			return protocolError("nothing_to_recover", "publication journal is absent", nil)
		}
		head, err := h.Head(ctx)
		if err != nil {
			return err
		}
		if tag(head) == j.ParentHeadTag {
			return tx.ClearJournal()
		}
		if tag(head) != j.HeadTag {
			return markConflict(tx, j, nil)
		}
		raw, err := parentHead(ctx, tx)
		if err != nil {
			return err
		}
		// Revoke any verified receipt before a rollback can change the public head.
		// Recovery can then reconcile either outcome after a crash or failed read-back.
		j.Phase = state.PhaseSwapPending
		j.CandidatePointer = ""
		j.Receipt = state.Receipt{}
		if err = tx.WriteJournal(*j); err != nil {
			return err
		}
		if err = guardedSwitch(ctx, tx, h, j, head.ETag, raw, j.ParentHeadTag, j.HeadTag); err != nil {
			return err
		}
		after, err := h.Head(ctx)
		if err != nil {
			return err
		}
		if tag(after) != j.ParentHeadTag {
			return markConflict(tx, j, fmt.Errorf("rollback parent is not visible"))
		}
		return tx.ClearJournal()
	})
}
