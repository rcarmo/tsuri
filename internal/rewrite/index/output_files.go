package index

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
	"strings"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

type outputWriter struct {
	ctx         context.Context
	root        *os.Root
	fault       func(string) error
	directories map[string]bool
}

func (writer *outputWriter) event(name string) error {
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

func (writer *outputWriter) syncDirectory(name string) error {
	file, err := writer.root.Open(filepath.FromSlash(name))
	if err != nil {
		return err
	}
	return errors.Join(file.Sync(), file.Close())
}

func (writer *outputWriter) directory(name string) error {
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

func (writer *outputWriter) existing(name string, expected []byte, immutable bool) (bool, error) {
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

func (writer *outputWriter) removeTemp(name string) error {
	if err := writer.root.Remove(filepath.FromSlash(name)); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		return err
	}
	return writer.syncDirectory(path.Dir(name))
}

func (writer *outputWriter) temporary(name string, raw []byte, prefix string) (temporary string, err error) {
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

func (writer *outputWriter) immutable(file outputFile) (err error) {
	if err := writer.directory(path.Dir(file.path)); err != nil {
		return err
	}
	equal, err := writer.existing(file.path, file.bytes, true)
	if err != nil || equal {
		return err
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

func (writer *outputWriter) head(raw []byte) (err error) {
	equal, err := writer.existing("head.json", raw, false)
	if err != nil {
		return err
	}
	if equal {
		return writer.syncDirectory(".")
	}
	temporary, err := writer.temporary("head.json", raw, "head")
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
	if err := writer.root.Rename(filepath.FromSlash(temporary), "head.json"); err != nil {
		return err
	}
	temporary = ""
	eventErr := writer.event("head-renamed")
	syncErr := writer.syncDirectory(".")
	if err := errors.Join(eventErr, syncErr); err != nil {
		return err
	}
	return writer.event("head-directory-synced")
}

func (output *Output) write(ctx context.Context, destination string, fault func(string) error) (err error) {
	if err := ctx.Err(); err != nil {
		return err
	}
	if output == nil || len(output.head) == 0 || len(output.files) == 0 || destination == "" {
		return invalid(format.CodeInvalid, "uninitialised output or empty destination")
	}
	destination, err = filepath.Abs(destination)
	if err != nil {
		return err
	}
	if err := makeOutputDirectory(destination); err != nil {
		return err
	}
	if err := syncOutputDirectory(filepath.Dir(destination)); err != nil {
		return err
	}
	root, err := os.OpenRoot(destination)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, root.Close()) }()
	writer := outputWriter{ctx: ctx, root: root, fault: fault, directories: map[string]bool{".": true}}
	if err := writer.event("output-opened"); err != nil {
		return err
	}
	for _, file := range output.files {
		if err := ctx.Err(); err != nil {
			return err
		}
		if err := writer.immutable(file); err != nil {
			return fmt.Errorf("write %s: %w", file.path, err)
		}
		if strings.HasPrefix(file.path, "manifests/") {
			if err := writer.event("manifest-ready"); err != nil {
				return err
			}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	return writer.head(output.head)
}
