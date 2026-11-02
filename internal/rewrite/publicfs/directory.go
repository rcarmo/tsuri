// Package publicfs provides rooted, durable public-file operations.
package publicfs

import (
	"bytes"
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/internal/rewrite/dirlock"
	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

func invalid(code format.Code, message string) error {
	return &format.Error{Code: code, Message: message}
}
func Open(ctx context.Context, name string, fault func(string) error) (*Writer, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if name == "" {
		return nil, invalid(format.CodeInvalid, "empty public directory")
	}
	absolute, err := filepath.Abs(name)
	if err != nil {
		return nil, err
	}
	if err = makeOutputDirectory(absolute); err != nil {
		return nil, err
	}
	if err = syncOutputDirectory(filepath.Dir(absolute)); err != nil {
		return nil, err
	}
	absolute, err = filepath.EvalSymlinks(absolute)
	if err != nil {
		return nil, err
	}
	root, err := os.OpenRoot(absolute)
	if err != nil {
		return nil, err
	}
	writer := &Writer{ctx: ctx, root: root, name: absolute, fault: fault, directories: map[string]bool{".": true}}
	if err = writer.event("output-opened"); err != nil {
		_ = root.Close()
		return nil, err
	}
	return writer, nil
}
func (w *Writer) Close() error { return w.root.Close() }

// For creates operation-local context and directory caches over the same root.
func (w *Writer) For(ctx context.Context) *Writer {
	return &Writer{ctx: ctx, root: w.root, name: w.name, fault: w.fault, directories: map[string]bool{".": true}}
}
func (w *Writer) Event(name string) error { return w.event(name) }
func (w *Writer) Lock(ctx context.Context) (func(), error) {
	release, err := dirlock.Process(ctx, w.name)
	if err != nil {
		return nil, err
	}
	file, err := w.root.Open(".")
	if err != nil {
		release()
		return nil, err
	}
	unlock, err := dirlock.OS(ctx, file)
	if err != nil {
		_ = file.Close()
		release()
		return nil, err
	}
	return func() { unlock(); _ = file.Close(); release() }, nil
}

func allowed(name string, head bool) bool {
	if !fs.ValidPath(name) || !utf8.ValidString(name) || strings.ContainsAny(name, "\\\x00") {
		return false
	}
	if head && name == "head.json" {
		return true
	}
	parts := strings.Split(name, "/")
	if len(parts) < 2 {
		return false
	}
	if parts[0] == "client" {
		return true
	}
	if len(parts) != 2 || (parts[0] != "objects" && parts[0] != "manifests") {
		return false
	}
	digest := strings.TrimSuffix(parts[1], ".cbor.gz")
	return parts[1] == digest+".cbor.gz" && format.Digest(digest).Valid()
}
func (w *Writer) Read(name string, limit uint32) ([]byte, error) {
	if err := w.ctx.Err(); err != nil {
		return nil, err
	}
	if !allowed(name, true) || limit == 0 {
		return nil, invalid(format.CodeInvalid, "unsafe public read or zero limit")
	}
	info, err := w.root.Lstat(name)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, invalid(format.CodeSize, "public file is non-regular or exceeds read limit")
	}
	file, err := w.root.Open(name)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err = file.Stat()
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > int64(limit) {
		return nil, invalid(format.CodeSize, "public file changed type or exceeds read limit")
	}
	raw, err := io.ReadAll(io.LimitReader(file, int64(limit)+1))
	if err != nil {
		return nil, err
	}
	if uint64(len(raw)) > uint64(limit) {
		return nil, invalid(format.CodeSize, "public bytes exceed read limit")
	}
	if err = w.ctx.Err(); err != nil {
		return nil, err
	}
	return raw, nil
}
func (w *Writer) Put(name string, raw []byte) error {
	if !allowed(name, false) || len(raw) == 0 {
		return invalid(format.CodeInvalid, "unsafe or empty public file")
	}
	return w.immutable(outputFile{path: name, bytes: raw})
}

// ReplaceHead reports whether rename/unlink occurred, including a mutation
// followed by a failed durability step. The caller owns the conditional lock.
func (w *Writer) ReplaceHead(raw []byte) (applied bool, err error) {
	if err = w.ctx.Err(); err != nil {
		return false, err
	}
	if raw == nil {
		info, e := w.root.Lstat("head.json")
		if errors.Is(e, fs.ErrNotExist) {
			return false, w.syncDirectory(".")
		}
		if e != nil {
			return false, e
		}
		if !info.Mode().IsRegular() {
			return false, invalid(format.CodeInvalid, "head is non-regular")
		}
		if err = w.event("head-remove-pending"); err != nil {
			return false, err
		}
		if err = w.root.Remove("head.json"); err != nil {
			return false, err
		}
		applied = true
		eventErr := w.event("head-removed")
		syncErr := w.syncDirectory(".")
		if err = errors.Join(eventErr, syncErr); err != nil {
			return applied, err
		}
		return applied, w.event("head-directory-synced")
	}
	equal, err := w.existing("head.json", raw, false)
	if err != nil {
		return false, err
	}
	if equal {
		return false, w.syncDirectory(".")
	}
	temporary, err := w.temporary("head.json", raw, "head")
	if err != nil {
		return false, err
	}
	defer func() {
		if temporary != "" {
			err = errors.Join(err, w.removeTemp(temporary))
		}
	}()
	if err = w.ctx.Err(); err != nil {
		return false, err
	}
	if err = w.root.Rename(temporary, "head.json"); err != nil {
		return false, err
	}
	temporary = ""
	applied = true
	eventErr := w.event("head-renamed")
	syncErr := w.syncDirectory(".")
	if err = errors.Join(eventErr, syncErr); err != nil {
		return applied, err
	}
	return applied, w.event("head-directory-synced")
}
func (w *Writer) Delete(name string) error {
	if err := w.ctx.Err(); err != nil {
		return err
	}
	if !allowed(name, false) {
		return invalid(format.CodeInvalid, "unsafe immutable delete")
	}
	info, err := w.root.Lstat(name)
	if errors.Is(err, fs.ErrNotExist) {
		for parent := path.Dir(name); ; parent = path.Dir(parent) {
			err = w.syncDirectory(parent)
			if !errors.Is(err, fs.ErrNotExist) || parent == "." {
				return err
			}
		}
	}
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() {
		return invalid(format.CodeInvalid, "public delete is non-regular")
	}
	if err = w.root.Remove(name); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	return w.syncDirectory(path.Dir(name))
}
func CanonicalHead(raw []byte) bool {
	head, err := format.DecodeHead(raw)
	if err != nil {
		return false
	}
	canonical, err := format.EncodeHead(*head)
	return err == nil && bytes.Equal(raw, canonical)
}
