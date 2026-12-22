// Package build prepares candidate generations from the private record cache.
package build

import (
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"hash"
	"math"
	"slices"
	"sort"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

// Document is an upsert; metadata, filters and sorts are in Extraction.Fields.
type Document struct {
	SourceKey  string
	URL        string
	Title      string
	Extraction analysis.Extraction
}

// Change contains exactly one upsert or removal.
type Change struct {
	Upsert *Document
	Remove string
}

// ChangeSet preserves caller ordering until Normalise applies last-wins rules.
type ChangeSet struct {
	Changes  []Change
	Complete bool
}

func invalid(message string) error {
	return &state.Error{Code: state.CodeInvalidPlan, Message: message}
}

func text(values ...string) bool {
	for _, value := range values {
		if !utf8.ValidString(value) {
			return false
		}
	}
	return true
}

func ordered[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func checkDocumentValid(doc Document) error {
	e := &doc.Extraction
	if doc.SourceKey == "" || doc.URL == "" || strings.ContainsRune(doc.SourceKey, 0) || strings.ContainsRune(doc.URL, 0) || !text(doc.SourceKey, doc.URL, doc.Title, e.SourceKey, e.Profile, e.Language, e.DisplayText) || (e.SourceKey != "" && e.SourceKey != doc.SourceKey) {
		return invalid("invalid document identity or text")
	}
	for _, token := range e.Tokens {
		if !text(token.Text, token.Origin) {
			return invalid("invalid token text")
		}
	}
	for _, anchor := range e.Anchors {
		if !text(anchor.ID, anchor.Element, anchor.Text) {
			return invalid("invalid anchor text")
		}
	}
	if e.Fields == nil {
		return nil
	}
	for key, value := range e.Fields.Meta {
		if !text(key, value) {
			return invalid("invalid metadata text")
		}
	}
	for key, values := range e.Fields.Filters {
		if !text(key) {
			return invalid("invalid filter key")
		}
		for _, value := range values {
			if !text(value) {
				return invalid("invalid filter text")
			}
		}
	}
	for key, value := range e.Fields.Sorts {
		if !text(key, value.Type, value.Value) {
			return invalid("invalid sort text")
		}
	}
	return nil
}

func normaliseDocument(doc Document) (Document, error) {
	if err := checkDocumentValid(doc); err != nil {
		return Document{}, err
	}
	e := &doc.Extraction
	e.Tokens = append([]analysis.Token{}, e.Tokens...)
	e.Anchors = append([]analysis.Anchor{}, e.Anchors...)
	if e.Fields == nil {
		return doc, nil
	}
	fields := &analysis.Fields{
		Meta:    make(map[string]string, len(e.Fields.Meta)),
		Filters: make(map[string][]string, len(e.Fields.Filters)),
		Sorts:   make(map[string]analysis.SortValue, len(e.Fields.Sorts)),
	}
	for key, value := range e.Fields.Meta {
		fields.Meta[key] = value
	}
	for key, values := range e.Fields.Filters {
		copied := append([]string{}, values...)
		sort.Strings(copied)
		copied = slices.Compact(copied)
		fields.Filters[key] = copied
	}
	for key, value := range e.Fields.Sorts {
		fields.Sorts[key] = value
	}
	e.Fields = fields
	return doc, nil
}

// Normalise selects last winners and returns owned canonical documents.
func Normalise(input ChangeSet) (ChangeSet, error) {
	winners := make(map[string]Change, len(input.Changes))
	for _, change := range input.Changes {
		if (change.Upsert == nil) == (change.Remove == "") {
			return ChangeSet{}, invalid("change must contain exactly one upsert or removal")
		}
		key := change.Remove
		if change.Upsert != nil {
			key = change.Upsert.SourceKey
		}
		if key == "" || !text(key) || strings.ContainsRune(key, 0) {
			return ChangeSet{}, invalid("invalid source key")
		}
		winners[key] = change
	}
	keys := ordered(winners)
	result := ChangeSet{Complete: input.Complete, Changes: make([]Change, 0, len(keys))}
	urls := make(map[string]struct{}, len(keys))
	for _, key := range keys {
		change := winners[key]
		if change.Upsert != nil {
			doc, err := normaliseDocument(*change.Upsert)
			if err != nil {
				return ChangeSet{}, err
			}
			if _, exists := urls[doc.URL]; exists {
				return ChangeSet{}, invalid("upserts have duplicate live URLs")
			}
			urls[doc.URL] = struct{}{}
			change.Upsert = &doc
		}
		result.Changes = append(result.Changes, change)
	}
	return result, nil
}

type cborHasher struct {
	h   hash.Hash
	buf [256]byte
	pos int
}

func (w *cborHasher) flush() {
	if w.pos > 0 {
		_, _ = w.h.Write(w.buf[:w.pos])
		w.pos = 0
	}
}

func (w *cborHasher) writeByte(b byte) {
	if w.pos == len(w.buf) {
		w.flush()
	}
	w.buf[w.pos] = b
	w.pos++
}

func (w *cborHasher) head(major byte, n uint64) {
	if n < 24 {
		w.writeByte(major<<5 | byte(n))
		return
	}
	if w.pos+9 > len(w.buf) {
		w.flush()
	}
	switch {
	case n <= math.MaxUint8:
		w.buf[w.pos], w.buf[w.pos+1] = major<<5|24, byte(n)
		w.pos += 2
	case n <= math.MaxUint16:
		w.buf[w.pos] = major<<5 | 25
		binary.BigEndian.PutUint16(w.buf[w.pos+1:w.pos+3], uint16(n))
		w.pos += 3
	case n <= math.MaxUint32:
		w.buf[w.pos] = major<<5 | 26
		binary.BigEndian.PutUint32(w.buf[w.pos+1:w.pos+5], uint32(n))
		w.pos += 5
	default:
		w.buf[w.pos] = major<<5 | 27
		binary.BigEndian.PutUint64(w.buf[w.pos+1:w.pos+9], n)
		w.pos += 9
	}
}

func (w *cborHasher) uint(n uint64) { w.head(0, n) }
func (w *cborHasher) array(n int)   { w.head(4, uint64(n)) }
func (w *cborHasher) str(s string) {
	w.head(3, uint64(len(s)))
	if len(s) <= len(w.buf)-w.pos {
		w.pos += copy(w.buf[w.pos:], s)
		return
	}
	w.flush()
	if len(s) <= len(w.buf) {
		w.pos += copy(w.buf[:], s)
		return
	}
	_, _ = w.h.Write([]byte(s))
}

// Fingerprint computes the canonical CBOR SHA-256 without copying token arrays.
func Fingerprint(config state.Config, doc Document) (format.Digest, error) {
	if err := config.Validate(); err != nil {
		return "", &state.Error{Code: state.CodeInvalidPlan, Message: "invalid fingerprint configuration", Cause: err}
	}
	if err := checkDocumentValid(doc); err != nil {
		return "", err
	}
	e := &doc.Extraction
	w := cborHasher{h: sha256.New()}
	w.array(8)
	w.str(format.Analyser)
	w.array(2)
	w.uint(uint64(config.FormatMinor))
	w.array(len(config.Metadata))
	for _, m := range config.Metadata {
		w.str(m)
	}
	w.str(doc.URL)
	w.str(doc.Title)

	w.array(5)
	w.str(e.Profile)
	w.str(e.Language)
	w.str(e.DisplayText)
	w.array(len(e.Tokens))
	for i := range e.Tokens {
		t := &e.Tokens[i]
		w.array(6)
		w.str(t.Text)
		w.uint(uint64(t.Start))
		w.uint(uint64(t.End))
		w.uint(uint64(t.Position))
		w.uint(uint64(t.Weight))
		w.str(t.Origin)
	}
	w.array(len(e.Anchors))
	for i := range e.Anchors {
		a := &e.Anchors[i]
		w.array(5)
		w.str(a.ID)
		w.str(a.Element)
		w.str(a.Text)
		w.uint(uint64(a.StartPosition))
		w.uint(uint64(a.EndPosition))
	}

	if e.Fields == nil {
		w.array(0)
		w.array(0)
		w.array(0)
	} else {
		metaKeys := ordered(e.Fields.Meta)
		w.array(len(metaKeys))
		for _, k := range metaKeys {
			w.array(2)
			w.str(k)
			w.str(e.Fields.Meta[k])
		}
		fltKeys := ordered(e.Fields.Filters)
		w.array(len(fltKeys))
		var valBuf []string
		for _, k := range fltKeys {
			vals := e.Fields.Filters[k]
			valBuf = append(valBuf[:0], vals...)
			sort.Strings(valBuf)
			valBuf = slices.Compact(valBuf)
			w.array(2)
			w.str(k)
			w.array(len(valBuf))
			for _, v := range valBuf {
				w.str(v)
			}
		}
		sortKeys := ordered(e.Fields.Sorts)
		w.array(len(sortKeys))
		for _, k := range sortKeys {
			sv := e.Fields.Sorts[k]
			w.array(3)
			w.str(k)
			w.str(sv.Type)
			w.str(sv.Value)
		}
	}
	w.flush()
	var sum [32]byte
	w.h.Sum(sum[:0])
	return format.Digest(hex.EncodeToString(sum[:])), nil
}
