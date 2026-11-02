//go:build linux || darwin || freebsd || openbsd || netbsd || dragonfly

package state

import (
	"context"
	"errors"
	"os"
	"syscall"
	"time"
)

func directoryLock(ctx context.Context, f *os.File) (func(), error) {
	for {
		if e := ctx.Err(); e != nil {
			return nil, e
		}
		e := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB)
		if e == nil {
			return func() { _ = syscall.Flock(int(f.Fd()), syscall.LOCK_UN) }, nil
		}
		if errors.Is(e, syscall.EINTR) {
			continue
		}
		if !errors.Is(e, syscall.EWOULDBLOCK) && !errors.Is(e, syscall.EAGAIN) {
			return nil, corrupt(e)
		}
		timer := time.NewTimer(10 * time.Millisecond)
		select {
		case <-ctx.Done():
			if !timer.Stop() {
				select {
				case <-timer.C:
				default:
				}
			}
			return nil, ctx.Err()
		case <-timer.C:
		}
	}
}
