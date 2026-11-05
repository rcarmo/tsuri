package state

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/format"
)

// PlanInputLimit bounds one durable private input snapshot.
const PlanInputLimit int64 = 16 << 30

const planInputDir = "plan-inputs"

func planInputDirectory(root *os.Root, create bool) error {
	info, err := root.Lstat(planInputDir)
	if errors.Is(err, os.ErrNotExist) && create {
		if err = root.Mkdir(planInputDir, 0700); err != nil && !errors.Is(err, os.ErrExist) {
			return corrupt(err)
		}
		info, err = root.Lstat(planInputDir)
	}
	if err != nil {
		return corrupt(err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fail(CodeCorruptState, "plan input directory is not private")
	}
	return nil
}

func openPlanInput(ctx context.Context, root *os.Root, digest format.Digest, size int64) (*os.File, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if !digest.Valid() || size < 0 || size > PlanInputLimit {
		return nil, fail(CodeInvalidPlan, "invalid plan input identity")
	}
	if err := planInputDirectory(root, false); err != nil {
		return nil, err
	}
	name := filepath.Join(planInputDir, string(digest))
	info, err := root.Lstat(name)
	if err != nil {
		return nil, corrupt(err)
	}
	if !info.Mode().IsRegular() || info.Size() != size {
		return nil, fail(CodeCorruptState, "plan input is not a regular file of the expected size")
	}
	f, err := root.Open(name)
	if err != nil {
		return nil, corrupt(err)
	}
	ok := false
	defer func() {
		if !ok {
			_ = f.Close()
		}
	}()
	opened, err := f.Stat()
	if err != nil || !opened.Mode().IsRegular() || !os.SameFile(info, opened) || opened.Size() != size {
		return nil, fail(CodeCorruptState, "plan input changed while opening")
	}
	hash := sha256.New()
	buf := make([]byte, 64<<10)
	remaining := size
	for remaining > 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		chunk := int64(len(buf))
		if chunk > remaining {
			chunk = remaining
		}
		n, err := io.ReadFull(f, buf[:chunk])
		if err != nil {
			return nil, corrupt(err)
		}
		_, _ = hash.Write(buf[:n])
		remaining -= int64(n)
	}
	if format.Digest(hex.EncodeToString(hash.Sum(nil))) != digest {
		return nil, fail(CodeCorruptState, "plan input digest differs")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if _, err := f.Seek(0, io.SeekStart); err != nil {
		return nil, corrupt(err)
	}
	ok = true
	return f, nil
}

// OpenPlanInput validates the complete snapshot before returning a read-only file.
func (s *Store) OpenPlanInput(ctx context.Context, digest format.Digest, size int64) (*os.File, error) {
	if s == nil {
		return nil, fail(CodeInvalidPlan, "missing store")
	}
	root, err := os.OpenRoot(s.dir)
	if err != nil {
		return nil, corrupt(err)
	}
	defer root.Close()
	return openPlanInput(ctx, root, digest, size)
}

// PutPlanInput installs a content-addressed snapshot without changing plan.json.
func (tx *Locked) PutPlanInput(source io.Reader) (digest format.Digest, size int64, resultErr error) {
	if err := tx.check(); err != nil {
		return "", 0, err
	}
	if source == nil {
		return "", 0, fail(CodeInvalidPlan, "missing plan input")
	}
	if err := tx.CheckReady(); err != nil {
		return "", 0, err
	}
	if err := planInputDirectory(tx.root, true); err != nil {
		return "", 0, err
	}
	if err := tx.syncDir(".", planInputDir); err != nil {
		return "", 0, err
	}
	var temp string
	var f *os.File
	for attempt := 0; attempt < 16; attempt++ {
		var random [16]byte
		if _, err := rand.Read(random[:]); err != nil {
			return "", 0, corrupt(err)
		}
		temp = filepath.Join(planInputDir, ".tsuri-"+hex.EncodeToString(random[:]))
		var err error
		f, err = tx.root.OpenFile(temp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if errors.Is(err, os.ErrExist) {
			continue
		}
		if err != nil {
			return "", 0, corrupt(err)
		}
		break
	}
	if f == nil {
		return "", 0, fail(CodeCorruptState, "cannot allocate plan input temporary file")
	}
	defer func() {
		_ = f.Close()
		resultErr = errors.Join(resultErr, tx.cleanup(temp))
	}()
	hash := sha256.New()
	buf := make([]byte, 64<<10)
	for {
		if err := tx.check(); err != nil {
			return "", 0, err
		}
		n, err := source.Read(buf)
		if n < 0 || n > len(buf) {
			return "", 0, fail(CodeInvalidPlan, "invalid plan input reader")
		}
		if n > 0 {
			if size > PlanInputLimit-int64(n) {
				return "", 0, fail(CodeInvalidPlan, "plan input exceeds size limit")
			}
			written, e := f.Write(buf[:n])
			if e != nil {
				return "", 0, corrupt(e)
			}
			if written != n {
				return "", 0, corrupt(io.ErrShortWrite)
			}
			_, _ = hash.Write(buf[:n])
			size += int64(n)
		}
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			return "", 0, err
		}
		if n == 0 {
			return "", 0, io.ErrNoProgress
		}
	}
	digest = format.Digest(hex.EncodeToString(hash.Sum(nil)))
	name := filepath.Join(planInputDir, string(digest))
	if err := tx.store.event("written", name); err != nil {
		return "", 0, err
	}
	if err := f.Sync(); err != nil {
		return "", 0, corrupt(err)
	}
	if err := f.Close(); err != nil {
		return "", 0, corrupt(err)
	}
	if err := tx.store.event("file-synced", name); err != nil {
		return "", 0, err
	}
	if err := tx.check(); err != nil {
		return "", 0, err
	}
	if err := tx.root.Link(temp, name); errors.Is(err, os.ErrExist) {
		existing, e := openPlanInput(tx.ctx, tx.root, digest, size)
		if e != nil {
			return "", 0, e
		}
		if e = existing.Close(); e != nil {
			return "", 0, corrupt(e)
		}
	} else if err != nil {
		return "", 0, corrupt(err)
	} else if err = tx.store.event("linked", name); err != nil {
		return "", 0, err
	}
	if err := tx.syncDir(planInputDir, name); err != nil {
		return "", 0, err
	}
	return digest, size, nil
}
