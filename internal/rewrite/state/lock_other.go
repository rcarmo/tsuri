//go:build !linux && !darwin && !freebsd && !openbsd && !netbsd && !dragonfly

package state

import (
	"context"
	"os"
)

func directoryLock(context.Context, *os.File) (func(), error) {
	return nil, fail(CodeInvalidPlan, "exclusive directory locking is unavailable on this platform")
}
