package index

import (
	"bufio"
	"container/heap"
	"context"
	"encoding/gob"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

const termMergeFanIn = 32

func lessOccurrence(a, b TermOccurrence) bool {
	c := compareOccurrences(a, b)
	return c < 0 || c == 0 && a.ID < b.ID
}

type termRun struct {
	file *os.File
	path string
	dec  *gob.Decoder
	row  TermOccurrence
}
type termHeap []*termRun

func (h termHeap) Len() int           { return len(h) }
func (h termHeap) Less(i, j int) bool { return lessOccurrence(h[i].row, h[j].row) }
func (h termHeap) Swap(i, j int)      { h[i], h[j] = h[j], h[i] }
func (h *termHeap) Push(x any)        { *h = append(*h, x.(*termRun)) }
func (h *termHeap) Pop() any {
	old := *h
	value := old[len(old)-1]
	*h = old[:len(old)-1]
	return value
}

func mergeTermRuns(ctx context.Context, paths []string, consume func(TermOccurrence) error) (err error) {
	var readers []*termRun
	defer func() {
		for _, r := range readers {
			err = errors.Join(err, r.file.Close())
		}
	}()
	q := termHeap{}
	for _, path := range paths {
		if err = ctx.Err(); err != nil {
			return err
		}
		f, e := os.Open(path)
		if e != nil {
			return e
		}
		r := &termRun{file: f, dec: gob.NewDecoder(bufio.NewReader(f))}
		readers = append(readers, r)
		if e = r.dec.Decode(&r.row); e == nil {
			heap.Push(&q, r)
		} else if !errors.Is(e, io.EOF) {
			return e
		}
	}
	for len(q) != 0 {
		if err = ctx.Err(); err != nil {
			return err
		}
		r := heap.Pop(&q).(*termRun)
		if err = consume(r.row); err != nil {
			return err
		}
		r.row = TermOccurrence{}
		if e := r.dec.Decode(&r.row); e == nil {
			heap.Push(&q, r)
		} else if !errors.Is(e, io.EOF) {
			return e
		}
	}
	return nil
}

// BuildTermsSorted orders occurrences using disposable scratch before assembly.
// Occurrences may arrive in any order and carry their own fields.
func BuildTermsSorted(ctx context.Context, profile, scratch string, batch int, next func() (TermOccurrence, bool, error), sink func(tree.Object) error) (root format.Root, err error) {
	if err = ctx.Err(); err != nil {
		return format.Root{}, err
	}
	if !validName(profile) || scratch == "" || batch <= 0 || next == nil || sink == nil {
		return format.Root{}, invalid(format.CodeInvalid, "invalid sort context or input")
	}
	dir, err := os.MkdirTemp(scratch, "terms-sort-")
	if err != nil {
		return format.Root{}, err
	}
	defer func() {
		if cleanup := os.RemoveAll(dir); cleanup != nil {
			root = format.Root{}
			err = errors.Join(err, cleanup)
		}
	}()
	serial := 0
	newPath := func() string {
		serial++
		return filepath.Join(dir, fmt.Sprintf("run-%09d", serial))
	}
	writeRun := func(path string, produce func(func(TermOccurrence) error) error) (writeErr error) {
		f, e := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
		if e != nil {
			return e
		}
		defer func() { writeErr = errors.Join(writeErr, f.Close()) }()
		buffer := bufio.NewWriterSize(f, 64<<10)
		enc := gob.NewEncoder(buffer)
		if e = produce(func(row TermOccurrence) error { return enc.Encode(row) }); e != nil {
			return e
		}
		return buffer.Flush()
	}
	var paths []string
	rows := make([]TermOccurrence, 0, batch)
	flush := func() error {
		sort.Slice(rows, func(i, j int) bool { return lessOccurrence(rows[i], rows[j]) })
		path := newPath()
		if e := writeRun(path, func(emit func(TermOccurrence) error) error {
			for _, row := range rows {
				if e := ctx.Err(); e != nil {
					return e
				}
				if e := emit(row); e != nil {
					return e
				}
			}
			return nil
		}); e != nil {
			return e
		}
		paths = append(paths, path)
		clear(rows)
		rows = rows[:0]
		return nil
	}
	for {
		if err = ctx.Err(); err != nil {
			return format.Root{}, err
		}
		row, ok, e := next()
		if e != nil {
			return format.Root{}, e
		}
		if err = ctx.Err(); err != nil {
			return format.Root{}, err
		}
		if !ok {
			break
		}
		rows = append(rows, row)
		if len(rows) == batch {
			if err = flush(); err != nil {
				return format.Root{}, err
			}
		}
	}
	if len(rows) != 0 {
		if err = flush(); err != nil {
			return format.Root{}, err
		}
	}
	for len(paths) > termMergeFanIn {
		var merged []string
		for start := 0; start < len(paths); start += termMergeFanIn {
			end := min(start+termMergeFanIn, len(paths))
			path := newPath()
			if err = writeRun(path, func(emit func(TermOccurrence) error) error {
				return mergeTermRuns(ctx, paths[start:end], emit)
			}); err != nil {
				return format.Root{}, err
			}
			merged = append(merged, path)
			for _, old := range paths[start:end] {
				if err = os.Remove(old); err != nil {
					return format.Root{}, err
				}
			}
		}
		paths = merged
	}
	var readers []*termRun
	defer func() {
		for _, r := range readers {
			if r.file != nil {
				if e := r.file.Close(); e != nil {
					root = format.Root{}
					err = errors.Join(err, e)
				}
			}
		}
	}()
	retire := func(r *termRun) error {
		e := r.file.Close()
		r.file = nil
		return errors.Join(e, os.Remove(r.path))
	}
	q := termHeap{}
	for _, path := range paths {
		if err = ctx.Err(); err != nil {
			return format.Root{}, err
		}
		f, e := os.Open(path)
		if e != nil {
			return format.Root{}, e
		}
		r := &termRun{file: f, path: path, dec: gob.NewDecoder(bufio.NewReader(f))}
		readers = append(readers, r)
		if e = r.dec.Decode(&r.row); e == nil {
			heap.Push(&q, r)
		} else if !errors.Is(e, io.EOF) {
			return format.Root{}, e
		} else if e = retire(r); e != nil {
			return format.Root{}, e
		}
	}
	return BuildTermsStream(ctx, profile, func() (TermOccurrence, bool, error) {
		if err := ctx.Err(); err != nil {
			return TermOccurrence{}, false, err
		}
		if len(q) == 0 {
			return TermOccurrence{}, false, nil
		}
		r := heap.Pop(&q).(*termRun)
		row := r.row
		r.row = TermOccurrence{}
		if e := r.dec.Decode(&r.row); e == nil {
			heap.Push(&q, r)
		} else if !errors.Is(e, io.EOF) {
			return TermOccurrence{}, false, e
		} else if e = retire(r); e != nil {
			return TermOccurrence{}, false, e
		}
		return row, true, nil
	}, sink)
}
