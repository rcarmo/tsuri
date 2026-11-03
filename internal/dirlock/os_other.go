//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package dirlock

import (
	"context"
	"errors"
	"os"
)

func OS(context.Context, *os.File) (func(), error) {
	return nil, errors.New("exclusive directory locking is unavailable on this platform")
}
