package state

import (
	"bytes"
	"context"
	"errors"
	"os"
)

// PlanLimit bounds the opaque preparation handoff. The build package owns its
// schema and snapshot binding; the store owns bounded capability-safe I/O.
const PlanLimit = 256 << 20

func (s *Store) ReadPlan(ctx context.Context) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(s.dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, corrupt(err)
	}
	defer root.Close()
	return readBounded(ctx, root, "plan.json", PlanLimit)
}

// WritePlan atomically replaces the handoff under this live store lock.
func (tx *Locked) WritePlan(data []byte) error {
	if err := tx.CheckReady(); err != nil {
		return err
	}
	if len(data) == 0 || len(data) > PlanLimit {
		return fail(CodeInvalidPlan, "invalid preparation handoff size")
	}
	return tx.replace("plan.json", data)
}

// RemovePlanIf consumes only the exact handoff the caller read. A preparation
// completed after the caller released its prior lock must not be deleted.
func (tx *Locked) RemovePlanIf(expected []byte) error {
	if err := tx.check(); err != nil {
		return err
	}
	if len(expected) == 0 {
		return nil
	}
	data, err := readBounded(tx.ctx, tx.root, "plan.json", PlanLimit)
	if err != nil {
		return err
	}
	if !bytes.Equal(data, expected) {
		return nil
	}
	return tx.remove("plan.json")
}
