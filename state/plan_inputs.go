package state

import (
	"context"
	"errors"
	"io"
	"os"

	"gitea.local/rcarmo/tsuri/format"
)

const PlanInputLimit int64 = 16 << 30

func (tx *Locked) PutPlanInput(source io.Reader) (format.Digest, int64, error) {
	return "", 0, errors.New("plan input storage is not implemented")
}

func (s *Store) OpenPlanInput(ctx context.Context, digest format.Digest, size int64) (*os.File, error) {
	return nil, errors.New("plan input storage is not implemented")
}
