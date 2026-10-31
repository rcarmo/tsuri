package publish

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"time"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

// Garbage-collection failure codes (TSURI-008.5, TSURI-008.6).
const (
	// CodeInvalidRetention reports a retention window that does not
	// exceed the client snapshot lifetime plus cache grace.
	CodeInvalidRetention format.Code = "invalid_retention"
	// CodeDelete reports a host that cannot delete or a failed deletion.
	CodeDelete format.Code = "delete"
)

// Deleter is a host that can delete public files. Deleting a missing file
// succeeds.
type Deleter interface {
	Delete(ctx context.Context, path string) error
}

// GCOptions configures PlanGC (TSURI-008.5).
type GCOptions struct {
	Now              time.Time     `json:"now"`
	Retention        time.Duration `json:"retention"`
	SnapshotLifetime time.Duration `json:"snapshot_lifetime"`
	CacheGrace       time.Duration `json:"cache_grace"`
	// Retain lists manifests to keep regardless of age.
	Retain []format.FileRef `json:"retain"`
}

// GCPlan is a private garbage-collection plan.
type GCPlan struct {
	// Policy and Cutoff record the inputs used to determine eligibility.
	Policy GCOptions `json:"policy"`
	Cutoff time.Time `json:"cutoff"`
	// History is the SHA-256 of the history the plan was computed from.
	History string `json:"history"`
	// Delete lists the paths to delete, sorted.
	Delete []string `json:"delete"`
	// Retained and Expired list generations by revision.
	Retained []uint64 `json:"retained"`
	Expired  []uint64 `json:"expired"`
}

// inProgress returns the journal's parent manifest, if a publication is
// in progress, and the paths of the published state, the journal's
// candidate manifest and any stored candidate, which are always kept.
func inProgress(store state.DirStore) (*format.FileRef, []string, error) {
	var parent *format.FileRef
	var paths []string
	j, err := store.Journal()
	if err != nil {
		return nil, nil, err
	}
	if j != nil {
		paths = append(paths, j.Candidate.Path)
		if j.Parent != (format.FileRef{}) {
			p := j.Parent
			parent = &p
		}
	}
	for _, load := range []func() (*state.State, error){store.Candidate, func() (*state.State, error) {
		s, ok, err := store.Published()
		if err == nil && !ok {
			err = os.ErrNotExist
		}
		return s, err
	}} {
		s, err := load()
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, nil, err
		}
		paths = append(paths, s.Manifest.Path)
		for p := range s.Inventory {
			paths = append(paths, p)
		}
	}
	return parent, paths, nil
}

// keep returns every path reachable from the generations for which
// retained holds, from the published state and from a publication in
// progress.
func keep(store state.DirStore, h *state.History, retained func(state.Generation, *format.FileRef) bool) (map[string]bool, *format.FileRef, error) {
	parent, always, err := inProgress(store)
	if err != nil {
		return nil, nil, err
	}
	out := map[string]bool{"head.json": true}
	for _, p := range always {
		out[p] = true
	}
	for _, g := range h.Generations {
		if retained(g, parent) {
			for _, p := range g.Paths {
				out[p] = true
			}
		}
	}
	return out, parent, nil
}

// PlanGC computes a garbage-collection plan from the private history
// (TSURI-008.5). It performs no remote I/O and changes nothing.
func PlanGC(store state.DirStore, opt GCOptions) (*GCPlan, error) {
	if err := validateGCOptions(opt); err != nil {
		return nil, err
	}
	unlock, err := store.Lock()
	if err != nil {
		return nil, err
	}
	defer unlock()
	h, stored, err := store.ReconciledHistory()
	if err != nil {
		return nil, err
	}
	return computeGC(store, h, stored, opt)
}

func validateGCOptions(opt GCOptions) error {
	// Compare without adding, which could overflow.
	if opt.Retention <= 0 || opt.SnapshotLifetime < 0 || opt.CacheGrace < 0 || opt.SnapshotLifetime >= opt.Retention || opt.CacheGrace >= opt.Retention-opt.SnapshotLifetime {
		return fail(CodeInvalidRetention, fmt.Errorf("retention %v must exceed snapshot lifetime %v plus cache grace %v", opt.Retention, opt.SnapshotLifetime, opt.CacheGrace))
	}
	if opt.Now.IsZero() {
		return fail(CodeInvalidRetention, errors.New("no current time"))
	}
	return nil
}

// computeGC reads protected publication state while the caller holds the lock.
func computeGC(store state.DirStore, h *state.History, stored string, opt GCOptions) (*GCPlan, error) {
	// Published browser bundles use one finite snapshot policy. Do not let a
	// caller shorten retention by understating the supported reader lifetime.
	for _, generation := range h.Generations {
		for _, p := range generation.Paths {
			if format.IsClientPath(p) && opt.SnapshotLifetime < format.ClientSnapshotLifetime {
				return nil, fail(CodeInvalidRetention, fmt.Errorf("browser generations require snapshot lifetime of at least %v", format.ClientSnapshotLifetime))
			}
		}
	}
	cutoff := opt.Now.Add(-opt.Retention)
	retained := func(g state.Generation, parent *format.FileRef) bool {
		return g.SupersededAt == nil || g.SupersededAt.After(cutoff) || slices.Contains(opt.Retain, g.Manifest) || (parent != nil && *parent == g.Manifest)
	}
	kept, parent, err := keep(store, h, retained)
	if err != nil {
		return nil, err
	}
	opt.Retain = slices.Clone(opt.Retain)
	plan := &GCPlan{Policy: opt, Cutoff: cutoff, History: stored, Delete: []string{}, Retained: []uint64{}, Expired: []uint64{}}
	del := map[string]bool{}
	for _, g := range h.Generations {
		if retained(g, parent) {
			plan.Retained = append(plan.Retained, g.Revision)
			continue
		}
		plan.Expired = append(plan.Expired, g.Revision)
		for _, p := range g.Paths {
			if !kept[p] {
				del[p] = true
			}
		}
	}
	for p := range del {
		plan.Delete = append(plan.Delete, p)
	}
	sort.Strings(plan.Delete)
	return plan, nil
}

// CollectGarbage executes plan on host (TSURI-008.6). It fails with
// conflict when the history, eligibility or exact deletion set differs
// from the plan, and removes the expired generations from the history
// only after every deletion succeeded.
func CollectGarbage(ctx context.Context, store state.DirStore, host Host, plan *GCPlan) error {
	if plan == nil {
		return fail(CodeConflict, errors.New("no garbage-collection plan"))
	}
	d, ok := host.(Deleter)
	if !ok {
		return fail(CodeDelete, errors.New("the host cannot delete files"))
	}
	unlock, err := store.Lock()
	if err != nil {
		return err
	}
	defer unlock()
	h, stored, err := store.ReconciledHistory()
	if err != nil {
		return err
	}
	if stored != plan.History {
		return fail(CodeConflict, errors.New("the history changed since the plan"))
	}
	if err := validateGCOptions(plan.Policy); err != nil {
		return fail(CodeConflict, fmt.Errorf("invalid plan policy: %w", err))
	}
	if !plan.Cutoff.Equal(plan.Policy.Now.Add(-plan.Policy.Retention)) {
		return fail(CodeConflict, errors.New("the plan cutoff differs from its policy"))
	}
	expected, err := computeGC(store, h, stored, plan.Policy)
	if err != nil {
		return err
	}
	if !slices.Equal(plan.Retained, expected.Retained) || !slices.Equal(plan.Expired, expected.Expired) || !slices.Equal(plan.Delete, expected.Delete) {
		return fail(CodeConflict, errors.New("the plan differs from eligible generations or deletion paths"))
	}
	for _, p := range expected.Delete {
		if err := d.Delete(ctx, p); err != nil {
			return fail(CodeDelete, fmt.Errorf("%s: %w", p, err))
		}
	}
	expired := map[uint64]bool{}
	for _, r := range expected.Expired {
		expired[r] = true
	}
	gens := h.Generations[:0]
	for _, g := range h.Generations {
		if !expired[g.Revision] {
			gens = append(gens, g)
		}
	}
	h.Generations = gens
	return store.SaveHistory(h)
}

// Delete implements Deleter. The head cannot be deleted this way.
func (h *LocalHost) Delete(_ context.Context, p string) error {
	if p == "head.json" {
		return errors.New("the head is removed only by SwapHead")
	}
	root, err := h.root(p, false)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	defer root.Close()
	if err := root.Remove(p); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return syncRootDir(root, filepath.Dir(p))
}
