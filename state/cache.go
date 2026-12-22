package state

import (
	"bufio"
	"bytes"
	"compress/flate"
	"encoding/binary"
	"encoding/hex"
	"io"
	"math"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
)

const recordsMagic = "TSRC\x03\x01"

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

	// Compact lazy representation retained when DecodeRecordsSelective skips FieldKeys.
	vocab    *[]string
	packedFK []byte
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

// unpackFieldKeys expands packedFK against vocab into owned FieldKeys slices.
func unpackFieldKeys(vocab []string, packed []byte) ([]format.FieldKeys, error) {
	r := bytes.NewReader(packed)
	fkCount, err := binary.ReadUvarint(r)
	if err != nil || fkCount > 256 {
		return nil, fail(CodeCorruptState, "invalid packed field-key group count")
	}
	out := make([]format.FieldKeys, fkCount)
	for i := range out {
		fnLen, err := binary.ReadUvarint(r)
		if err != nil || fnLen > 4096 {
			return nil, fail(CodeCorruptState, "invalid packed field-key name")
		}
		fnBytes := make([]byte, fnLen)
		if _, err := io.ReadFull(r, fnBytes); err != nil {
			return nil, io.ErrUnexpectedEOF
		}
		kc, err := binary.ReadUvarint(r)
		if err != nil || kc > 1_000_000 {
			return nil, fail(CodeCorruptState, "invalid packed field-key count")
		}
		keys := make([]string, kc)
		var idx uint64
		for m := range keys {
			delta, err := binary.ReadUvarint(r)
			if err != nil {
				return nil, io.ErrUnexpectedEOF
			}
			idx += delta
			if idx >= uint64(len(vocab)) {
				return nil, fail(CodeCorruptState, "packed field-key vocabulary index out of range")
			}
			keys[m] = vocab[idx]
		}
		out[i] = format.FieldKeys{Field: string(fnBytes), Keys: keys}
	}
	return out, nil
}

// markUsedVocab marks every vocabulary index referenced in packed.
func markUsedVocab(packed []byte, used []bool) error {
	r := bytes.NewReader(packed)
	fkCount, err := binary.ReadUvarint(r)
	if err != nil {
		return err
	}
	for range int(fkCount) {
		fnLen, err := binary.ReadUvarint(r)
		if err != nil {
			return err
		}
		if _, err := r.Seek(int64(fnLen), io.SeekCurrent); err != nil {
			return err
		}
		kc, err := binary.ReadUvarint(r)
		if err != nil {
			return err
		}
		var idx uint64
		for range int(kc) {
			delta, err := binary.ReadUvarint(r)
			if err != nil {
				return err
			}
			idx += delta
			if idx >= uint64(len(used)) {
				return fail(CodeCorruptState, "packed field-key vocabulary index out of range")
			}
			used[idx] = true
		}
	}
	return nil
}

// transcodePackedFK rewrites packedFK from oldVocab indices to newVocab indices via oldToNew.
func transcodePackedFK(dst []byte, packed []byte, oldToNew []uint32) ([]byte, error) {
	r := bytes.NewReader(packed)
	fkCount, err := binary.ReadUvarint(r)
	if err != nil {
		return nil, err
	}
	var tmp [16]byte
	inner := make([]byte, 0, len(packed)+16)
	inner = binary.AppendUvarint(inner, fkCount)
	for range int(fkCount) {
		fnLen, err := binary.ReadUvarint(r)
		if err != nil {
			return nil, err
		}
		inner = binary.AppendUvarint(inner, fnLen)
		start := len(inner)
		inner = append(inner, make([]byte, fnLen)...)
		if _, err := io.ReadFull(r, inner[start:]); err != nil {
			return nil, err
		}
		kc, err := binary.ReadUvarint(r)
		if err != nil {
			return nil, err
		}
		inner = binary.AppendUvarint(inner, kc)
		var oldIdx uint64
		var prevNew uint32
		for m := range int(kc) {
			delta, err := binary.ReadUvarint(r)
			if err != nil {
				return nil, err
			}
			oldIdx += delta
			newIdx := oldToNew[oldIdx]
			newDelta := newIdx
			if m > 0 {
				newDelta = newIdx - prevNew
			}
			prevNew = newIdx
			inner = binary.AppendUvarint(inner, uint64(newDelta))
		}
	}
	_ = tmp
	dst = binary.AppendUvarint(dst, uint64(len(inner)))
	return append(dst, inner...), nil
}

// EncodeRecords serialises live documents sorted by SourceKey with a shared term dictionary.
func EncodeRecords(docs []CachedDoc) ([]byte, error) {
	sorted := slices.Clone(docs)
	slices.SortFunc(sorted, func(a, b CachedDoc) int { return strings.Compare(a.SourceKey, b.SourceKey) })

	// 1. Build sorted unique term vocabulary across all documents.
	usedByVocab := map[*[]string][]bool{}
	var extraTerms []string
	for i := range sorted {
		d := &sorted[i]
		if d.FieldKeys == nil && d.vocab != nil && len(d.packedFK) > 0 {
			used := usedByVocab[d.vocab]
			if used == nil {
				used = make([]bool, len(*d.vocab))
				usedByVocab[d.vocab] = used
			}
			if err := markUsedVocab(d.packedFK, used); err != nil {
				return nil, corrupt(err)
			}
		} else {
			for _, fk := range d.FieldKeys {
				extraTerms = append(extraTerms, fk.Keys...)
			}
		}
	}
	if len(extraTerms) > 1 {
		slices.Sort(extraTerms)
		extraTerms = slices.Compact(extraTerms)
	}
	var vocab []string
	if len(usedByVocab) == 1 && len(extraTerms) == 0 {
		for vp, used := range usedByVocab {
			old := *vp
			vocab = make([]string, 0, len(old))
			for idx, ok := range used {
				if ok {
					vocab = append(vocab, old[idx])
				}
			}
		}
	} else {
		vocab = slices.Clone(extraTerms)
		for vp, used := range usedByVocab {
			old := *vp
			for idx, ok := range used {
				if ok {
					vocab = append(vocab, old[idx])
				}
			}
		}
		if len(vocab) > 1 {
			slices.Sort(vocab)
			vocab = slices.Compact(vocab)
		}
	}

	// Precompute O(1) remap tables for any reused vocabularies.
	remaps := map[*[]string][]uint32{}
	for vp, used := range usedByVocab {
		old := *vp
		remap := make([]uint32, len(old))
		vIdx := 0
		for oldIdx, ok := range used {
			if !ok {
				continue
			}
			target := old[oldIdx]
			for vIdx < len(vocab) && vocab[vIdx] < target {
				vIdx++
			}
			remap[oldIdx] = uint32(vIdx)
		}
		remaps[vp] = remap
	}

	var out bytes.Buffer
	out.WriteString(recordsMagic)
	zw, err := flate.NewWriter(&out, 4)
	if err != nil {
		return nil, corrupt(err)
	}
	bw := bufio.NewWriterSize(zw, 256<<10)
	buf := make([]byte, 0, 1024)

	// Write vocabulary header: count + front-coded sorted terms.
	buf = binary.AppendUvarint(buf[:0], uint64(len(vocab)))
	if _, err := bw.Write(buf); err != nil {
		return nil, corrupt(err)
	}
	prevTerm := ""
	for _, term := range vocab {
		buf = buf[:0]
		sh := 0
		lim := min(len(prevTerm), min(len(term), 255))
		for sh < lim && prevTerm[sh] == term[sh] {
			sh++
		}
		buf = append(buf, byte(sh))
		buf = appendString(buf, term[sh:])
		prevTerm = term
		if _, err := bw.Write(buf); err != nil {
			return nil, corrupt(err)
		}
	}

	// Write document count and rows.
	buf = binary.AppendUvarint(buf[:0], uint64(len(sorted)))
	if _, err := bw.Write(buf); err != nil {
		return nil, corrupt(err)
	}
	fkInner := make([]byte, 0, 512)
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

		if d.FieldKeys == nil && d.vocab != nil && len(d.packedFK) > 0 {
			buf, e = transcodePackedFK(buf, d.packedFK, remaps[d.vocab])
			if e != nil {
				return nil, corrupt(e)
			}
		} else {
			fkInner = binary.AppendUvarint(fkInner[:0], uint64(len(d.FieldKeys)))
			for _, fk := range d.FieldKeys {
				fkInner = appendString(fkInner, fk.Field)
				fkInner = binary.AppendUvarint(fkInner, uint64(len(fk.Keys)))
				var prevIdx uint32
				for m, k := range fk.Keys {
					idx, ok := slices.BinarySearch(vocab, k)
					if !ok {
						return nil, fail(CodeCorruptState, "missing term key in vocabulary")
					}
					delta := uint32(idx)
					if m > 0 {
						if uint32(idx) < prevIdx {
							return nil, fail(CodeCorruptState, "unordered document FieldKeys")
						}
						delta = uint32(idx) - prevIdx
					}
					prevIdx = uint32(idx)
					fkInner = binary.AppendUvarint(fkInner, uint64(delta))
				}
			}
			buf = binary.AppendUvarint(buf, uint64(len(fkInner)))
			buf = append(buf, fkInner...)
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

// DecodeRecords parses records.bin into sorted CachedDoc entries with expanded FieldKeys.
func DecodeRecords(raw []byte) ([]CachedDoc, error) {
	return DecodeRecordsSelective(raw, func(string) bool { return true })
}

// DecodeRecordsLight skips reading FieldKeys payloads completely (for fast no-op checks).
func DecodeRecordsLight(raw []byte) ([]CachedDoc, error) {
	return decodeRecords(raw, nil, false)
}

// DecodeRecordsSelective expands FieldKeys only where wantKeys(sourceKey) is true,
// retaining compact packedFK bytes on unchanged documents so EncodeRecords can
// re-emit them without allocating per-document string slices.
func DecodeRecordsSelective(raw []byte, wantKeys func(string) bool) ([]CachedDoc, error) {
	return decodeRecords(raw, wantKeys, true)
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

func decodeRecords(raw []byte, wantKeys func(string) bool, retainPacked bool) ([]CachedDoc, error) {
	if len(raw) < len(recordsMagic) || string(raw[:len(recordsMagic)]) != recordsMagic {
		return nil, fail(CodeCorruptState, "invalid record cache header")
	}
	zr := flate.NewReader(bytes.NewReader(raw[len(recordsMagic):]))
	defer zr.Close()
	br := bufio.NewReaderSize(zr, 256<<10)

	vocabCount, err := binary.ReadUvarint(br)
	if err != nil || vocabCount > 10_000_000 {
		return nil, fail(CodeCorruptState, "invalid record vocabulary count")
	}
	needVocab := retainPacked || wantKeys != nil
	var vocab []string
	var scratch []byte
	if needVocab {
		vocab = make([]string, vocabCount)
		// Pack all vocabulary UTF-8 bytes into pages to avoid 200k tiny heap objects.
		var arena []byte
		prevT := ""
		for i := range vocab {
			shB, e := br.ReadByte()
			if e != nil {
				return nil, fail(CodeCorruptState, "truncated record vocabulary")
			}
			sh := int(shB)
			if sh > len(prevT) {
				return nil, fail(CodeCorruptState, "invalid record vocabulary prefix")
			}
			slen, e := binary.ReadUvarint(br)
			if e != nil || slen > 1<<16 {
				return nil, fail(CodeCorruptState, "invalid record vocabulary suffix")
			}
			total := sh + int(slen)
			if cap(arena)-len(arena) < total {
				arena = make([]byte, 0, max(total, 256<<10))
			}
			start := len(arena)
			arena = arena[:start+total]
			copy(arena[start:], prevT[:sh])
			if _, e := io.ReadFull(br, arena[start+sh:]); e != nil {
				return nil, fail(CodeCorruptState, "truncated record vocabulary suffix")
			}
			prevT = string(arena[start : start+total])
			vocab[i] = prevT
		}
	} else {
		for range int(vocabCount) {
			if _, e := br.ReadByte(); e != nil {
				return nil, fail(CodeCorruptState, "truncated record vocabulary")
			}
			slen, e := binary.ReadUvarint(br)
			if e != nil || slen > 1<<16 {
				return nil, fail(CodeCorruptState, "invalid record vocabulary suffix")
			}
			if e := skipBytes(br, slen); e != nil {
				return nil, fail(CodeCorruptState, "truncated record vocabulary suffix")
			}
		}
	}
	vocabPtr := &vocab

	count, err := binary.ReadUvarint(br)
	if err != nil || count > 1_000_000 {
		return nil, fail(CodeCorruptState, "invalid record cache count")
	}
	docs := make([]CachedDoc, count)
	var packedArena []byte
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

		fkBytesLen, err := binary.ReadUvarint(br)
		if err != nil || fkBytesLen > 16<<20 {
			return nil, fail(CodeCorruptState, "invalid cached field-key payload size")
		}
		var fks []format.FieldKeys
		var docPacked []byte
		var docVocab *[]string
		expand := wantKeys != nil && wantKeys(key)
		if expand || retainPacked {
			n := int(fkBytesLen)
			if cap(packedArena)-len(packedArena) < n {
				packedArena = make([]byte, 0, max(n, 256<<10))
			}
			start := len(packedArena)
			packedArena = packedArena[:start+n]
			docPacked = packedArena[start : start+n : start+n]
			if _, e := io.ReadFull(br, docPacked); e != nil {
				return nil, fail(CodeCorruptState, "truncated cached field-key payload")
			}
			if expand {
				fks, err = unpackFieldKeys(vocab, docPacked)
				if err != nil {
					return nil, err
				}
				docPacked = nil
			} else {
				docVocab = vocabPtr
			}
		} else {
			if e := skipBytes(br, fkBytesLen); e != nil {
				return nil, fail(CodeCorruptState, "truncated cached field-key payload")
			}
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
			vocab:      docVocab,
			packedFK:   docPacked,
		}
	}
	var extra [1]byte
	if n, err := br.Read(extra[:]); n != 0 || err != io.EOF {
		return nil, fail(CodeCorruptState, "trailing bytes in record cache")
	}
	return docs, nil
}
