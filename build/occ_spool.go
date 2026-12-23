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

func appendFieldOccurrencesBinary(dst []byte, docID uint32, field uint8, a analysis.Analysis) []byte {
	if len(a.Terms) == 0 {
		return dst
	}
	dst = append(dst, 1) // block tag
	dst = binary.AppendUvarint(dst, uint64(docID))
	dst = binary.AppendUvarint(dst, uint64(a.WordCount))
	dst = append(dst, field)
	dst = binary.AppendUvarint(dst, uint64(len(a.Terms)))
	for _, t := range a.Terms {
		hdr := packAnalysisFlags(t)
		sameSurf := t.Surface == t.Key
		if sameSurf {
			hdr |= 1 << 7
		}
		dst = append(dst, hdr, t.Weight)
		dst = binary.AppendUvarint(dst, uint64(t.Position))
		dst = binary.AppendUvarint(dst, uint64(len(t.Key)))
		dst = append(dst, t.Key...)
		if !sameSurf {
			dst = binary.AppendUvarint(dst, uint64(len(t.Surface)))
			dst = append(dst, t.Surface...)
		}
	}
	return dst
}

type fieldOccurrencesReader struct {
	r         *bufio.Reader
	docID     uint32
	words     uint32
	field     uint8
	remaining uint64
	scratch   []byte
	intern    [512]string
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
	var h uint32 = 2166136261
	for _, c := range b {
		h ^= uint32(c)
		h *= 16777619
	}
	slot := h & 511
	if cached := d.intern[slot]; len(cached) == len(b) && cached == string(b) {
		return cached, nil
	}
	s := string(b)
	d.intern[slot] = s
	return s, nil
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
		fld, e3 := d.r.ReadByte()
		cnt, e4 := binary.ReadUvarint(d.r)
		if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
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
