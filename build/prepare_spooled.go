package build

import (
	"context"
	"errors"

	"gitea.local/rcarmo/tsuri/state"
)

// PrepareSpooled prepares an initial candidate from a sealed change spool.
func PrepareSpooled(ctx context.Context, store *state.Store, spool *ChangeSpool, options Options) (*Plan, error) {
	return nil, errors.New("spooled preparation is not implemented")
}
