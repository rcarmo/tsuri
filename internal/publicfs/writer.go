package publicfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"path"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/format"
)

type outputFile struct {
	path  string
	bytes []byte
}

type Writer struct {
	name        string
	ctx         context.Context
	root        *os.Root
	fault       func(string) error
	directories map[string]bool
}

func (writer *Writer) event(name string) error {
	if writer.fault != nil {
		return writer.fault(name)
	}
	return nil
}

func syncOutputDirectory(name string) error {
	file, err := os.Open(name)
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func makeOutputDirectory(name string) error {
	info, err := os.Lstat(name)
	if err == nil {
		if !info.IsDir() {
			return invalid(format.CodeInvalid, "output path is not a directory")
		}
		return nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return err
	}
	parent := filepath.Dir(name)
	if err := makeOutputDirectory(parent); err != nil {
		return err
	}
	if err := os.Mkdir(name, 0755); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		info, err := os.Lstat(name)
		if err != nil {
			return err
		}
		if !info.IsDir() {
			return invalid(format.CodeInvalid, "output path is not a directory")
		}
	}
	return syncOutputDirectory(parent)
}

func (writer *Writer) syncDirectory(name string) error {
	file, err := writer.root.Open(filepath.FromSlash(name))
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func (writer *Writer) directory(name string) error {
	if writer.directories[name] {
		return nil
	}
	if err := writer.ctx.Err(); err != nil {
		return err
	}
	parent := path.Dir(name)
	if err := writer.directory(parent); err != nil {
		return err
	}
	info, err := writer.root.Lstat(filepath.FromSlash(name))
	if errors.Is(err, os.ErrNotExist) {
		if err = writer.root.Mkdir(filepath.FromSlash(name), 0755); err != nil {
			return err
		}
		if err = writer.event("directory-created"); err != nil {
			return err
		}
	} else if err != nil {
		return err
	} else if !info.IsDir() {
		return invalid(format.CodeInvalid, "output directory is a symlink or non-directory")
	}
	// Seal existing entries too: a preceding interrupted call may have created
	// the directory without reaching its parent sync.
	if err := writer.syncDirectory(parent); err != nil {
		return err
	}
	if err := writer.syncDirectory(name); err != nil {
		return err
	}
	if err := writer.event("directory-ready"); err != nil {
		return err
	}
	writer.directories[name] = true
	return nil
}

func (writer *Writer) existing(name string, expected []byte, immutable bool) (bool, error) {
	if err := writer.ctx.Err(); err != nil {
		return false, err
	}
	info, err := writer.root.Lstat(filepath.FromSlash(name))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, invalid(format.CodeInvalid, "output file is a symlink or non-regular file")
	}
	file, err := writer.root.Open(filepath.FromSlash(name))
	if err != nil {
		return false, err
	}
	raw, readErr := io.ReadAll(io.LimitReader(file, int64(len(expected))+1))
	if err := errors.Join(readErr, file.Close()); err != nil {
		return false, err
	}
	equal := bytes.Equal(raw, expected)
	if immutable && !equal {
		return false, invalid(format.CodeDigest, "existing immutable output file differs")
	}
	return equal, nil
}

func (writer *Writer) removeTemp(name string) error {
	if err := writer.root.Remove(filepath.FromSlash(name)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return writer.syncDirectory(path.Dir(name))
}

func (writer *Writer) temporary(name string, raw []byte, prefix string) (temporary string, err error) {
	if err := writer.ctx.Err(); err != nil {
		return "", err
	}
	var file *os.File
	for range 16 {
		temporary = path.Join(path.Dir(name), ".tsuri-output-"+rand.Text()+".tmp")
		file, err = writer.root.OpenFile(filepath.FromSlash(temporary), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err == nil {
			break
		}
		if !errors.Is(err, os.ErrExist) {
			return "", err
		}
	}
	if err != nil {
		return "", err
	}
	closed := false
	defer func() {
		if err == nil {
			return
		}
		if !closed {
			err = errors.Join(err, file.Close())
		}
		err = errors.Join(err, writer.removeTemp(temporary))
		temporary = ""
	}()
	if err = writer.event(prefix + "-created"); err != nil {
		return temporary, err
	}
	written, writeErr := file.Write(raw)
	if writeErr == nil && written != len(raw) {
		writeErr = io.ErrShortWrite
	}
	if writeErr != nil {
		return temporary, writeErr
	}
	if err = writer.event(prefix + "-written"); err != nil {
		return temporary, err
	}
	if err = file.Sync(); err != nil {
		return temporary, err
	}
	if err = writer.event(prefix + "-synced"); err != nil {
		return temporary, err
	}
	err = file.Close()
	closed = true
	if err != nil {
		return temporary, err
	}
	if err = writer.event(prefix + "-closed"); err != nil {
		return temporary, err
	}
	return temporary, nil
}

func (writer *Writer) immutable(file outputFile) (err error) {
	if err := writer.directory(path.Dir(file.path)); err != nil {
		return err
	}
	equal, err := writer.existing(file.path, file.bytes, true)
	if err != nil {
		return err
	}
	if equal {
		return writer.syncDirectory(path.Dir(file.path))
	}
	temporary, err := writer.temporary(file.path, file.bytes, "immutable")
	if err != nil {
		return err
	}
	defer func() {
		if temporary != "" {
			err = errors.Join(err, writer.removeTemp(temporary))
		}
	}()
	if err := writer.ctx.Err(); err != nil {
		return err
	}
	if err := writer.root.Link(filepath.FromSlash(temporary), filepath.FromSlash(file.path)); err != nil {
		if !errors.Is(err, os.ErrExist) {
			return err
		}
		equal, err := writer.existing(file.path, file.bytes, true)
		if err == nil && !equal {
			return invalid(format.CodeInvalid, "existing output file disappeared")
		}
		return err
	}
	if err := writer.event("immutable-linked"); err != nil {
		return err
	}
	if err := writer.root.Remove(filepath.FromSlash(temporary)); err != nil {
		return err
	}
	temporary = ""
	if err := writer.syncDirectory(path.Dir(file.path)); err != nil {
		return err
	}
	return writer.event("immutable-directory-synced")
}

// BatchFile is one immutable public file to stage and link into the index directory.
type BatchFile struct {
	Path  string
	Bytes []byte
}

// HasObject reports whether path exists as a regular file of exact byte size.
func (writer *Writer) HasObject(name string, size uint32) bool {
	if !allowed(name, false) || size == 0 {
		return false
	}
	info, err := writer.root.Lstat(filepath.FromSlash(name))
	if err != nil {
		return false
	}
	return info.Mode().IsRegular() && info.Size() == int64(size)
}

// PutBatch writes missing immutable files, preserves existing regular files of
// matching size without rewriting or touching mtimes, and syncs each touched
// directory once at the end of the batch.
func (writer *Writer) PutBatch(files []BatchFile) (written int, bytesWritten int64, err error) {
	if err := writer.ctx.Err(); err != nil {
		return 0, 0, err
	}
	dirs := map[string]bool{}
	for _, f := range files {
		if err := writer.ctx.Err(); err != nil {
			return written, bytesWritten, err
		}
		if !allowed(f.Path, false) || len(f.Bytes) == 0 {
			return written, bytesWritten, invalid(format.CodeInvalid, "unsafe or empty public file")
		}
		dir := path.Dir(f.Path)
		if err := writer.directory(dir); err != nil {
			return written, bytesWritten, err
		}
		info, lerr := writer.root.Lstat(filepath.FromSlash(f.Path))
		if lerr == nil {
			if !info.Mode().IsRegular() {
				return written, bytesWritten, invalid(format.CodeInvalid, "output file is a symlink or non-regular file")
			}
			if info.Size() == int64(len(f.Bytes)) {
				continue
			}
			return written, bytesWritten, invalid(format.CodeDigest, "existing immutable output file size differs")
		} else if !errors.Is(lerr, os.ErrNotExist) {
			return written, bytesWritten, lerr
		}
		tmp, terr := writer.temporary(f.Path, f.Bytes, "immutable")
		if terr != nil {
			return written, bytesWritten, terr
		}
		if lerr := writer.root.Link(filepath.FromSlash(tmp), filepath.FromSlash(f.Path)); lerr != nil {
			_ = writer.root.Remove(filepath.FromSlash(tmp))
			if !errors.Is(lerr, os.ErrExist) {
				return written, bytesWritten, lerr
			}
		} else {
			_ = writer.root.Remove(filepath.FromSlash(tmp))
			written++
			bytesWritten += int64(len(f.Bytes))
			dirs[dir] = true
		}
		if err := writer.event("immutable-linked"); err != nil {
			return written, bytesWritten, err
		}
	}
	for dir := range dirs {
		if err := writer.syncDirectory(dir); err != nil {
			return written, bytesWritten, err
		}
	}
	if len(dirs) > 0 {
		if err := writer.event("immutable-directory-synced"); err != nil {
			return written, bytesWritten, err
		}
	}
	return written, bytesWritten, nil
}
