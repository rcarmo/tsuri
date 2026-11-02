package publish

import (
	"context"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/state"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

// verifyPrivateDelta checks persisted additions without walking equal subtrees.
// Descriptor diffs expand changed nodes; Describe and HasReference bind each new
// leaf/node's checked payload back to its candidate root context.
func verifyPrivateDelta(ctx context.Context, tx *state.Locked) error {
	parent, err := tx.Root()
	if err != nil {
		return err
	}
	candidate, err := tx.Candidate()
	if err != nil {
		return err
	}
	if candidate == nil {
		return protocolError(state.CodeCorruptState, "candidate is missing during verification", nil)
	}
	old := state.Pointer{}
	if parent != nil {
		old = parent.Pointer
	}
	next := candidate.Pointer
	for _, roots := range []struct {
		role      format.Role
		old, next state.Root
	}{
		{format.RoleDocs, old.Docs, next.Docs},
		{format.RoleKeys, old.Keys, next.Keys},
		{format.RoleKeys, old.URLs, next.URLs},
		{format.RoleIntervals, old.Intervals, next.Intervals},
	} {
		previous := roots.old.Native()
		if parent == nil {
			previous = format.Root{Role: roots.role}
		}
		current := roots.next.Native()
		collection := privateTree(roots.role)
		delta, err := tree.Diff(ctx, tx.Fetch, collection, previous, current)
		if err != nil {
			return err
		}
		for _, descriptor := range delta.Added {
			entry, level, err := tree.Describe(ctx, tx.Fetch, collection, descriptor)
			if err != nil {
				return err
			}
			found, err := tree.HasReference(ctx, tx.Fetch, collection, current, level, entry)
			if err != nil {
				return err
			}
			if !found {
				return protocolError(state.CodeCorruptState, "stored private object differs from candidate context", nil)
			}
		}
	}
	return nil
}
