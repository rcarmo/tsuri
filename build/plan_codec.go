package build

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

const MaxPlanJSONSize = state.PlanLimit

// savedPlan contains no runtime handles, decoded manifest roots or object bodies.
// Pointer JSON owns its role-selected root decoding in the state package.
type planInputSnapshot struct {
	Digest format.Digest `json:"digest"`
	Size   int64         `json:"size"`
}

type savedPlan struct {
	Schema      string              `json:"schema"`
	Parent      format.Digest       `json:"parent"`
	Pointer     json.RawMessage     `json:"pointer"`
	Public      []format.Descriptor `json:"public"`
	Private     []format.Descriptor `json:"private"`
	Released    []format.Descriptor `json:"released"`
	ClientFiles []index.AssetFile   `json:"client_files"`
	Changes     ChangeSet           `json:"changes"`
	Input       *planInputSnapshot  `json:"input,omitempty"`
	Counters    Counters            `json:"counters"`
	Unchanged   bool                `json:"unchanged"`
}

func planDescriptors(objects []tree.Object) []format.Descriptor {
	if objects == nil {
		return nil
	}
	descriptors := make([]format.Descriptor, len(objects))
	for i, o := range objects {
		descriptors[i] = o.Descriptor
	}
	return descriptors
}

// EncodePlan encodes a durable preparation handoff without immutable object bytes.
// Delta verification remains the publication controller's responsibility.
func EncodePlan(p *Plan) ([]byte, error) {
	if p == nil || p.DryRun || p.spool != nil && p.inputSnapshot == nil {
		return nil, invalid("only durable preparation plans can be saved")
	}
	parent := format.Digest("")
	if p.Parent != nil {
		parent = p.Parent.Digest
	}
	pointer, err := state.EncodePointer(p.Pointer)
	if err != nil {
		return nil, invalid("invalid plan pointer")
	}
	wire := savedPlan{Schema: "tsuri-plan-2", Parent: parent, Pointer: pointer, Public: planDescriptors(p.Public), Private: planDescriptors(p.Private), Released: p.Released, ClientFiles: p.ClientFiles, Changes: p.Changes, Input: p.inputSnapshot, Counters: p.Counters, Unchanged: p.Unchanged}
	raw, err := json.Marshal(wire)
	if err != nil || len(raw) > MaxPlanJSONSize {
		return nil, invalid("plan cannot be encoded within its JSON limit")
	}
	return raw, nil
}

// SavePlan atomically saves the handoff only while the source and candidate
// still match the prepared plan. It returns the exact bytes for safe cleanup.
func SavePlan(ctx context.Context, s *state.Store, p *Plan) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil || p == nil || p.DryRun {
		return nil, invalid("missing private store or durable plan")
	}
	var raw []byte
	err := s.WithLock(ctx, func(tx *state.Locked) error {
		parent, err := tx.Root()
		if err != nil {
			return err
		}
		if (parent == nil) != (p.Parent == nil) || parent != nil && parent.Digest != p.Parent.Digest {
			return &state.Error{Code: state.CodeConflict, Message: "plan parent changed before saving"}
		}
		bound := parent
		if !p.Unchanged {
			bound, err = tx.Candidate()
			if err != nil {
				return err
			}
		}
		pointer, err := state.EncodePointer(p.Pointer)
		if err != nil {
			return invalid("invalid preparation pointer")
		}
		if bound == nil || bound.Digest != hashBytes(pointer) {
			return &state.Error{Code: state.CodeConflict, Message: "plan candidate changed before saving"}
		}
		copyPlan := *p
		if p.spool != nil {
			reader, err := p.spool.snapshot()
			if err != nil {
				return err
			}
			digest, size, err := tx.PutPlanInput(reader)
			if err != nil {
				return err
			}
			copyPlan.inputSnapshot = &planInputSnapshot{Digest: digest, Size: size}
		}
		raw, err = EncodePlan(&copyPlan)
		if err != nil {
			return err
		}
		if err = tx.WritePlan(raw); err != nil {
			return err
		}
		p.inputSnapshot = copyPlan.inputSnapshot
		return nil
	})
	if err != nil {
		return nil, err
	}
	return raw, nil
}

// DecodePlan binds a saved preparation handoff to the matching private snapshot.
// It does not lock or mutate the store; publication rechecks the binding under lock.
func DecodePlan(ctx context.Context, s *state.Store, raw []byte) (*Plan, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if s == nil || len(raw) == 0 || len(raw) > MaxPlanJSONSize {
		return nil, invalid("missing store or invalid plan JSON size")
	}
	var wire savedPlan
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&wire); err != nil || wire.Schema != "tsuri-plan-2" {
		return nil, invalid("invalid plan JSON or schema")
	}
	pointerModel, err := state.DecodePointer(wire.Pointer, false)
	if err != nil {
		return nil, invalid("invalid plan pointer")
	}
	pointer, err := state.EncodePointer(pointerModel)
	if err != nil {
		return nil, invalid("invalid plan pointer")
	}
	wire.Pointer = pointer
	canonical, err := json.Marshal(wire)
	if err != nil || !bytes.Equal(raw, canonical) {
		return nil, invalid("plan JSON is not canonical")
	}
	parent, err := s.Root(ctx)
	if err != nil {
		return nil, err
	}
	digest := format.Digest("")
	if parent != nil {
		digest = parent.Digest
	}
	if wire.Parent != digest {
		return nil, &state.Error{Code: state.CodeConflict, Message: "saved plan parent differs from published snapshot"}
	}
	bound := parent
	if !wire.Unchanged {
		bound, err = s.Candidate(ctx)
		if err != nil {
			return nil, err
		}
	}
	if bound == nil || bound.Digest != hashBytes(pointer) {
		return nil, &state.Error{Code: state.CodeConflict, Message: "saved plan differs from stored candidate"}
	}
	plan, err := readSavedPlan(ctx, s, wire, pointerModel, parent, bound)
	if err != nil {
		return nil, err
	}
	if wire.Input != nil {
		if parent != nil || wire.Unchanged {
			return nil, invalid("spooled plan requires an initial candidate")
		}
		file, err := s.OpenPlanInput(ctx, wire.Input.Digest, wire.Input.Size)
		if err != nil {
			return nil, planReadError(err)
		}
		spool, err := openSnapshot(ctx, file, wire.Input.Size, wire.Changes.Complete)
		if err != nil {
			_ = file.Close()
			return nil, planReadError(err)
		}
		plan.spool, plan.ownsSpool, plan.inputSnapshot = spool, true, wire.Input
	}
	return plan, nil
}

func readSavedPlan(ctx context.Context, s *state.Store, wire savedPlan, pointer state.Pointer, parent, bound *state.Snapshot) (result *Plan, resultErr error) {
	// Reconcile even a failed object read: concurrent replacement can retire
	// its inputs and must not be diagnosed as immutable-source corruption.
	defer func() {
		if errors.Is(resultErr, context.Canceled) || errors.Is(resultErr, context.DeadlineExceeded) {
			return
		}
		if err := checkSavedPlanSnapshots(ctx, s, wire.Unchanged, parent, bound); err != nil {
			result, resultErr = nil, err
		}
	}()
	p := &Plan{Parent: parent, Pointer: pointer, Released: wire.Released, ClientFiles: wire.ClientFiles, Changes: wire.Changes, Counters: wire.Counters, Unchanged: wire.Unchanged, source: s}
	var err error
	if parent != nil {
		temp := &Plan{Counters: Counters{ObjectsRead: map[string]uint64{}}}
		p.ParentManifest, _, err = parentGeneration(ctx, s, parent, temp)
		if err != nil {
			return nil, planReadError(err)
		}
		p.ParentHead = temp.ParentHead
	}
	object, err := loadPlanObject(ctx, s, pointer.Manifest)
	if err != nil {
		return nil, err
	}
	record, err := format.DecodeRecord(object.Stored, object.Descriptor, format.Context{})
	if err != nil {
		return nil, planReadError(err)
	}
	manifest, ok := record.(*format.Manifest)
	if !ok {
		return nil, corruptPlan("saved manifest is not a manifest")
	}
	p.Manifest, p.ManifestObject = *manifest, object
	p.Head, err = format.RestoreHead(object.Descriptor, manifest.Assets, p.Pointer.HeadTag)
	if err != nil {
		return nil, corruptPlan("saved head tag differs from manifest")
	}
	load := func(descriptors []format.Descriptor) ([]tree.Object, error) {
		if descriptors == nil {
			return nil, nil
		}
		objects := make([]tree.Object, len(descriptors))
		for i, d := range descriptors {
			var err error
			objects[i], err = loadPlanObject(ctx, s, d)
			if err != nil {
				return nil, err
			}
		}
		return objects, nil
	}
	p.Public, err = load(wire.Public)
	if err != nil {
		return nil, err
	}
	p.Private, err = load(wire.Private)
	if err != nil {
		return nil, err
	}
	return p, nil
}

func checkSavedPlanSnapshots(ctx context.Context, s *state.Store, unchanged bool, parent, bound *state.Snapshot) error {
	current, err := s.Root(ctx)
	if err != nil {
		return err
	}
	if (current == nil) != (parent == nil) || current != nil && current.Digest != parent.Digest {
		return &state.Error{Code: state.CodeConflict, Message: "saved plan snapshot changed during reopening"}
	}
	if !unchanged {
		current, err = s.Candidate(ctx)
		if err != nil {
			return err
		}
		if current == nil || current.Digest != bound.Digest {
			return &state.Error{Code: state.CodeConflict, Message: "saved candidate changed during reopening"}
		}
	}
	return nil
}

func planReadError(err error) error {
	if err == nil {
		return nil
	}
	if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	return &state.Error{Code: state.CodeCorruptState, Message: "saved plan immutable input is unavailable or corrupt", Cause: err}
}
func loadPlanObject(ctx context.Context, s *state.Store, d format.Descriptor) (tree.Object, error) {
	raw, err := s.Fetch(ctx, d)
	if err != nil {
		return tree.Object{}, planReadError(err)
	}
	return tree.Object{Descriptor: d, Stored: raw}, nil
}
