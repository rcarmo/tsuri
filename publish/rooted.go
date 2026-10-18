package publish

import (
	"crypto/rand"
	"errors"
	"fmt"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/internal/dirlock"
	"gitea.local/rcarmo/tsuri/search"
)

func syncRootDir(root *os.Root, name string) error {
	f, err := root.Open(name)
	if err != nil {
		return err
	}
	defer f.Close()
	return dirlock.SyncDirFile(f)
}

// mkdirRoot syncs each new directory entry without reopening unrestricted paths.
func mkdirRoot(root *os.Root, name string) error {
	info, err := root.Stat(name)
	if err == nil {
		if !info.IsDir() {
			return fmt.Errorf("publish: %s is not a directory", name)
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(name)
	if parent == name {
		return err
	}
	if err := mkdirRoot(root, parent); err != nil {
		return err
	}
	if err := root.Mkdir(name, 0755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	info, err = root.Stat(name)
	if err != nil {
		return err
	}
	if !info.IsDir() {
		return fmt.Errorf("publish: %s is not a directory", name)
	}
	return syncRootDir(root, parent)
}

func writeRootAtomic(root *os.Root, name string, body []byte) error {
	dir := filepath.Dir(name)
	if err := mkdirRoot(root, dir); err != nil {
		return err
	}
	tmp := filepath.Join(dir, ".tsuri-"+rand.Text()+".tmp")
	f, err := root.OpenFile(tmp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	defer root.Remove(tmp)
	if _, err = f.Write(body); err != nil {
		f.Close()
		return err
	}
	if err = f.Chmod(0644); err != nil {
		f.Close()
		return err
	}
	if err = f.Sync(); err != nil {
		f.Close()
		return err
	}
	if err = f.Close(); err != nil {
		return err
	}
	if err = root.Rename(tmp, name); err != nil {
		return err
	}
	return syncRootDir(root, dir)
}

func readRootLimited(root *os.Root, name string, limit int64) ([]byte, error) {
	f, err := root.Open(name)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return search.ReadLimited(f, limit)
}
