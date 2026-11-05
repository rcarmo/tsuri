package build

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"os"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

// ClientBundle replaces declared assets; an empty Entry selects library mode.
type ClientBundle struct {
	Entry string
	Files []index.AssetFile
}

// Options selects configuration, lineage, client assets and scratch planning.
type Options struct {
	Config     state.Config
	Lineage    string
	Client     *ClientBundle
	DryRun     bool
	ScratchDir string
}

// Counters records completed preparation work; bytes exclude directory syncs.
type Counters struct {
	DocumentsAnalysed, DocumentsRead, ChunksRecut, BytesWritten, PointerBytesWritten uint64
	ObjectsRead, ObjectsWritten                                                      map[string]uint64
}

// Plan owns a candidate and its exact public/private object closure delta.
type Plan struct {
	Parent            *state.Snapshot
	ParentManifest    *format.Manifest
	ParentHead        []byte
	Manifest          format.Manifest
	ManifestObject    tree.Object
	Head              []byte
	Pointer           state.Pointer
	Public, Private   []tree.Object
	ClientFiles       []index.AssetFile
	Released          []format.Descriptor
	Changes           ChangeSet
	Counters          Counters
	Unchanged, DryRun bool
	source            *state.Store
	spool             *ChangeSpool
	ownsSpool         bool
	inputSnapshot     *planInputSnapshot
	installed         map[format.Digest]format.Descriptor
}

// Close releases resources owned by a reopened plan.
func (p *Plan) Close() error {
	if p == nil || !p.ownsSpool {
		return nil
	}
	p.ownsSpool = false
	return p.spool.Close()
}

// Spooled reports whether this plan still depends on disposable input scratch.
func (p *Plan) Spooled() bool { return p != nil && p.spool != nil }

// WalkSpooledChanges visits owned winning changes from the plan's input scratch.
func (p *Plan) WalkSpooledChanges(ctx context.Context, visit func(Change) error) error {
	if p == nil || p.spool == nil {
		return invalid("plan has no spooled input")
	}
	return p.spool.Walk(ctx, visit)
}

// SpooledChange reads an owned winning change from the plan's input scratch.
func (p *Plan) SpooledChange(ctx context.Context, key string) (Change, error) {
	if p == nil || p.spool == nil {
		return Change{}, invalid("plan has no spooled input")
	}
	return p.spool.Get(ctx, key)
}

// Prepare computes and stores an unpublished candidate; dry runs use scratch only.
func Prepare(ctx context.Context, store *state.Store, changes ChangeSet, options Options) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if store == nil {
		return nil, invalid("missing source store")
	}
	input, err := Normalise(changes)
	if err != nil {
		return nil, err
	}
	if err = options.Config.Validate(); err != nil {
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
	if options.ScratchDir != "" {
		if _, err = state.Open(options.ScratchDir, store.OutputDir()); err != nil {
			return nil, err
		}
		if _, err = state.Open(options.ScratchDir, store.Dir()); err != nil {
			return nil, err
		}
	}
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
			result, err = makePlan(ctx, store, parent, input, options)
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
		if _, e = state.Open(options.ScratchDir, store.Dir()); e != nil {
			return nil, e
		}
		if e = os.MkdirAll(options.ScratchDir, 0700); e != nil {
			return nil, e
		}
		parent, e := store.Root(ctx)
		if e != nil {
			return nil, e
		}
		result, err = readOnlyPlan(ctx, store, parent, input, options)
		if err != nil {
			return nil, err
		}
		if !result.Unchanged {
			err = scratch.WithLock(ctx, func(tx *state.Locked) error {
				root, e := tx.Root()
				if e != nil {
					return e
				}
				j, e := tx.Journal()
				if e != nil {
					return e
				}
				if root != nil || j != nil {
					return invalid("scratch store has publication state")
				}
				return persistPlan(tx, result)
			})
		}
		if err == nil {
			err = sameSource(ctx, store, parent)
		}
	}
	if err != nil {
		return nil, err
	}
	return result, nil
}

func corruptPlan(message string) error {
	return &state.Error{Code: state.CodeCorruptState, Message: message}
}
func sameSource(ctx context.Context, s *state.Store, parent *state.Snapshot) error {
	now, err := s.Root(ctx)
	if err != nil {
		return err
	}
	if (now == nil) != (parent == nil) || now != nil && now.Digest != parent.Digest {
		return &state.Error{Code: state.CodeConflict, Message: "dry-run source pointer changed"}
	}
	return checkDryJournal(ctx, s, now)
}
func checkDryJournal(ctx context.Context, s *state.Store, parent *state.Snapshot) error {
	gc, err := s.GC(ctx)
	if err != nil {
		return err
	}
	if gc != nil && gc.Phase == "active" {
		return &state.Error{Code: state.CodeBlocked, Message: "GC intent requires collection completion"}
	}
	j, err := s.Journal(ctx)
	if err != nil || j == nil {
		return err
	}
	if j.Phase != state.PhasePrepared && j.Phase != state.PhaseObjectsVerified {
		return &state.Error{Code: state.CodeBlocked, Message: "publication requires reconciliation"}
	}
	candidate, err := s.Candidate(ctx)
	if err != nil {
		return err
	}
	if candidate == nil {
		return corruptPlan("journal candidate missing")
	}
	expected, err := state.NewJournal(parent, *candidate, j.ParentETag)
	if err != nil {
		return err
	}
	expected.Phase = j.Phase
	if *j != expected {
		return corruptPlan("journal snapshot identity differs")
	}
	return nil
}
func persistPlan(tx *state.Locked, p *Plan) error {
	if p.Unchanged {
		return nil
	}
	roles := map[format.Digest]string{}
	for _, objects := range [][]tree.Object{p.Public, p.Private} {
		for _, o := range objects {
			if descriptor, installed := p.installed[o.Descriptor.Digest]; installed && descriptor != o.Descriptor {
				return corruptPlan("installed object descriptor differs")
			}
			if err := tx.PutObject(o.Stored, o.Descriptor); err != nil {
				return err
			}
			role, err := objectRole(o)
			if err != nil {
				return err
			}
			roles[o.Descriptor.Digest] = role
		}
	}
	writes, err := tx.ObjectWrites()
	if err != nil {
		return err
	}
	for d, size := range writes {
		p.Counters.ObjectsWritten[roles[d]]++
		p.Counters.BytesWritten += uint64(size)
	}
	current, err := tx.Candidate()
	if err != nil {
		return err
	}
	data, err := state.EncodePointer(p.Pointer)
	if err != nil {
		return err
	}
	if current != nil && current.Digest == hashBytes(data) {
		return nil
	}
	j, err := tx.Journal()
	if err != nil {
		return err
	}
	if j != nil {
		if err = tx.CheckReady(); err != nil {
			return err
		}
		if err = tx.ClearJournal(); err != nil {
			return err
		}
	}
	if err = tx.WriteCandidate(p.Pointer); err != nil {
		return err
	}
	p.Counters.PointerBytesWritten = uint64(len(data))
	p.Counters.BytesWritten += uint64(len(data))
	return nil
}
func lineage() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	return hex.EncodeToString(b[:]), nil
}

func readOnlyPlan(ctx context.Context, s *state.Store, parent *state.Snapshot, input ChangeSet, o Options) (*Plan, error) {
	if err := checkDryJournal(ctx, s, parent); err != nil {
		return nil, err
	}
	p, planErr := makePlan(ctx, s, parent, input, o)
	// A concurrent commit/GC can invalidate an old read. Reconcile the
	// snapshot even after failure before diagnosing immutable source damage.
	if err := sameSource(ctx, s, parent); err != nil {
		return nil, err
	}
	if planErr != nil {
		return nil, planErr
	}
	return p, nil
}
