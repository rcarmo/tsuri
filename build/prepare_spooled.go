package build

import (
	"context"
	"os"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/state"
)

// PrepareSpooled prepares an initial candidate from a sealed change spool.
// The caller keeps the spool open until the plan is discarded.
func PrepareSpooled(ctx context.Context, store *state.Store, spool *ChangeSpool, options Options) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store == nil || spool == nil || spool.closed || !spool.sealed {
		return nil, invalid("missing store or sealed change spool")
	}
	if err := options.Config.Validate(); err != nil {
		return nil, invalid("invalid configuration")
	}
	if len(options.Config.Metadata) > 254 || !text(options.Lineage) || strings.ContainsRune(options.Lineage, 0) {
		return nil, invalid("invalid configuration or lineage")
	}
	options.Config.Metadata = slices.Clone(options.Config.Metadata)
	bundle, err := snapshotBundle(options.Client)
	if err != nil {
		return nil, err
	}
	options.Client = bundle
	for _, dir := range []string{spool.dir, options.ScratchDir} {
		if dir == "" {
			continue
		}
		if _, err := state.Open(dir, store.OutputDir()); err != nil {
			return nil, err
		}
		if _, err := state.Open(dir, store.Dir()); err != nil {
			return nil, err
		}
	}
	input := ChangeSet{Complete: spool.Complete()}
	var result *Plan
	if !options.DryRun {
		err = store.WithLock(ctx, func(tx *state.Locked) error {
			if err := tx.CheckReady(); err != nil {
				return err
			}
			parent, err := tx.Root()
			if err != nil {
				return err
			}
			if parent != nil {
				return invalid("spooled preparation requires an empty parent")
			}
			result, err = makePlanFromInput(ctx, store, nil, input, options, spool, tx)
			if err != nil {
				return err
			}
			return persistPlan(tx, result)
		})
	} else {
		if options.ScratchDir == "" {
			return nil, invalid("dry run requires scratch directory")
		}
		scratch, e := state.Open(options.ScratchDir, store.OutputDir())
		if e != nil {
			return nil, e
		}
		if e = os.MkdirAll(options.ScratchDir, 0700); e != nil {
			return nil, e
		}
		parent, e := store.Root(ctx)
		if e != nil {
			return nil, e
		}
		if parent != nil {
			return nil, invalid("spooled preparation requires an empty parent")
		}
		if e = checkDryJournal(ctx, store, parent); e != nil {
			return nil, e
		}
		result, err = makePlanFromInput(ctx, store, nil, input, options, spool, nil)
		if e = sameSource(ctx, store, parent); e != nil {
			return nil, e
		}
		if err != nil {
			return nil, err
		}
		err = scratch.WithLock(ctx, func(tx *state.Locked) error {
			root, e := tx.Root()
			if e != nil {
				return e
			}
			journal, e := tx.Journal()
			if e != nil {
				return e
			}
			if root != nil || journal != nil {
				return invalid("scratch store has publication state")
			}
			return persistPlan(tx, result)
		})
		if err == nil {
			err = sameSource(ctx, store, parent)
		}
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}
