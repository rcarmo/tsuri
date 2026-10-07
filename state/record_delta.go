package state

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/internal/dirlock"
)

// VerifiedRecords is an opaque process-local trust handle. Its zero value is
// invalid. It assumes store-owned objects remain immutable between checks.
type VerifiedRecords struct{ proof *recordProof }
type recordProof struct{ dir, root string }

func (v VerifiedRecords) Root() string {
	if v.proof == nil {
		return ""
	}
	return v.proof.root
}

// RecordDelta binds a candidate to its audited parent and exact touched bytes.
// Callers cannot supply arbitrary root strings or change its internal proof.
type RecordDelta struct{ proof *recordDeltaProof }
type recordDeltaProof struct {
	parent  VerifiedRecords
	root    string
	checked map[string][]byte
}

func (d RecordDelta) Root() string {
	if d.proof == nil {
		return ""
	}
	return d.proof.root
}

func (s RecordStore) resolvedDir() (string, error) {
	abs, err := filepath.Abs(s.Dir)
	if err != nil {
		return "", err
	}
	return filepath.EvalSymlinks(abs)
}
func (s RecordStore) accepts(v VerifiedRecords) error {
	if v.proof == nil {
		return fmt.Errorf("unverified private record parent")
	}
	dir, err := s.resolvedDir()
	if err != nil {
		return err
	}
	if dir != v.proof.dir {
		return fmt.Errorf("private record proof belongs to another store")
	}
	return nil
}

// Verify audits a complete closure. Use after restart, migration or recovery.
func (s RecordStore) Verify(ctx context.Context, root string) (VerifiedRecords, error) {
	if err := ctx.Err(); err != nil {
		return VerifiedRecords{}, err
	}
	unlock, err := dirlock.Lock(s.Dir)
	if err != nil {
		return VerifiedRecords{}, err
	}
	defer unlock()
	if err = s.Audit(ctx, root); err != nil {
		return VerifiedRecords{}, err
	}
	dir, err := s.resolvedDir()
	if err != nil {
		return VerifiedRecords{}, err
	}
	return VerifiedRecords{proof: &recordProof{dir: dir, root: root}}, nil
}

// PrepareDelta constructs a canonical candidate using only changed-key paths.
// Proof is derived from the audited parent and this store's own tree operations,
// never by accepting an arbitrary caller-provided candidate digest.
func (s RecordStore) PrepareDelta(ctx context.Context, parent VerifiedRecords, changes []RecordChange) (RecordDelta, RecordCost, error) {
	if err := ctx.Err(); err != nil {
		return RecordDelta{}, RecordCost{}, err
	}
	if err := s.accepts(parent); err != nil {
		return RecordDelta{}, RecordCost{}, err
	}
	t := s.transaction(ctx)
	root, err := s.apply(t, parent.Root(), changes)
	if err != nil {
		return RecordDelta{}, t.cost, err
	}
	return RecordDelta{proof: &recordDeltaProof{parent: parent, root: root, checked: t.checked}}, t.cost, nil
}

// ParentRoot returns the parent bound into the opaque delta proof.
func (d RecordDelta) ParentRoot() string {
	if d.proof == nil {
		return ""
	}
	return d.proof.parent.Root()
}

// CheckDelta checks admission without changing the private head.
func (s RecordStore) CheckDelta(ctx context.Context, delta RecordDelta) (RecordCost, error) {
	_, cost, err := s.admitDelta(ctx, delta, false)
	return cost, err
}

// CommitDelta rechecks all touched/emitted nodes, rejects stale durable parents,
// and switches the root last. Untouched closure is trusted from the parent.
func (s RecordStore) CommitDelta(ctx context.Context, delta RecordDelta) (VerifiedRecords, RecordCost, error) {
	return s.admitDelta(ctx, delta, true)
}

func (s RecordStore) admitDelta(ctx context.Context, delta RecordDelta, commit bool) (VerifiedRecords, RecordCost, error) {
	cost := RecordCost{}
	if err := ctx.Err(); err != nil {
		return VerifiedRecords{}, cost, err
	}
	if delta.proof == nil {
		return VerifiedRecords{}, cost, fmt.Errorf("unverified private record delta")
	}
	p := delta.proof
	if err := s.accepts(p.parent); err != nil {
		return VerifiedRecords{}, cost, err
	}
	unlock, err := dirlock.Lock(s.Dir)
	if err != nil {
		return VerifiedRecords{}, cost, err
	}
	defer unlock()
	head, err := s.Head(ctx)
	if err != nil {
		return VerifiedRecords{}, cost, err
	}
	if head != p.parent.Root() {
		return VerifiedRecords{}, cost, ErrRecordConflict
	}
	t := s.transaction(ctx)
	for root, expected := range p.checked {
		n, err := t.load(root)
		if err != nil {
			return VerifiedRecords{}, t.cost, err
		}
		actual, err := json.Marshal(n)
		if err != nil || !bytes.Equal(actual, expected) {
			return VerifiedRecords{}, t.cost, fmt.Errorf("private delta node changed")
		}
	}
	if err = ctx.Err(); err != nil {
		return VerifiedRecords{}, t.cost, err
	}
	if commit && head != p.root {
		if err = s.writeAtomic(filepath.Join(s.Dir, "records-head"), []byte(p.root+"\n")); err != nil {
			return VerifiedRecords{}, t.cost, err
		}
	}
	return VerifiedRecords{proof: &recordProof{dir: p.parent.proof.dir, root: p.root}}, t.cost, nil
}

// ExtendDelta adds private control records to a prepared transaction without
// publishing an intermediate root. The original audited parent stays fixed.
func (s RecordStore) ExtendDelta(ctx context.Context, delta RecordDelta, changes []RecordChange) (RecordDelta, RecordCost, error) {
	if delta.proof == nil {
		return RecordDelta{}, RecordCost{}, fmt.Errorf("unverified delta")
	}
	if err := s.accepts(delta.proof.parent); err != nil {
		return RecordDelta{}, RecordCost{}, err
	}
	t := s.transaction(ctx)
	root, err := s.apply(t, delta.Root(), changes)
	if err != nil {
		return RecordDelta{}, t.cost, err
	}
	checked := make(map[string][]byte, len(delta.proof.checked)+len(t.checked))
	for r, b := range delta.proof.checked {
		checked[r] = b
	}
	for r, b := range t.checked {
		checked[r] = b
	}
	return RecordDelta{proof: &recordDeltaProof{parent: delta.proof.parent, root: root, checked: checked}}, t.cost, nil
}
