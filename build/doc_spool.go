package build

import (
	"bufio"
	"compress/flate"
	"encoding/binary"
	"io"
	"os"

	"gitea.local/rcarmo/tsuri/analysis"
)

func putStr(b []byte, s string) []byte {
	b = binary.AppendUvarint(b, uint64(len(s)))
	return append(b, s...)
}

func readStrBuf(r *bufio.Reader, scratch *[]byte) (string, error) {
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return "", err
	}
	if n == 0 {
		return "", nil
	}
	if uint64(cap(*scratch)) < n {
		*scratch = make([]byte, n)
	}
	buf := (*scratch)[:n]
	if _, err := io.ReadFull(r, buf); err != nil {
		return "", io.ErrUnexpectedEOF
	}
	return string(buf), nil
}

func writeBinaryDoc(bw *bufio.Writer, buf *[]byte, d Document) error {
	b := (*buf)[:0]
	e := &d.Extraction
	b = putStr(b, d.SourceKey)
	b = putStr(b, d.URL)
	b = putStr(b, d.Title)
	b = putStr(b, e.SourceKey)
	b = putStr(b, e.Profile)
	b = putStr(b, e.Language)
	b = putStr(b, e.DisplayText)
	b = binary.AppendUvarint(b, uint64(len(e.Tokens)))
	if _, err := bw.Write(b); err != nil {
		return err
	}
	for i := range e.Tokens {
		t := &e.Tokens[i]
		b = b[:0]
		b = putStr(b, t.Text)
		b = binary.AppendUvarint(b, uint64(t.Start))
		b = binary.AppendUvarint(b, uint64(t.End))
		b = binary.AppendUvarint(b, uint64(t.Position))
		b = append(b, t.Weight)
		b = putStr(b, t.Origin)
		if _, err := bw.Write(b); err != nil {
			return err
		}
	}
	b = b[:0]
	b = binary.AppendUvarint(b, uint64(len(e.Anchors)))
	for i := range e.Anchors {
		a := &e.Anchors[i]
		b = putStr(b, a.ID)
		b = putStr(b, a.Element)
		b = putStr(b, a.Text)
		b = binary.AppendUvarint(b, uint64(a.StartPosition))
		b = binary.AppendUvarint(b, uint64(a.EndPosition))
	}
	if e.Fields == nil {
		b = append(b, 0)
	} else {
		b = append(b, 1)
		mk := ordered(e.Fields.Meta)
		b = binary.AppendUvarint(b, uint64(len(mk)))
		for _, k := range mk {
			b = putStr(b, k)
			b = putStr(b, e.Fields.Meta[k])
		}
		fk := ordered(e.Fields.Filters)
		b = binary.AppendUvarint(b, uint64(len(fk)))
		for _, k := range fk {
			b = putStr(b, k)
			vals := e.Fields.Filters[k]
			b = binary.AppendUvarint(b, uint64(len(vals)))
			for _, v := range vals {
				b = putStr(b, v)
			}
		}
		sk := ordered(e.Fields.Sorts)
		b = binary.AppendUvarint(b, uint64(len(sk)))
		for _, k := range sk {
			sv := e.Fields.Sorts[k]
			b = putStr(b, k)
			b = putStr(b, sv.Type)
			b = putStr(b, sv.Value)
		}
	}
	*buf = b
	_, err := bw.Write(b)
	return err
}

func readBinaryDoc(br *bufio.Reader, scratch *[]byte) (Document, error) {
	var d Document
	var err error
	if d.SourceKey, err = readStrBuf(br, scratch); err != nil {
		return d, err
	}
	if d.URL, err = readStrBuf(br, scratch); err != nil {
		return d, err
	}
	if d.Title, err = readStrBuf(br, scratch); err != nil {
		return d, err
	}
	e := &d.Extraction
	if e.SourceKey, err = readStrBuf(br, scratch); err != nil {
		return d, err
	}
	if e.Profile, err = readStrBuf(br, scratch); err != nil {
		return d, err
	}
	if e.Language, err = readStrBuf(br, scratch); err != nil {
		return d, err
	}
	if e.DisplayText, err = readStrBuf(br, scratch); err != nil {
		return d, err
	}
	ntok, err := binary.ReadUvarint(br)
	if err != nil {
		return d, err
	}
	e.Tokens = make([]analysis.Token, ntok)
	for i := range e.Tokens {
		txt, e1 := readStrBuf(br, scratch)
		st, e2 := binary.ReadUvarint(br)
		en, e3 := binary.ReadUvarint(br)
		pos, e4 := binary.ReadUvarint(br)
		wt, e5 := br.ReadByte()
		orig, e6 := readStrBuf(br, scratch)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil || e6 != nil {
			return d, io.ErrUnexpectedEOF
		}
		e.Tokens[i] = analysis.Token{Text: txt, Start: uint32(st), End: uint32(en), Position: uint32(pos), Weight: wt, Origin: orig}
	}
	nanc, err := binary.ReadUvarint(br)
	if err != nil {
		return d, err
	}
	e.Anchors = make([]analysis.Anchor, nanc)
	for i := range e.Anchors {
		id, e1 := readStrBuf(br, scratch)
		el, e2 := readStrBuf(br, scratch)
		tx, e3 := readStrBuf(br, scratch)
		sp, e4 := binary.ReadUvarint(br)
		ep, e5 := binary.ReadUvarint(br)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil || e5 != nil {
			return d, io.ErrUnexpectedEOF
		}
		e.Anchors[i] = analysis.Anchor{ID: id, Element: el, Text: tx, StartPosition: uint32(sp), EndPosition: uint32(ep)}
	}
	hasFields, err := br.ReadByte()
	if err != nil {
		return d, err
	}
	if hasFields == 1 {
		nm, err := binary.ReadUvarint(br)
		if err != nil {
			return d, err
		}
		meta := make(map[string]string, nm)
		for range nm {
			k, e1 := readStrBuf(br, scratch)
			v, e2 := readStrBuf(br, scratch)
			if e1 != nil || e2 != nil {
				return d, io.ErrUnexpectedEOF
			}
			meta[k] = v
		}
		nf, err := binary.ReadUvarint(br)
		if err != nil {
			return d, err
		}
		flts := make(map[string][]string, nf)
		for range nf {
			k, e1 := readStrBuf(br, scratch)
			nv, e2 := binary.ReadUvarint(br)
			if e1 != nil || e2 != nil {
				return d, io.ErrUnexpectedEOF
			}
			vals := make([]string, nv)
			for j := range vals {
				vals[j], err = readStrBuf(br, scratch)
				if err != nil {
					return d, io.ErrUnexpectedEOF
				}
			}
			flts[k] = vals
		}
		ns, err := binary.ReadUvarint(br)
		if err != nil {
			return d, err
		}
		srts := make(map[string]analysis.SortValue, ns)
		for range ns {
			k, e1 := readStrBuf(br, scratch)
			tp, e2 := readStrBuf(br, scratch)
			val, e3 := readStrBuf(br, scratch)
			if e1 != nil || e2 != nil || e3 != nil {
				return d, io.ErrUnexpectedEOF
			}
			srts[k] = analysis.SortValue{Type: tp, Value: val}
		}
		e.Fields = &analysis.Fields{Meta: meta, Filters: flts, Sorts: srts}
	}
	return d, nil
}

type binaryDocSpool struct {
	path  string
	file  *os.File
	zw    *flate.Writer
	bw    *bufio.Writer
	buf   []byte
	inMem []Document
	count int
}

func newPendingDocSpool(_ string) *binaryDocSpool {
	return &binaryDocSpool{inMem: make([]Document, 0, 64), buf: make([]byte, 0, 4096)}
}

func (s *binaryDocSpool) add(scratchDir string, doc Document) (int, error) {
	idx := s.count
	s.count++
	if s.file == nil && len(s.inMem) < 64 {
		s.inMem = append(s.inMem, doc)
		return idx, nil
	}
	if s.file == nil {
		f, err := os.CreateTemp(scratchDir, "changed-docs-*")
		if err != nil {
			return 0, err
		}
		zw, err := flate.NewWriter(f, flate.BestSpeed)
		if err != nil {
			_ = f.Close()
			_ = os.Remove(f.Name())
			return 0, err
		}
		bw := bufio.NewWriterSize(zw, 256<<10)
		s.path, s.file, s.zw, s.bw = f.Name(), f, zw, bw
		for _, prev := range s.inMem {
			if err := writeBinaryDoc(s.bw, &s.buf, prev); err != nil {
				return 0, err
			}
		}
		s.inMem = nil
	}
	return idx, writeBinaryDoc(s.bw, &s.buf, doc)
}

func (s *binaryDocSpool) seal() error {
	if s.file == nil {
		return nil
	}
	if err := s.bw.Flush(); err != nil {
		return err
	}
	if err := s.zw.Close(); err != nil {
		return err
	}
	return s.file.Close()
}

func (s *binaryDocSpool) iter(visit func(idx int, doc Document) error) error {
	if s.path == "" {
		for i, doc := range s.inMem {
			if err := visit(i, doc); err != nil {
				return err
			}
		}
		return nil
	}
	f, err := os.Open(s.path)
	if err != nil {
		return err
	}
	defer f.Close()
	zr := flate.NewReader(f)
	defer zr.Close()
	br := bufio.NewReaderSize(zr, 256<<10)
	var scratch []byte
	for i := range s.count {
		doc, err := readBinaryDoc(br, &scratch)
		if err != nil {
			return err
		}
		if err := visit(i, doc); err != nil {
			return err
		}
	}
	return nil
}

func (s *binaryDocSpool) close() {
	if s.file != nil {
		_ = s.file.Close()
	}
	if s.path != "" {
		_ = os.Remove(s.path)
	}
}
