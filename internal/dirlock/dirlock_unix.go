//go:build unix

package dirlock

import (
	"os"
	"syscall"
)

func lockOS(dir string) (func(), error) {
	f, err := os.Open(dir)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		f.Close()
		return nil, err
	}
	return func() {
		syscall.Flock(int(f.Fd()), syscall.LOCK_UN)
		f.Close()
	}, nil
}

// SyncDir makes renames, creations and removals in dir durable.
func SyncDir(dir string) error {
	f, err := os.Open(dir)
	if err != nil {
		return err
	}
	defer f.Close()
	return SyncDirFile(f)
}

// SyncDirFile syncs an already opened directory without resolving its path again.
func SyncDirFile(f *os.File) error { return f.Sync() }
