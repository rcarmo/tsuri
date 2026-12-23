package index

import (
	"bufio"
	"container/heap"
	"context"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

const termMergeFanIn = 32

func lessOccurrence(a, b TermOccurrence) bool {
	c := compareOccurrences(a, b)
	return c < 0 || c == 0 && a.ID < b.ID
}

func unpackTermFlags(flags uint8) (string, string, bool) {
	var origin string
	switch flags & 0x03 {
	case format.OriginHeading:
		origin = "heading"
	case format.OriginAttribute:
		origin = "attribute"
	default:
		origin = "body"
	}
	var kind string
	switch flags & (0x03 << 2) {
	case format.KindCompound:
		kind = analysis.KindCompound
	case format.KindEmoji:
		kind = analysis.KindEmoji
	default:
		kind = analysis.KindWord
	}
	return origin, kind, flags&format.FlagVariant != 0
}

type runEncoder struct {
	w       *bufio.Writer
	prevKey string
	prevFld uint8
	haveFld bool
	buf     []byte
}

func newRunEncoder(w *bufio.Writer) *runEncoder {
	return &runEncoder{w: w, buf: make([]byte, 0, 256)}
}

func (e *runEncoder) encode(row TermOccurrence) error {
	flags, err := termFlags(row.Term)
	if err != nil {
		return err
	}
	sameKey := row.Term.Key == e.prevKey
	sameFld := e.haveFld && row.Field == e.prevFld
	sameSurf := row.Term.Surface == row.Term.Key
	var hdr byte = flags
	if sameKey {
		hdr |= 1 << 5
	}
	if sameFld {
		hdr |= 1 << 6
	}
	if sameSurf {
		hdr |= 1 << 7
	}
	b := e.buf[:0]
	b = append(b, hdr, row.Term.Weight)
	b = binary.AppendUvarint(b, uint64(row.ID))
	b = binary.AppendUvarint(b, uint64(row.WordCount))
	b = binary.AppendUvarint(b, uint64(row.Term.Position))
	if !sameKey {
		shared := 0
		limit := min(len(e.prevKey), min(len(row.Term.Key), 255))
		for shared < limit && e.prevKey[shared] == row.Term.Key[shared] {
			shared++
		}
		suffix := row.Term.Key[shared:]
		b = append(b, byte(shared))
		b = binary.AppendUvarint(b, uint64(len(suffix)))
		b = append(b, suffix...)
		e.prevKey = row.Term.Key
	}
	if !sameFld {
		b = append(b, row.Field)
		e.prevFld = row.Field
		e.haveFld = true
	}
	if !sameSurf {
		b = binary.AppendUvarint(b, uint64(len(row.Term.Surface)))
		b = append(b, row.Term.Surface...)
	}
	e.buf = b
	_, err = e.w.Write(b)
	return err
}

type runDecoder struct {
	r       *bufio.Reader
	prevKey string
	prevFld uint8
	haveFld bool
	scratch []byte
	intern  [512]string
}

func newRunDecoder(r *bufio.Reader) *runDecoder {
	return &runDecoder{r: r, scratch: make([]byte, 256)}
}

func internBytes(tab *[512]string, b []byte) string {
	var h uint32 = 2166136261
	for _, c := range b {
		h ^= uint32(c)
		h *= 16777619
	}
	slot := h & 511
	if cached := tab[slot]; len(cached) == len(b) && cached == string(b) {
		return cached
	}
	s := string(b)
	tab[slot] = s
	return s
}

func (d *runDecoder) readString(n int) (string, error) {
	if n == 0 {
		return "", nil
	}
	if cap(d.scratch) < n {
		d.scratch = make([]byte, n)
	}
	buf := d.scratch[:n]
	if _, err := io.ReadFull(d.r, buf); err != nil {
		return "", err
	}
	return internBytes(&d.intern, buf), nil
}

func (d *runDecoder) decode(out *TermOccurrence) error {
	hdr, err := d.r.ReadByte()
	if err != nil {
		return err
	}
	weight, err := d.r.ReadByte()
	if err != nil {
		return io.ErrUnexpectedEOF
	}
	id, err := binary.ReadUvarint(d.r)
	if err != nil {
		return io.ErrUnexpectedEOF
	}
	words, err := binary.ReadUvarint(d.r)
	if err != nil {
		return io.ErrUnexpectedEOF
	}
	pos, err := binary.ReadUvarint(d.r)
	if err != nil {
		return io.ErrUnexpectedEOF
	}
	key := d.prevKey
	if hdr&(1<<5) == 0 {
		sharedByte, e := d.r.ReadByte()
		if e != nil {
			return io.ErrUnexpectedEOF
		}
		shared := int(sharedByte)
		if shared > len(d.prevKey) {
			return invalid(format.CodeMalformed, "corrupt term run prefix")
		}
		suffixLen, e := binary.ReadUvarint(d.r)
		if e != nil || suffixLen > 1<<20 {
			return io.ErrUnexpectedEOF
		}
		total := shared + int(suffixLen)
		if cap(d.scratch) < total {
			d.scratch = make([]byte, total)
		}
		buf := d.scratch[:total]
		copy(buf, d.prevKey[:shared])
		if _, e := io.ReadFull(d.r, buf[shared:]); e != nil {
			return io.ErrUnexpectedEOF
		}
		key = internBytes(&d.intern, buf)
		d.prevKey = key
	}
	fld := d.prevFld
	if hdr&(1<<6) == 0 {
		fb, e := d.r.ReadByte()
		if e != nil {
			return io.ErrUnexpectedEOF
		}
		fld = fb
		d.prevFld = fld
		d.haveFld = true
	}
	surf := key
	if hdr&(1<<7) == 0 {
		surfLen, e := binary.ReadUvarint(d.r)
		if e != nil || surfLen > 1<<20 {
			return io.ErrUnexpectedEOF
		}
		surf, e = d.readString(int(surfLen))
		if e != nil {
			return io.ErrUnexpectedEOF
		}
	}
	origin, kind, variant := unpackTermFlags(hdr & 0x1f)
	*out = TermOccurrence{
		ID:        uint32(id),
		WordCount: uint32(words),
		Field:     fld,
		Term: analysis.Term{
			Key:      key,
			Surface:  surf,
			Position: uint32(pos),
			Weight:   weight,
			Origin:   origin,
			Kind:     kind,
			Variant:  variant,
		},
	}
	return nil
}

type termRun struct {
	file *os.File
	path string
	dec  *runDecoder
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
			if r.file != nil {
				err = errors.Join(err, r.file.Close())
			}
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
		r := &termRun{file: f, path: path, dec: newRunDecoder(bufio.NewReaderSize(f, 64<<10))}
		readers = append(readers, r)
		if e = r.dec.decode(&r.row); e == nil {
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
		if e := r.dec.decode(&r.row); e == nil {
			heap.Push(&q, r)
		} else if !errors.Is(e, io.EOF) {
			return e
		}
	}
	return nil
}

// BuildTermsSorted orders occurrences using compact binary runs in scratch before assembly.
func BuildTermsSorted(ctx context.Context, profile, scratch string, batch int, next func() (TermOccurrence, bool, error), sink func(tree.Object) error) (root format.Root, err error) {
	return BuildTermsSortedObserved(ctx, profile, scratch, batch, next, sink, nil)
}

// BuildTermsSortedObserved also invokes onTerm with each assembled format.Term when non-nil.
func BuildTermsSortedObserved(ctx context.Context, profile, scratch string, batch int, next func() (TermOccurrence, bool, error), sink func(tree.Object) error, onTerm func(format.Term) error) (root format.Root, err error) {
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
		buffer := bufio.NewWriterSize(f, 256<<10)
		enc := newRunEncoder(buffer)
		if e = produce(enc.encode); e != nil {
			return e
		}
		return buffer.Flush()
	}
	var paths []string
	rows := make([]TermOccurrence, 0, min(batch, 65536))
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
		// Validate before writing binary run so invalid flags/spans fail with exact codes.
		if !validName(row.Term.Key) || !validName(row.Term.Surface) {
			return format.Root{}, invalid(format.CodeInvalid, "invalid retrieval key or surface")
		}
		if row.Term.Position >= row.WordCount {
			return format.Root{}, invalid(format.CodeInvalidSpan, "term position outside field")
		}
		if _, e = termFlags(row.Term); e != nil {
			return format.Root{}, e
		}
		rows = append(rows, row)
		if len(rows) == batch {
			if err = flush(); err != nil {
				return format.Root{}, err
			}
		}
	}
	// Fast path: single in-memory batch needs zero temporary files.
	if len(paths) == 0 {
		sort.Slice(rows, func(i, j int) bool { return lessOccurrence(rows[i], rows[j]) })
		at := 0
		return BuildTermsStreamObserved(ctx, profile, func() (TermOccurrence, bool, error) {
			if at >= len(rows) {
				return TermOccurrence{}, false, nil
			}
			r := rows[at]
			at++
			return r, true, nil
		}, sink, onTerm)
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
		r := &termRun{file: f, path: path, dec: newRunDecoder(bufio.NewReaderSize(f, 64<<10))}
		readers = append(readers, r)
		if e = r.dec.decode(&r.row); e == nil {
			heap.Push(&q, r)
		} else if !errors.Is(e, io.EOF) {
			return format.Root{}, e
		} else if e = retire(r); e != nil {
			return format.Root{}, e
		}
	}
	return BuildTermsStreamObserved(ctx, profile, func() (TermOccurrence, bool, error) {
		if err := ctx.Err(); err != nil {
			return TermOccurrence{}, false, err
		}
		if len(q) == 0 {
			return TermOccurrence{}, false, nil
		}
		r := heap.Pop(&q).(*termRun)
		row := r.row
		r.row = TermOccurrence{}
		if e := r.dec.decode(&r.row); e == nil {
			heap.Push(&q, r)
		} else if !errors.Is(e, io.EOF) {
			return TermOccurrence{}, false, e
		} else if e = retire(r); e != nil {
			return TermOccurrence{}, false, e
		}
		return row, true, nil
	}, sink, onTerm)
}
