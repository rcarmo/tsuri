package publish

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"strings"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/publicfs"
)

var ErrPrecondition = errors.New("head precondition failed")
var ErrUncertain = errors.New("head switch outcome is uncertain")

type HeadState struct {
	Bytes []byte
	ETag  string
}
type Host interface {
	Read(context.Context, string, uint32) ([]byte, error)
	Put(context.Context, string, []byte) error
	Head(context.Context) (HeadState, error)
	SwapHead(context.Context, string, []byte) error
}
type Deleter interface {
	Delete(context.Context, string) error
}
type LocalHostOptions struct{ Fault func(string) error }
type LocalHost struct{ writer *publicfs.Writer }

func NewLocalHost(ctx context.Context, directory string, options LocalHostOptions) (*LocalHost, error) {
	writer, err := publicfs.Open(ctx, directory, options.Fault)
	if err != nil {
		return nil, err
	}
	return &LocalHost{writer: writer}, nil
}
func (h *LocalHost) Close() error { return h.writer.Close() }
func (h *LocalHost) Read(ctx context.Context, name string, limit uint32) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return h.writer.For(ctx).Read(name, limit)
}
func (h *LocalHost) mutate(ctx context.Context, fn func(*publicfs.Writer) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	release, err := h.writer.Lock(ctx)
	if err != nil {
		return err
	}
	defer release()
	return fn(h.writer.For(ctx))
}
func (h *LocalHost) Put(ctx context.Context, name string, raw []byte) error {
	owned := bytes.Clone(raw)
	if strings.HasPrefix(name, "objects/") || strings.HasPrefix(name, "manifests/") {
		prefix := strings.SplitN(name, "/", 2)[0]
		if name != prefix+"/"+string(hash(owned))+".cbor.gz" {
			return invalid("immutable path digest differs from bytes")
		}
	}
	return h.mutate(ctx, func(writer *publicfs.Writer) error { return writer.Put(name, owned) })
}
func (h *LocalHost) Head(ctx context.Context) (HeadState, error) {
	raw, err := h.Read(ctx, "head.json", format.MaxHeadSize)
	if errors.Is(err, fs.ErrNotExist) {
		return HeadState{}, nil
	}
	if err != nil {
		return HeadState{}, err
	}
	return HeadState{Bytes: raw, ETag: string(hash(raw))}, nil
}
func (h *LocalHost) SwapHead(ctx context.Context, expected string, raw []byte) error {
	owned := bytes.Clone(raw)
	if raw != nil && !publicfs.CanonicalHead(owned) {
		return invalid("head replacement is not canonical")
	}
	return h.mutate(ctx, func(writer *publicfs.Writer) error {
		current, err := h.Head(ctx)
		if err != nil {
			return err
		}
		if current.ETag != expected {
			return ErrPrecondition
		}
		if err = writer.Event("head-compared"); err != nil {
			return err
		}
		applied, err := writer.ReplaceHead(owned)
		if applied && err != nil {
			return errors.Join(ErrUncertain, err)
		}
		return err
	})
}
func (h *LocalHost) Delete(ctx context.Context, name string) error {
	return h.mutate(ctx, func(writer *publicfs.Writer) error { return writer.Delete(name) })
}
