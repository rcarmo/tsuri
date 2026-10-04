// Package dirlock serialises work on a directory within a process and,
// where the platform supports it, across processes, and makes directory
// entries durable.
package dirlock

import (
	"os"
	"path/filepath"
	"sync"
)

var locks sync.Map // resolved directory → *sync.Mutex

// Lock creates dir if needed and holds an exclusive lock on it until the
// returned function is called.
func Lock(dir string) (func(), error) {
	if err := MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if abs, err = filepath.EvalSymlinks(abs); err != nil {
		return nil, err
	}
	v, _ := locks.LoadOrStore(abs, &sync.Mutex{})
	mu := v.(*sync.Mutex)
	mu.Lock()
	unlock, err := lockOS(abs)
	if err != nil {
		mu.Unlock()
		return nil, err
	}
	return func() { unlock(); mu.Unlock() }, nil
}

// MkdirAll creates dir and any missing parents, syncing each parent after
// creating a child so the new path survives a crash.
func MkdirAll(dir string, perm os.FileMode) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	var missing []string
	for cur := abs; ; {
		if _, err := os.Stat(cur); err == nil {
			break
		} else if !os.IsNotExist(err) {
			return err
		}
		missing = append(missing, cur)
		parent := filepath.Dir(cur)
		if parent == cur {
			break
		}
		cur = parent
	}
	for i := len(missing) - 1; i >= 0; i-- {
		if err := os.Mkdir(missing[i], perm); err != nil && !os.IsExist(err) {
			return err
		}
		if err := SyncDir(filepath.Dir(missing[i])); err != nil {
			return err
		}
	}
	return nil
}
