//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package state

import (
	"context"
	"errors"
	"os"

	"gitea.local/rcarmo/tsuri/internal/rewrite/dirlock"
)

func directoryLock(ctx context.Context, file *os.File) (func(), error) {
	unlock, err := dirlock.OS(ctx, file)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return nil, corrupt(err)
	}
	return unlock, err
}
