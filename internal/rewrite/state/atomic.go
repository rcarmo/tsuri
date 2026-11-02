package state

import (
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func (tx *Locked) syncDir(dir, eventPath string) error {
	f, e := tx.root.Open(dir)
	if e != nil {
		return corrupt(e)
	}
	e = f.Sync()
	closed := f.Close()
	if e != nil {
		return corrupt(e)
	}
	if closed != nil {
		return corrupt(closed)
	}
	return tx.store.event("directory-synced", eventPath)
}
func (tx *Locked) cleanup(name string) error {
	if e := tx.root.Remove(name); errors.Is(e, os.ErrNotExist) {
		return nil
	} else if e != nil {
		return corrupt(e)
	}
	return tx.syncDir(filepath.Dir(name), name)
}
func (tx *Locked) temporary(name string, data []byte) (result string, err error) {
	dir := filepath.Dir(name)
	var f *os.File
	var temp string
	for attempt := 0; attempt < 16; attempt++ {
		var random [16]byte
		if _, e := rand.Read(random[:]); e != nil {
			return "", corrupt(e)
		}
		temp = filepath.Join(dir, ".tsuri-"+hex.EncodeToString(random[:]))
		var e error
		f, e = tx.root.OpenFile(temp, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
		if errors.Is(e, os.ErrExist) {
			continue
		}
		if e != nil {
			return "", corrupt(e)
		}
		break
	}
	if f == nil {
		return "", fail(CodeCorruptState, "cannot allocate temporary state file")
	}
	success := false
	defer func() {
		_ = f.Close()
		if !success {
			err = errors.Join(err, tx.cleanup(temp))
		}
	}()
	n, e := f.Write(data)
	if e == nil && n != len(data) {
		e = io.ErrShortWrite
	}
	if e != nil {
		return "", corrupt(e)
	}
	if e = tx.store.event("written", name); e != nil {
		return "", e
	}
	if e = f.Sync(); e != nil {
		return "", corrupt(e)
	}
	if e = f.Close(); e != nil {
		return "", corrupt(e)
	}
	if e = tx.store.event("file-synced", name); e != nil {
		return "", e
	}
	success = true
	return temp, nil
}
func (tx *Locked) replace(name string, data []byte) (err error) {
	if e := tx.check(); e != nil {
		return e
	}
	temp, e := tx.temporary(name, data)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, tx.cleanup(temp)) }()
	if e = tx.check(); e != nil {
		return e
	}
	if e = tx.root.Rename(temp, name); e != nil {
		return corrupt(e)
	}
	if e = tx.store.event("renamed", name); e != nil {
		return e
	}
	return tx.syncDir(filepath.Dir(name), name)
}
func (tx *Locked) remove(name string) error {
	info, e := tx.root.Lstat(name)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return corrupt(e)
	}
	if !info.Mode().IsRegular() {
		return fail(CodeCorruptState, "refuse non-regular state removal: %s", name)
	}
	if e = tx.check(); e != nil {
		return e
	}
	if e = tx.root.Remove(name); e != nil {
		return corrupt(e)
	}
	if e = tx.store.event("removed", name); e != nil {
		return e
	}
	return tx.syncDir(filepath.Dir(name), name)
}
func (tx *Locked) promote() error {
	if e := tx.check(); e != nil {
		return e
	}
	if e := tx.root.Rename("candidate.json", "root.json"); e != nil {
		return corrupt(e)
	}
	if e := tx.store.event("renamed", "root.json"); e != nil {
		return e
	}
	return tx.syncDir(".", "root.json")
}
func (tx *Locked) writeObject(name string, data []byte, d format.Descriptor) (err error) {
	temp, e := tx.temporary(name, data)
	if e != nil {
		return e
	}
	defer func() { err = errors.Join(err, tx.cleanup(temp)) }()
	if e = tx.check(); e != nil {
		return e
	}
	if e = tx.root.Link(temp, name); errors.Is(e, os.ErrExist) {
		existing, e := readObject(tx.ctx, tx.root, d)
		if e != nil {
			return e
		}
		if !bytes.Equal(existing, data) {
			return fail(CodeCorruptState, "conflicting existing object")
		}
		return tx.syncDir(filepath.Dir(name), name)
	} else if e != nil {
		return corrupt(e)
	}
	tx.noteObjectWrite(d)
	if e = tx.store.event("linked", name); e != nil {
		return e
	}
	if e = tx.syncDir(filepath.Dir(name), name); e != nil {
		return e
	}
	return tx.remove(temp)
}
