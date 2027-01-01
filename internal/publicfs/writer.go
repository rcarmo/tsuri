package publicfs

import (
	"bytes"
	"context"
	"crypto/rand"
	"errors"
	"fmt"
	"io"
	"os"
	"path"
	"path/filepath"
	"slices"
	"sync"

	"github.com/rcarmo/tsuri/format"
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

func (writer *Writer) createTemp(name string) (string, *os.File, error) {
	if err := writer.ctx.Err(); err != nil {
		return "", nil, err
	}
	var err error
	for range 16 {
		tmp := path.Join(path.Dir(name), ".tsuri-output-"+rand.Text()+".tmp")
		var file *os.File
		file, err = writer.root.OpenFile(filepath.FromSlash(tmp), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0644)
		if err == nil {
			return tmp, file, nil
		}
		if !errors.Is(err, os.ErrExist) {
			break
		}
	}
	return "", nil, err
}

func (writer *Writer) writeTemp(file *os.File, raw []byte, prefix string) error {
	if err := writer.event(prefix + "-created"); err != nil {
		return err
	}
	written, err := file.Write(raw)
	if err != nil {
		return err
	}
	if written != len(raw) {
		return io.ErrShortWrite
	}
	return writer.event(prefix + "-written")
}

func (writer *Writer) temporary(name string, raw []byte, prefix string) (temporary string, err error) {
	temporary, file, err := writer.createTemp(name)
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
	if err = writer.writeTemp(file, raw, prefix); err != nil {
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

	// CheckExistingBytes verifies existing contents instead of just the file size.
	CheckExistingBytes bool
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

const maxSyncGroup = 64

type stagedFile struct {
	batch BatchFile
	file  *os.File
	tmp   string
	dir   string
	err   error
}

func (writer *Writer) batchExisting(f BatchFile) (bool, error) {
	if f.CheckExistingBytes {
		return writer.existing(f.Path, f.Bytes, true)
	}
	info, err := writer.root.Lstat(filepath.FromSlash(f.Path))
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, invalid(format.CodeInvalid, "output file is a symlink or non-regular file")
	}
	if info.Size() != int64(len(f.Bytes)) {
		return false, invalid(format.CodeDigest, "existing immutable output file size differs")
	}
	return true, nil
}

func (writer *Writer) linkGroup(staged []stagedFile, dirs map[string]struct{}) (written int, bytesWritten int64, err error) {
	// Overlap file syncs while keeping links and fault events in input order.
	var group sync.WaitGroup
	for i := range staged {
		s := &staged[i]
		group.Go(func() { s.err = s.file.Sync() })
	}
	group.Wait()
	for i := range staged {
		s := &staged[i]
		if s.err != nil {
			return written, bytesWritten, s.err
		}
		if err := s.file.Close(); err != nil {
			s.file = nil
			return written, bytesWritten, err
		}
		s.file = nil
		if err := writer.event("immutable-synced"); err != nil {
			return written, bytesWritten, err
		}
		if err := writer.event("immutable-closed"); err != nil {
			return written, bytesWritten, err
		}
		if err := writer.ctx.Err(); err != nil {
			return written, bytesWritten, err
		}
		if err := writer.root.Link(filepath.FromSlash(s.tmp), filepath.FromSlash(s.batch.Path)); err == nil {
			written++
			bytesWritten += int64(len(s.batch.Bytes))
			dirs[s.dir] = struct{}{}
		} else if !errors.Is(err, os.ErrExist) {
			return written, bytesWritten, err
		} else if exists, err := writer.batchExisting(s.batch); err != nil {
			return written, bytesWritten, fmt.Errorf("check existing %s: %w", s.batch.Path, err)
		} else if !exists {
			return written, bytesWritten, invalid(format.CodeInvalid, "existing output file disappeared")
		}
		if err := writer.root.Remove(filepath.FromSlash(s.tmp)); err != nil {
			return written, bytesWritten, err
		}
		s.tmp = ""
		if err := writer.event("immutable-linked"); err != nil {
			return written, bytesWritten, err
		}
	}
	return written, bytesWritten, nil
}

// PutBatch writes missing immutable files without rewriting existing files.
// It syncs each directory containing a new link once at the end of the batch.
func (writer *Writer) PutBatch(files []BatchFile) (written int, bytesWritten int64, err error) {
	if err := writer.ctx.Err(); err != nil {
		return 0, 0, err
	}
	for _, f := range files {
		if !allowed(f.Path, false) || len(f.Bytes) == 0 {
			return 0, 0, invalid(format.CodeInvalid, "unsafe or empty public file")
		}
	}

	dirs := map[string]struct{}{}
	staged := make([]stagedFile, 0, min(len(files), maxSyncGroup))
	defer func() {
		for _, s := range staged {
			if s.file != nil {
				err = errors.Join(err, s.file.Close())
			}
			if s.tmp != "" {
				err = errors.Join(err, writer.removeTemp(s.tmp))
			}
		}
		if err != nil {
			// A retry on this writer must seal any links left by a partial batch.
			for dir := range dirs {
				delete(writer.directories, dir)
			}
		}
	}()
	flush := func() error {
		n, size, err := writer.linkGroup(staged, dirs)
		written += n
		bytesWritten += size
		if err == nil {
			staged = staged[:0]
		}
		return err
	}
	for _, f := range files {
		if err := writer.ctx.Err(); err != nil {
			return written, bytesWritten, err
		}
		dir := path.Dir(f.Path)
		if err := writer.directory(dir); err != nil {
			return written, bytesWritten, err
		}
		if exists, err := writer.batchExisting(f); err != nil {
			return written, bytesWritten, fmt.Errorf("check existing %s: %w", f.Path, err)
		} else if exists {
			continue
		}
		tmp, file, err := writer.createTemp(f.Path)
		if err != nil {
			return written, bytesWritten, err
		}
		staged = append(staged, stagedFile{batch: f, file: file, tmp: tmp, dir: dir})
		if err := writer.writeTemp(file, f.Bytes, "immutable"); err != nil {
			return written, bytesWritten, err
		}
		if len(staged) == maxSyncGroup {
			if err := flush(); err != nil {
				return written, bytesWritten, err
			}
		}
	}
	if len(staged) > 0 {
		if err := flush(); err != nil {
			return written, bytesWritten, err
		}
	}
	ordered := make([]string, 0, len(dirs))
	for dir := range dirs {
		ordered = append(ordered, dir)
	}
	slices.Sort(ordered)
	for _, dir := range ordered {
		if err := writer.syncDirectory(dir); err != nil {
			return written, bytesWritten, err
		}
	}
	if len(ordered) > 0 {
		if err := writer.event("immutable-directory-synced"); err != nil {
			return written, bytesWritten, err
		}
	}
	return written, bytesWritten, nil
}
