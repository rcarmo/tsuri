package publish

import (
	"context"
	"errors"
	"time"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

// CodeInvalidRetention reports a retention window that does not exceed the
// client snapshot lifetime plus cache grace (TSURI-008.5).
const CodeInvalidRetention format.Code = "invalid_retention"

// Deleter is a host that can delete public files. Deleting a missing file
// succeeds.
type Deleter interface {
	Delete(ctx context.Context, path string) error
}

// GCOptions configures PlanGC (TSURI-008.5).
type GCOptions struct {
	Now              time.Time
	Retention        time.Duration
	SnapshotLifetime time.Duration
	CacheGrace       time.Duration
	// Retain lists manifests to keep regardless of age.
	Retain []format.FileRef
}

// GCPlan is a private garbage-collection plan.
type GCPlan struct {
	// History is the SHA-256 of the history the plan was computed from.
	History string `json:"history"`
	// Delete lists the paths to delete, sorted.
	Delete []string `json:"delete"`
	// Retained and Expired list generations by revision.
	Retained []uint64 `json:"retained"`
	Expired  []uint64 `json:"expired"`
}

// PlanGC computes a garbage-collection plan from the private history. It
// performs no remote I/O and changes nothing.
func PlanGC(store state.DirStore, opt GCOptions) (*GCPlan, error) {
	return nil, errors.New("not implemented")
}

// CollectGarbage executes plan on host.
func CollectGarbage(ctx context.Context, store state.DirStore, host Host, plan *GCPlan) error {
	return errors.New("not implemented")
}

// Delete implements Deleter.
func (h *LocalHost) Delete(_ context.Context, p string) error {
	return errors.New("not implemented")
}
