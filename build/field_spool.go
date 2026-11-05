package build

import (
	"bufio"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/index"
)

type spooledField struct {
	ID, WordCount uint32
	Terms         []analysis.Term
}

type fieldSpool struct {
	dir      string
	paths    map[string]string
	files    map[string]*os.File
	buffers  map[string]*bufio.Writer
	encoders map[string]*gob.Encoder
}

func newFieldSpool(scratch string) (*fieldSpool, error) {
	if scratch == "" {
		scratch = os.TempDir()
	}
	dir, err := os.MkdirTemp(scratch, "fields-spool-")
	if err != nil {
		return nil, err
	}
	return &fieldSpool{dir: dir, paths: map[string]string{}, files: map[string]*os.File{}, buffers: map[string]*bufio.Writer{}, encoders: map[string]*gob.Encoder{}}, nil
}

func spoolKey(profile, field string) string { return profile + "\x00" + field }

func (s *fieldSpool) append(ctx context.Context, profile string, id uint32, fields []index.FieldAnalysis) error {
	for i := range fields {
		field := &fields[i]
		if err := ctx.Err(); err != nil {
			return err
		}
		key := spoolKey(profile, field.Name)
		enc := s.encoders[key]
		if enc == nil {
			path := filepath.Join(s.dir, fmt.Sprintf("fields-%06d", len(s.paths)))
			f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
			if err != nil {
				return err
			}
			s.paths[key], s.files[key] = path, f
			buffer := bufio.NewWriterSize(f, 64<<10)
			s.buffers[key] = buffer
			enc = gob.NewEncoder(buffer)
			s.encoders[key] = enc
		}
		row := spooledField{ID: id, WordCount: field.Analysis.WordCount, Terms: field.Analysis.Terms}
		if err := enc.Encode(row); err != nil {
			return err
		}
		field.Analysis.Terms = nil
	}
	return nil
}

func (s *fieldSpool) seal() error {
	var result error
	for key, f := range s.files {
		result = errors.Join(result, s.buffers[key].Flush(), f.Close())
		delete(s.files, key)
	}
	return result
}
func (s *fieldSpool) close() error {
	return errors.Join(s.seal(), os.RemoveAll(s.dir))
}

func (s *fieldSpool) discard(profile, field string) error {
	key := spoolKey(profile, field)
	path := s.paths[key]
	if path == "" {
		return nil
	}
	if s.files[key] != nil {
		return invalid("field scratch is not sealed")
	}
	if err := os.Remove(path); err != nil {
		return err
	}
	delete(s.paths, key)
	delete(s.buffers, key)
	delete(s.encoders, key)
	return nil
}

func (s *fieldSpool) source(profile, field string) (func() (index.TermOccurrence, bool, error), func() error, error) {
	path := s.paths[spoolKey(profile, field)]
	if path == "" {
		return func() (index.TermOccurrence, bool, error) { return index.TermOccurrence{}, false, nil }, func() error { return nil }, nil
	}
	f, err := os.Open(path)
	if err != nil {
		return nil, nil, err
	}
	dec := gob.NewDecoder(bufio.NewReaderSize(f, 64<<10))
	var row spooledField
	at := 0
	return func() (index.TermOccurrence, bool, error) {
		for at == len(row.Terms) {
			row = spooledField{}
			at = 0
			if err := dec.Decode(&row); errors.Is(err, io.EOF) {
				return index.TermOccurrence{}, false, nil
			} else if err != nil {
				return index.TermOccurrence{}, false, err
			}
		}
		term := index.TermOccurrence{ID: row.ID, WordCount: row.WordCount, Term: row.Terms[at]}
		at++
		return term, true, nil
	}, f.Close, nil
}
