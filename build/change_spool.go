package build

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/gob"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
)

type changeLocation struct {
	offset int64
	size   int64
}

// ChangeSpool snapshots change payloads in disposable scratch. It is not safe
// for concurrent use. Close must be called after the last walk.
type ChangeSpool struct {
	dir        string
	file       *os.File
	winners    map[string]changeLocation
	keys       []string
	complete   bool
	sealed     bool
	closed     bool
	failed     error
	persistent bool
}

// NewChangeSpool creates a private spool below an existing scratch directory.
func NewChangeSpool(scratch string, complete bool) (*ChangeSpool, error) {
	if scratch == "" {
		return nil, invalid("change spool requires scratch directory")
	}
	dir, err := os.MkdirTemp(scratch, "changes-spool-")
	if err != nil {
		return nil, err
	}
	file, err := os.OpenFile(filepath.Join(dir, "changes"), os.O_CREATE|os.O_EXCL|os.O_RDWR, 0600)
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(dir))
	}
	return &ChangeSpool{dir: dir, file: file, winners: map[string]changeLocation{}, complete: complete}, nil
}

// Append snapshots one input. Payload validation occurs after winner selection.
func (s *ChangeSpool) Append(ctx context.Context, change Change) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || s.closed || s.sealed || s.failed != nil {
		return invalid("change spool is not writable")
	}
	if (change.Upsert == nil) == (change.Remove == "") {
		s.failed = invalid("change must contain exactly one upsert or removal")
		return s.failed
	}
	key := change.Remove
	if change.Upsert != nil {
		key = change.Upsert.SourceKey
	}
	if key == "" || !text(key) || strings.ContainsRune(key, 0) {
		s.failed = invalid("invalid source key")
		return s.failed
	}
	var data bytes.Buffer
	if err := gob.NewEncoder(&data).Encode(change); err != nil {
		s.failed = err
		return err
	}
	offset, err := s.file.Seek(0, io.SeekEnd)
	if err == nil {
		var header [8]byte
		binary.BigEndian.PutUint64(header[:], uint64(data.Len()))
		_, err = s.file.Write(header[:])
		if err == nil {
			_, err = s.file.Write(data.Bytes())
		}
	}
	if err != nil {
		s.failed = err
		return err
	}
	s.winners[key] = changeLocation{offset: offset + 8, size: int64(data.Len())}
	return nil
}

func (s *ChangeSpool) read(key string) (Change, error) {
	location := s.winners[key]
	var change Change
	if err := gob.NewDecoder(io.NewSectionReader(s.file, location.offset, location.size)).Decode(&change); err != nil {
		return Change{}, err
	}
	if change.Upsert != nil {
		doc, err := normaliseDocument(*change.Upsert)
		if err != nil {
			return Change{}, err
		}
		change.Upsert = &doc
	}
	return change, nil
}

// Seal validates all winning payloads and URLs before making walks available.
func (s *ChangeSpool) Seal(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || s.closed || s.failed != nil {
		return invalid("change spool is unavailable")
	}
	if s.sealed {
		return nil
	}
	keys := ordered(s.winners)
	urls := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		change, err := s.read(key)
		if err != nil {
			return err
		}
		if change.Upsert != nil {
			if _, exists := urls[change.Upsert.URL]; exists {
				return invalid("upserts have duplicate live URLs")
			}
			urls[change.Upsert.URL] = struct{}{}
		}
	}
	if err := ctx.Err(); err != nil {
		return err
	}
	s.keys, s.sealed = keys, true
	return nil
}

// Walk visits independently owned normalised winners in source-key order.
func (s *ChangeSpool) Walk(ctx context.Context, visit func(Change) error) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || s.closed || !s.sealed || visit == nil {
		return invalid("change spool is not readable")
	}
	for _, key := range s.keys {
		if err := ctx.Err(); err != nil {
			return err
		}
		change, err := s.read(key)
		if err != nil {
			return err
		}
		if err := visit(change); err != nil {
			return err
		}
	}
	return ctx.Err()
}

// Get returns an independently owned winner for a source key.
func (s *ChangeSpool) Get(ctx context.Context, key string) (Change, error) {
	if err := ctx.Err(); err != nil {
		return Change{}, err
	}
	if s == nil || s.closed || !s.sealed {
		return Change{}, invalid("change spool is not readable")
	}
	if _, ok := s.winners[key]; !ok {
		return Change{}, invalid("change spool key is absent")
	}
	return s.read(key)
}

// Complete reports whether the submitted input represents a complete set.
func (s *ChangeSpool) Complete() bool { return s != nil && s.complete }

// Close closes and removes only this spool's private directory.
func (s *ChangeSpool) Close() error {
	if s == nil || s.closed {
		return nil
	}
	s.closed = true
	if s.persistent {
		return s.file.Close()
	}
	return errors.Join(s.file.Close(), os.RemoveAll(s.dir))
}

// snapshot returns the caller-owned input as a bounded reader.
func (s *ChangeSpool) snapshot() (io.Reader, error) {
	if s == nil || s.closed || !s.sealed {
		return nil, invalid("change spool is not readable")
	}
	info, err := s.file.Stat()
	if err != nil {
		return nil, err
	}
	return io.NewSectionReader(s.file, 0, info.Size()), nil
}

// openSnapshot indexes a validated durable snapshot without retaining payloads.
func openSnapshot(ctx context.Context, file *os.File, size int64, complete bool) (*ChangeSpool, error) {
	s := &ChangeSpool{file: file, winners: map[string]changeLocation{}, complete: complete, persistent: true}
	var offset int64
	for offset < size {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		var header [8]byte
		if size-offset < 8 {
			return nil, invalid("truncated change snapshot header")
		}
		if _, err := file.ReadAt(header[:], offset); err != nil {
			return nil, err
		}
		length := binary.BigEndian.Uint64(header[:])
		offset += 8
		if length == 0 || length > uint64(size-offset) {
			return nil, invalid("invalid change snapshot row length")
		}
		var change Change
		if err := gob.NewDecoder(io.NewSectionReader(file, offset, int64(length))).Decode(&change); err != nil {
			return nil, err
		}
		if (change.Upsert == nil) == (change.Remove == "") {
			return nil, invalid("invalid change snapshot action")
		}
		key := change.Remove
		if change.Upsert != nil {
			key = change.Upsert.SourceKey
		}
		if key == "" || !text(key) || strings.ContainsRune(key, 0) {
			return nil, invalid("invalid change snapshot key")
		}
		s.winners[key] = changeLocation{offset: offset, size: int64(length)}
		offset += int64(length)
	}
	if err := s.Seal(ctx); err != nil {
		return nil, err
	}
	return s, nil
}
