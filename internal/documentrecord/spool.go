package documentrecord

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"hash"
	"io"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
	"github.com/fxamacker/cbor/v2"
)

var documentSpoolDecoder = func() cbor.DecMode {
	mode, err := (cbor.DecOptions{IndefLength: cbor.IndefLengthForbidden, TagsMd: cbor.TagsForbidden, MaxNestedLevels: 10, MaxArrayElements: 1 << 20, MaxMapPairs: 16, UTF8: cbor.UTF8RejectInvalid}).DecMode()
	if err != nil {
		panic(err)
	}
	return mode
}()

// Spool holds initial private records in assigned ID order. Its owner must
// remove it before the candidate is written or verification is accepted.
type Spool struct {
	dir, path string
	file      *os.File
	buffer    *bufio.Writer
	hash      hash.Hash
	count     uint64
	last      uint32
	sealed    bool
	size      int64
	digest    [sha256.Size]byte
}

func invalid(message string) error {
	return &state.Error{Code: state.CodeInvalidPlan, Message: message}
}

func New(scratch string) (*Spool, error) {
	if scratch == "" {
		scratch = os.TempDir()
	}
	dir, err := os.MkdirTemp(scratch, "documents-spool-")
	if err != nil {
		return nil, err
	}
	path := filepath.Join(dir, "records-000000")
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return nil, errors.Join(err, os.RemoveAll(dir))
	}
	h := sha256.New()
	buffer := bufio.NewWriterSize(io.MultiWriter(file, h), 64<<10)
	return &Spool{dir: dir, path: path, file: file, buffer: buffer, hash: h}, nil
}

func (s *Spool) Append(ctx context.Context, row format.DocRecord) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if s == nil || s.sealed || s.file == nil {
		return invalid("document record spool is not writable")
	}
	if s.count != 0 && row.DocID <= s.last {
		return invalid("document record IDs are not ordered and unique")
	}
	item, err := (tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}).Item(row)
	if err != nil {
		return err
	}
	data := item.CBOR()
	if len(data) == 0 || len(data) > format.MaxDecodedSize {
		return invalid("document record exceeds scratch row limit")
	}
	var header [4]byte
	binary.BigEndian.PutUint32(header[:], uint32(len(data)))
	if _, err := s.buffer.Write(header[:]); err != nil {
		return err
	}
	if _, err := s.buffer.Write(data); err != nil {
		return err
	}
	s.size += int64(len(header) + len(data))
	s.last = row.DocID
	s.count++
	return ctx.Err()
}

func (s *Spool) Seal() error {
	if s == nil || s.file == nil || s.sealed {
		return invalid("document record spool is unavailable")
	}
	if err := s.buffer.Flush(); err != nil {
		return err
	}
	info, err := s.file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || info.Size() != s.size {
		return invalid("document record scratch type or size differs")
	}
	copy(s.digest[:], s.hash.Sum(nil))
	if err := s.file.Close(); err != nil {
		return err
	}
	s.file = nil
	s.sealed = true
	return nil
}

func (s *Spool) Source(ctx context.Context) (func() (tree.Item, bool, error), func() error, error) {
	if err := ctx.Err(); err != nil {
		return nil, nil, err
	}
	if s == nil || !s.sealed {
		return nil, nil, invalid("document record spool is not readable")
	}
	info, err := os.Lstat(s.path)
	if err != nil {
		return nil, nil, err
	}
	if !info.Mode().IsRegular() || info.Size() != s.size {
		return nil, nil, invalid("document record scratch type or size differs")
	}
	file, err := os.Open(s.path)
	if err != nil {
		return nil, nil, err
	}
	opened, err := file.Stat()
	if err != nil || !opened.Mode().IsRegular() || opened.Size() != s.size || !os.SameFile(info, opened) {
		return nil, nil, errors.Join(invalid("document record scratch changed while opening"), err, file.Close())
	}
	h := sha256.New()
	reader := bufio.NewReaderSize(io.TeeReader(io.LimitReader(file, s.size), h), 64<<10)
	collection := tree.Collection{Role: format.RoleDocs, Context: format.Context{Private: true}}
	var seen uint64
	var last uint32
	var consumed int64
	done := false
	return func() (tree.Item, bool, error) {
		if err := ctx.Err(); err != nil {
			return tree.Item{}, false, err
		}
		if done {
			return tree.Item{}, false, nil
		}
		if seen == s.count {
			done = true
			current, statErr := os.Lstat(s.path)
			openedNow, fileErr := file.Stat()
			if statErr != nil || fileErr != nil {
				return tree.Item{}, false, errors.Join(invalid("document record scratch is unavailable"), statErr, fileErr)
			}
			var digest [sha256.Size]byte
			copy(digest[:], h.Sum(nil))
			if !current.Mode().IsRegular() || !openedNow.Mode().IsRegular() || !os.SameFile(opened, current) || current.Size() != s.size || openedNow.Size() != s.size || consumed != s.size || digest != s.digest {
				return tree.Item{}, false, invalid("document record scratch is truncated or changed")
			}
			return tree.Item{}, false, nil
		}
		var header [4]byte
		if _, err := io.ReadFull(reader, header[:]); err != nil {
			return tree.Item{}, false, err
		}
		length := binary.BigEndian.Uint32(header[:])
		consumed += int64(len(header))
		if length == 0 || length > format.MaxDecodedSize || int64(length) > s.size-consumed {
			return tree.Item{}, false, invalid("invalid document record scratch length")
		}
		data := make([]byte, int(length))
		if _, err := io.ReadFull(reader, data); err != nil {
			return tree.Item{}, false, err
		}
		consumed += int64(length)
		var row format.DocRecord
		if err := documentSpoolDecoder.Unmarshal(data, &row); err != nil {
			return tree.Item{}, false, err
		}
		if seen != 0 && row.DocID <= last {
			return tree.Item{}, false, invalid("document record scratch order differs")
		}
		item, err := collection.Item(row)
		if err != nil {
			return tree.Item{}, false, err
		}
		if !bytes.Equal(item.CBOR(), data) {
			return tree.Item{}, false, invalid("document record scratch is not canonical")
		}
		last = row.DocID
		seen++
		return item, true, nil
	}, file.Close, nil
}

func (s *Spool) Close() error {
	if s == nil {
		return nil
	}
	var err error
	if s.file != nil {
		err = s.file.Close()
		s.file = nil
	}
	return errors.Join(err, os.RemoveAll(s.dir))
}
