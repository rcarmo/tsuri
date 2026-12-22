package build

import (
	"bufio"
	"encoding/binary"
	"errors"
	"io"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/index"
)

func packAnalysisFlags(t analysis.Term) uint8 {
	var flags uint8
	switch t.Origin {
	case "heading":
		flags = format.OriginHeading
	case "attribute":
		flags = format.OriginAttribute
	default:
		flags = format.OriginBody
	}
	switch t.Kind {
	case analysis.KindCompound:
		flags |= format.KindCompound
	case analysis.KindEmoji:
		flags |= format.KindEmoji
	default:
		flags |= format.KindWord
	}
	if t.Variant {
		flags |= format.FlagVariant
	}
	return flags
}

func unpackAnalysisFlags(flags uint8) (string, string, bool) {
	origin := "body"
	switch flags & 0x03 {
	case format.OriginHeading:
		origin = "heading"
	case format.OriginAttribute:
		origin = "attribute"
	}
	kind := analysis.KindWord
	switch flags & (0x03 << 2) {
	case format.KindCompound:
		kind = analysis.KindCompound
	case format.KindEmoji:
		kind = analysis.KindEmoji
	}
	return origin, kind, flags&format.FlagVariant != 0
}

func writeFieldOccurrencesBinary(bw *bufio.Writer, docID uint32, field string, a analysis.Analysis) error {
	if len(a.Terms) == 0 {
		return nil
	}
	buf := make([]byte, 0, 256)
	buf = append(buf, 1) // block tag
	buf = binary.AppendUvarint(buf, uint64(docID))
	buf = binary.AppendUvarint(buf, uint64(a.WordCount))
	buf = binary.AppendUvarint(buf, uint64(len(field)))
	buf = append(buf, field...)
	buf = binary.AppendUvarint(buf, uint64(len(a.Terms)))
	if _, err := bw.Write(buf); err != nil {
		return err
	}
	for _, t := range a.Terms {
		hdr := packAnalysisFlags(t)
		sameSurf := t.Surface == t.Key
		if sameSurf {
			hdr |= 1 << 7
		}
		buf = buf[:0]
		buf = append(buf, hdr, t.Weight)
		buf = binary.AppendUvarint(buf, uint64(t.Position))
		buf = binary.AppendUvarint(buf, uint64(len(t.Key)))
		buf = append(buf, t.Key...)
		if !sameSurf {
			buf = binary.AppendUvarint(buf, uint64(len(t.Surface)))
			buf = append(buf, t.Surface...)
		}
		if _, err := bw.Write(buf); err != nil {
			return err
		}
	}
	return nil
}

type fieldOccurrencesReader struct {
	r         *bufio.Reader
	docID     uint32
	words     uint32
	field     string
	remaining uint64
	scratch   []byte
}

func newFieldOccurrencesReader(r *bufio.Reader) *fieldOccurrencesReader {
	return &fieldOccurrencesReader{r: r, scratch: make([]byte, 256)}
}

func (d *fieldOccurrencesReader) readStr(n uint64) (string, error) {
	if n == 0 {
		return "", nil
	}
	if uint64(cap(d.scratch)) < n {
		d.scratch = make([]byte, n)
	}
	b := d.scratch[:n]
	if _, err := io.ReadFull(d.r, b); err != nil {
		return "", io.ErrUnexpectedEOF
	}
	return string(b), nil
}

func (d *fieldOccurrencesReader) next() (index.TermOccurrence, bool, error) {
	for d.remaining == 0 {
		tag, err := d.r.ReadByte()
		if errors.Is(err, io.EOF) {
			return index.TermOccurrence{}, false, nil
		}
		if err != nil || tag != 1 {
			return index.TermOccurrence{}, false, io.ErrUnexpectedEOF
		}
		id, e1 := binary.ReadUvarint(d.r)
		words, e2 := binary.ReadUvarint(d.r)
		flen, e3 := binary.ReadUvarint(d.r)
		if e1 != nil || e2 != nil || e3 != nil || flen > 1<<16 {
			return index.TermOccurrence{}, false, io.ErrUnexpectedEOF
		}
		fld, e4 := d.readStr(flen)
		cnt, e5 := binary.ReadUvarint(d.r)
		if e4 != nil || e5 != nil {
			return index.TermOccurrence{}, false, io.ErrUnexpectedEOF
		}
		d.docID, d.words, d.field, d.remaining = uint32(id), uint32(words), fld, cnt
	}
	d.remaining--
	hdr, e1 := d.r.ReadByte()
	weight, e2 := d.r.ReadByte()
	pos, e3 := binary.ReadUvarint(d.r)
	klen, e4 := binary.ReadUvarint(d.r)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil || klen > 1<<20 {
		return index.TermOccurrence{}, false, io.ErrUnexpectedEOF
	}
	key, err := d.readStr(klen)
	if err != nil {
		return index.TermOccurrence{}, false, err
	}
	surf := key
	if hdr&(1<<7) == 0 {
		slen, se := binary.ReadUvarint(d.r)
		if se != nil || slen > 1<<20 {
			return index.TermOccurrence{}, false, io.ErrUnexpectedEOF
		}
		surf, err = d.readStr(slen)
		if err != nil {
			return index.TermOccurrence{}, false, err
		}
	}
	origin, kind, variant := unpackAnalysisFlags(hdr & 0x1f)
	return index.TermOccurrence{
		ID:        d.docID,
		WordCount: d.words,
		Field:     d.field,
		Term: analysis.Term{
			Key:      key,
			Surface:  surf,
			Position: uint32(pos),
			Weight:   weight,
			Origin:   origin,
			Kind:     kind,
			Variant:  variant,
		},
	}, true, nil
}
