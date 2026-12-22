package state

import (
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"io"
	"math"
	"os"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
)

const (
	recordsMagic = "TSRC\x03\x00"
	termsMagic   = "TSTM\x03\x00"
)

// CachedDoc stores one live document's metadata and contribution summary in records.bin.
type CachedDoc struct {
	SourceKey   string
	DocID       uint32
	URL         string
	Profile     string
	Fingerprint format.Digest
	Fragment    format.Descriptor
	FieldWords  []format.FieldWords
	Filters     []format.Filter
	Sorts       []format.DocSort
	FieldKeys   []format.FieldKeys
}

func appendString(dst []byte, s string) []byte {
	dst = binary.AppendUvarint(dst, uint64(len(s)))
	return append(dst, s...)
}

func appendDigestBytes(dst []byte, d format.Digest) ([]byte, error) {
	if !d.Valid() {
		return nil, fail(CodeCorruptState, "invalid digest in cache")
	}
	var raw [32]byte
	if _, err := hex.Decode(raw[:], []byte(d)); err != nil {
		return nil, corrupt(err)
	}
	return append(dst, raw[:]...), nil
}

func readString(r *bufio.Reader, scratch *[]byte, maxLen uint64) (string, error) {
	n, err := binary.ReadUvarint(r)
	if err != nil {
		return "", err
	}
	if n > maxLen {
		return "", fail(CodeCorruptState, "cached string exceeds limit")
	}
	if n == 0 {
		return "", nil
	}
	if uint64(cap(*scratch)) < n {
		*scratch = make([]byte, n)
	}
	b := (*scratch)[:n]
	if _, err := io.ReadFull(r, b); err != nil {
		return "", io.ErrUnexpectedEOF
	}
	return string(b), nil
}

func readDigestBytes(r *bufio.Reader) (format.Digest, error) {
	var raw [32]byte
	if _, err := io.ReadFull(r, raw[:]); err != nil {
		return "", io.ErrUnexpectedEOF
	}
	return format.Digest(hex.EncodeToString(raw[:])), nil
}

// EncodeRecords serialises live documents sorted by SourceKey using flate.BestSpeed.
func EncodeRecords(docs []CachedDoc) ([]byte, error) {
	sorted := slices.Clone(docs)
	slices.SortFunc(sorted, func(a, b CachedDoc) int { return strings.Compare(a.SourceKey, b.SourceKey) })
	var out bytes.Buffer
	out.WriteString(recordsMagic)
	zw, err := flate.NewWriter(&out, flate.BestSpeed)
	if err != nil {
		return nil, corrupt(err)
	}
	bw := bufio.NewWriterSize(zw, 128<<10)
	buf := make([]byte, 0, 512)
	buf = binary.AppendUvarint(buf[:0], uint64(len(sorted)))
	if _, err := bw.Write(buf); err != nil {
		return nil, corrupt(err)
	}
	prevKey := ""
	for i, d := range sorted {
		if !keyValid(d.SourceKey) || (i > 0 && sorted[i-1].SourceKey == d.SourceKey) || !keyValid(d.URL) || !keyValid(d.Profile) {
			return nil, fail(CodeCorruptState, "invalid or duplicate cached document identity")
		}
		if err := d.Fragment.Validate(false); err != nil || d.Fragment.Kind != format.KindFragment {
			return nil, fail(CodeCorruptState, "invalid cached fragment descriptor")
		}
		buf = buf[:0]
		shared := 0
		limit := min(len(prevKey), min(len(d.SourceKey), 255))
		for shared < limit && prevKey[shared] == d.SourceKey[shared] {
			shared++
		}
		buf = append(buf, byte(shared))
		buf = appendString(buf, d.SourceKey[shared:])
		prevKey = d.SourceKey

		buf = binary.AppendUvarint(buf, uint64(d.DocID))
		buf = appendString(buf, d.URL)
		buf = appendString(buf, d.Profile)
		var e error
		if buf, e = appendDigestBytes(buf, d.Fingerprint); e != nil {
			return nil, e
		}
		if buf, e = appendDigestBytes(buf, d.Fragment.Digest); e != nil {
			return nil, e
		}
		buf = binary.AppendUvarint(buf, uint64(d.Fragment.StoredSize))
		buf = binary.AppendUvarint(buf, uint64(d.Fragment.DecodedSize))

		buf = binary.AppendUvarint(buf, uint64(len(d.FieldWords)))
		for _, fw := range d.FieldWords {
			buf = append(buf, fw.Field)
			buf = binary.AppendUvarint(buf, uint64(fw.Words))
		}
		buf = binary.AppendUvarint(buf, uint64(len(d.Filters)))
		for _, flt := range d.Filters {
			buf = appendString(buf, flt.Field)
			buf = binary.AppendUvarint(buf, uint64(len(flt.Values)))
			for _, v := range flt.Values {
				buf = appendString(buf, v)
			}
		}
		buf = binary.AppendUvarint(buf, uint64(len(d.Sorts)))
		for _, srt := range d.Sorts {
			buf = appendString(buf, srt.Field)
			buf = append(buf, srt.Type)
			buf = appendString(buf, srt.Value)
		}
		buf = binary.AppendUvarint(buf, uint64(len(d.FieldKeys)))
		for _, fk := range d.FieldKeys {
			buf = appendString(buf, fk.Field)
			buf = binary.AppendUvarint(buf, uint64(len(fk.Keys)))
			prevTerm := ""
			for _, k := range fk.Keys {
				sh := 0
				lim := min(len(prevTerm), min(len(k), 255))
				for sh < lim && prevTerm[sh] == k[sh] {
					sh++
				}
				buf = append(buf, byte(sh))
				buf = appendString(buf, k[sh:])
				prevTerm = k
			}
		}
		if _, err := bw.Write(buf); err != nil {
			return nil, corrupt(err)
		}
	}
	if err := bw.Flush(); err != nil {
		return nil, corrupt(err)
	}
	if err := zw.Close(); err != nil {
		return nil, corrupt(err)
	}
	return out.Bytes(), nil
}

// DecodeRecords parses records.bin into sorted CachedDoc entries.
func DecodeRecords(raw []byte) ([]CachedDoc, error) {
	return DecodeRecordsSelective(raw, func(string) bool { return true })
}

func skipBytes(r *bufio.Reader, n uint64) error {
	for n > 0 {
		step := int(min(n, 65536))
		discarded, err := r.Discard(step)
		n -= uint64(discarded)
		if err != nil {
			return io.ErrUnexpectedEOF
		}
	}
	return nil
}

// DecodeRecordsSelective decodes FieldKeys strings only for documents where wantKeys(sourceKey) is true.
func DecodeRecordsSelective(raw []byte, wantKeys func(string) bool) ([]CachedDoc, error) {
	if len(raw) < len(recordsMagic) || string(raw[:len(recordsMagic)]) != recordsMagic {
		return nil, fail(CodeCorruptState, "invalid record cache header")
	}
	zr := flate.NewReader(bytes.NewReader(raw[len(recordsMagic):]))
	defer zr.Close()
	br := bufio.NewReaderSize(zr, 128<<10)
	count, err := binary.ReadUvarint(br)
	if err != nil || count > 1_000_000 {
		return nil, fail(CodeCorruptState, "invalid record cache count")
	}
	docs := make([]CachedDoc, count)
	var scratch []byte
	prevKey := ""
	for i := range docs {
		shByte, err := br.ReadByte()
		if err != nil {
			return nil, fail(CodeCorruptState, "truncated record cache")
		}
		sh := int(shByte)
		if sh > len(prevKey) {
			return nil, fail(CodeCorruptState, "invalid record key prefix")
		}
		suffix, err := readString(br, &scratch, 1<<16)
		if err != nil {
			return nil, fail(CodeCorruptState, "truncated record key")
		}
		key := prevKey[:sh] + suffix
		if !keyValid(key) || (i > 0 && prevKey >= key) {
			return nil, fail(CodeCorruptState, "unordered or invalid cached source key")
		}
		prevKey = key

		docID, err := binary.ReadUvarint(br)
		if err != nil || docID > math.MaxUint32 {
			return nil, fail(CodeCorruptState, "invalid cached docID")
		}
		url, err := readString(br, &scratch, 1<<16)
		if err != nil || !keyValid(url) {
			return nil, fail(CodeCorruptState, "invalid cached URL")
		}
		prof, err := readString(br, &scratch, 256)
		if err != nil || !keyValid(prof) {
			return nil, fail(CodeCorruptState, "invalid cached profile")
		}
		fp, err := readDigestBytes(br)
		if err != nil {
			return nil, fail(CodeCorruptState, "truncated cached fingerprint")
		}
		fragDigest, err := readDigestBytes(br)
		if err != nil {
			return nil, fail(CodeCorruptState, "truncated cached fragment digest")
		}
		fragStored, err := binary.ReadUvarint(br)
		if err != nil || fragStored == 0 || fragStored > format.MaxStoredSize {
			return nil, fail(CodeCorruptState, "invalid cached fragment stored size")
		}
		fragDecoded, err := binary.ReadUvarint(br)
		if err != nil || fragDecoded == 0 || fragDecoded > format.MaxDecodedSize {
			return nil, fail(CodeCorruptState, "invalid cached fragment decoded size")
		}

		fwCount, err := binary.ReadUvarint(br)
		if err != nil || fwCount > 256 {
			return nil, fail(CodeCorruptState, "invalid cached field words count")
		}
		fws := make([]format.FieldWords, fwCount)
		for j := range fws {
			fldIdx, e := br.ReadByte()
			if e != nil {
				return nil, fail(CodeCorruptState, "truncated cached field index")
			}
			words, e := binary.ReadUvarint(br)
			if e != nil || words > math.MaxUint32 {
				return nil, fail(CodeCorruptState, "invalid cached field words")
			}
			fws[j] = format.FieldWords{Field: fldIdx, Words: uint32(words)}
		}

		fltCount, err := binary.ReadUvarint(br)
		if err != nil || fltCount > 4096 {
			return nil, fail(CodeCorruptState, "invalid cached filter count")
		}
		flts := make([]format.Filter, fltCount)
		for j := range flts {
			fn, e := readString(br, &scratch, 4096)
			if e != nil {
				return nil, fail(CodeCorruptState, "truncated cached filter field")
			}
			vc, e := binary.ReadUvarint(br)
			if e != nil || vc > 65536 {
				return nil, fail(CodeCorruptState, "invalid cached filter value count")
			}
			vals := make([]string, vc)
			for m := range vals {
				vals[m], e = readString(br, &scratch, 65536)
				if e != nil {
					return nil, fail(CodeCorruptState, "truncated cached filter value")
				}
			}
			flts[j] = format.Filter{Field: fn, Values: vals}
		}

		srtCount, err := binary.ReadUvarint(br)
		if err != nil || srtCount > 1024 {
			return nil, fail(CodeCorruptState, "invalid cached sort count")
		}
		srts := make([]format.DocSort, srtCount)
		for j := range srts {
			fn, e := readString(br, &scratch, 4096)
			if e != nil {
				return nil, fail(CodeCorruptState, "truncated cached sort field")
			}
			tp, e := br.ReadByte()
			if e != nil {
				return nil, fail(CodeCorruptState, "truncated cached sort type")
			}
			sv, e := readString(br, &scratch, 65536)
			if e != nil {
				return nil, fail(CodeCorruptState, "truncated cached sort value")
			}
			srts[j] = format.DocSort{Field: fn, Type: tp, Value: sv}
		}

		fkCount, err := binary.ReadUvarint(br)
		if err != nil || fkCount > 256 {
			return nil, fail(CodeCorruptState, "invalid cached field-key group count")
		}
		loadFK := wantKeys == nil || wantKeys(key)
		var fks []format.FieldKeys
		if loadFK {
			fks = make([]format.FieldKeys, fkCount)
		}
		for j := range int(fkCount) {
			fn, e := readString(br, &scratch, 4096)
			if e != nil {
				return nil, fail(CodeCorruptState, "truncated cached field-key name")
			}
			kc, e := binary.ReadUvarint(br)
			if e != nil || kc > 1_000_000 {
				return nil, fail(CodeCorruptState, "invalid cached field-key count")
			}
			if !loadFK {
				for range int(kc) {
					if _, e := br.ReadByte(); e != nil {
						return nil, fail(CodeCorruptState, "truncated cached term prefix")
					}
					slen, e := binary.ReadUvarint(br)
					if e != nil || slen > 1<<16 {
						return nil, fail(CodeCorruptState, "truncated cached term suffix")
					}
					if e := skipBytes(br, slen); e != nil {
						return nil, fail(CodeCorruptState, "truncated cached term suffix")
					}
				}
				continue
			}
			keys := make([]string, kc)
			prevT := ""
			for m := range keys {
				tshB, e := br.ReadByte()
				if e != nil {
					return nil, fail(CodeCorruptState, "truncated cached term prefix")
				}
				tsh := int(tshB)
				if tsh > len(prevT) {
					return nil, fail(CodeCorruptState, "invalid cached term prefix")
				}
				tsuf, e := readString(br, &scratch, 1<<16)
				if e != nil {
					return nil, fail(CodeCorruptState, "truncated cached term suffix")
				}
				prevT = prevT[:tsh] + tsuf
				keys[m] = prevT
			}
			fks[j] = format.FieldKeys{Field: fn, Keys: keys}
		}

		docs[i] = CachedDoc{
			SourceKey:   key,
			DocID:       uint32(docID),
			URL:         url,
			Profile:     prof,
			Fingerprint: fp,
			Fragment: format.Descriptor{
				Kind:        format.KindFragment,
				Digest:      fragDigest,
				StoredSize:  uint32(fragStored),
				DecodedSize: uint32(fragDecoded),
			},
			FieldWords: fws,
			Filters:    flts,
			Sorts:      srts,
			FieldKeys:  fks,
		}
	}
	var extra [1]byte
	if n, err := br.Read(extra[:]); n != 0 || err != io.EOF {
		return nil, fail(CodeCorruptState, "trailing bytes in record cache")
	}
	return docs, nil
}

// CachedTermRow is one entry in terms.bin, ordered by Profile then TermKey(Key, Field).
type CachedTermRow struct {
	Profile string
	Key     string
	Field   string
	RawCBOR []byte // canonical CBOR of format.Term
}

// TermStreamWriter writes sorted CachedTermRow entries compressed with flate.BestSpeed.
type TermStreamWriter struct {
	file     *os.File
	zw       *flate.Writer
	bw       *bufio.Writer
	prevProf string
	prevKey  string
	prevFld  string
	buf      []byte
}

func NewTermStreamWriter(f *os.File) (*TermStreamWriter, error) {
	if _, err := f.WriteString(termsMagic); err != nil {
		return nil, corrupt(err)
	}
	zw, err := flate.NewWriter(f, flate.BestSpeed)
	if err != nil {
		return nil, corrupt(err)
	}
	return &TermStreamWriter{
		file: f,
		zw:   zw,
		bw:   bufio.NewWriterSize(zw, 256<<10),
		buf:  make([]byte, 0, 512),
	}, nil
}

func (w *TermStreamWriter) WriteRow(row CachedTermRow) error {
	sameProf := row.Profile == w.prevProf && w.prevProf != ""
	sameFld := row.Field == w.prevFld && w.prevFld != ""
	var hdr byte = 1 // non-zero record tag
	if sameProf {
		hdr |= 1 << 1
	}
	if sameFld {
		hdr |= 1 << 2
	}
	b := w.buf[:0]
	b = append(b, hdr)
	if !sameProf {
		b = appendString(b, row.Profile)
		w.prevProf = row.Profile
		w.prevKey = ""
	}
	shared := 0
	limit := min(len(w.prevKey), min(len(row.Key), 255))
	for shared < limit && w.prevKey[shared] == row.Key[shared] {
		shared++
	}
	b = append(b, byte(shared))
	b = appendString(b, row.Key[shared:])
	w.prevKey = row.Key
	if !sameFld {
		b = appendString(b, row.Field)
		w.prevFld = row.Field
	}
	b = binary.AppendUvarint(b, uint64(len(row.RawCBOR)))
	w.buf = b
	if _, err := w.bw.Write(b); err != nil {
		return corrupt(err)
	}
	if _, err := w.bw.Write(row.RawCBOR); err != nil {
		return corrupt(err)
	}
	return nil
}

func (w *TermStreamWriter) Finish() error {
	// Zero marker terminates the stream cleanly before flate EOF.
	if err := w.bw.WriteByte(0); err != nil {
		return corrupt(err)
	}
	if err := w.bw.Flush(); err != nil {
		return corrupt(err)
	}
	if err := w.zw.Close(); err != nil {
		return corrupt(err)
	}
	if err := w.file.Sync(); err != nil {
		return corrupt(err)
	}
	return corrupt(w.file.Close())
}

func (w *TermStreamWriter) Abort() error {
	return w.file.Close()
}

// TermStreamReader streams CachedTermRow entries sequentially from terms.bin.
type TermStreamReader struct {
	file     *os.File
	zr       io.ReadCloser
	br       *bufio.Reader
	prevProf string
	prevKey  string
	prevFld  string
	scratch  []byte
	done     bool
}

func NewTermStreamReader(f *os.File) (*TermStreamReader, error) {
	var magic [len(termsMagic)]byte
	if _, err := io.ReadFull(f, magic[:]); err != nil || string(magic[:]) != termsMagic {
		_ = f.Close()
		return nil, fail(CodeCorruptState, "invalid terms cache header")
	}
	zr := flate.NewReader(f)
	return &TermStreamReader{
		file:    f,
		zr:      zr,
		br:      bufio.NewReaderSize(zr, 256<<10),
		scratch: make([]byte, 256),
	}, nil
}

func (r *TermStreamReader) Next() (CachedTermRow, bool, error) {
	if r.done {
		return CachedTermRow{}, false, nil
	}
	hdr, err := r.br.ReadByte()
	if err != nil {
		return CachedTermRow{}, false, fail(CodeCorruptState, "truncated terms cache")
	}
	if hdr == 0 {
		r.done = true
		return CachedTermRow{}, false, nil
	}
	prof := r.prevProf
	if hdr&(1<<1) == 0 {
		prof, err = readString(r.br, &r.scratch, 256)
		if err != nil || !keyValid(prof) {
			return CachedTermRow{}, false, fail(CodeCorruptState, "invalid terms cache profile")
		}
		r.prevProf = prof
		r.prevKey = ""
	}
	shByte, err := r.br.ReadByte()
	if err != nil {
		return CachedTermRow{}, false, fail(CodeCorruptState, "truncated terms cache key")
	}
	sh := int(shByte)
	if sh > len(r.prevKey) {
		return CachedTermRow{}, false, fail(CodeCorruptState, "invalid terms cache prefix")
	}
	suf, err := readString(r.br, &r.scratch, 1<<16)
	if err != nil {
		return CachedTermRow{}, false, fail(CodeCorruptState, "truncated terms cache suffix")
	}
	key := r.prevKey[:sh] + suf
	r.prevKey = key

	fld := r.prevFld
	if hdr&(1<<2) == 0 {
		fld, err = readString(r.br, &r.scratch, 4096)
		if err != nil || !keyValid(fld) {
			return CachedTermRow{}, false, fail(CodeCorruptState, "invalid terms cache field")
		}
		r.prevFld = fld
	}
	rawLen, err := binary.ReadUvarint(r.br)
	if err != nil || rawLen == 0 || rawLen > format.MaxDecodedSize {
		return CachedTermRow{}, false, fail(CodeCorruptState, "invalid terms cache payload size")
	}
	raw := make([]byte, rawLen)
	if _, err := io.ReadFull(r.br, raw); err != nil {
		return CachedTermRow{}, false, fail(CodeCorruptState, "truncated terms cache payload")
	}
	return CachedTermRow{Profile: prof, Key: key, Field: fld, RawCBOR: raw}, true, nil
}

func (r *TermStreamReader) Close() error {
	return errors.Join(r.zr.Close(), r.file.Close())
}
