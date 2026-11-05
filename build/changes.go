// Package build prepares private candidates without remote I/O.
package build

import (
	"crypto/sha256"
	"encoding/hex"
	"sort"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"github.com/fxamacker/cbor/v2"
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

// Normalise selects last winners before validating document payloads. It owns
// all returned mutable data; it does not resolve complete-set implicit removals.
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

func ordered[V any](values map[string]V) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}

func normaliseDocument(doc Document) (Document, error) {
	e := &doc.Extraction
	if doc.SourceKey == "" || doc.URL == "" || strings.ContainsRune(doc.SourceKey, 0) || strings.ContainsRune(doc.URL, 0) || !text(doc.SourceKey, doc.URL, doc.Title, e.SourceKey, e.Profile, e.Language, e.DisplayText) || e.SourceKey != "" && e.SourceKey != doc.SourceKey {
		return Document{}, invalid("invalid document identity or text")
	}
	e.Tokens = append([]analysis.Token{}, e.Tokens...)
	for _, token := range e.Tokens {
		if !text(token.Text, token.Origin) {
			return Document{}, invalid("invalid token text")
		}
	}
	e.Anchors = append([]analysis.Anchor{}, e.Anchors...)
	for _, anchor := range e.Anchors {
		if !text(anchor.ID, anchor.Element, anchor.Text) {
			return Document{}, invalid("invalid anchor text")
		}
	}
	if e.Fields == nil {
		return doc, nil
	}
	fields := &analysis.Fields{Meta: make(map[string]string, len(e.Fields.Meta)), Filters: make(map[string][]string, len(e.Fields.Filters)), Sorts: make(map[string]analysis.SortValue, len(e.Fields.Sorts))}
	for key, value := range e.Fields.Meta {
		if !text(key, value) {
			return Document{}, invalid("invalid metadata text")
		}
		fields.Meta[key] = value
	}
	for key, values := range e.Fields.Filters {
		if !text(key) {
			return Document{}, invalid("invalid filter key")
		}
		copy := append([]string{}, values...)
		for _, value := range copy {
			if !text(value) {
				return Document{}, invalid("invalid filter text")
			}
		}
		sort.Strings(copy)
		unique := copy[:0]
		for _, value := range copy {
			if len(unique) == 0 || unique[len(unique)-1] != value {
				unique = append(unique, value)
			}
		}
		fields.Filters[key] = unique
	}
	for key, value := range e.Fields.Sorts {
		if !text(key, value.Type, value.Value) {
			return Document{}, invalid("invalid sort text")
		}
		fields.Sorts[key] = value
	}
	e.Fields = fields
	return doc, nil
}

// Fingerprints are canonical CBOR arrays, not format object envelopes. The
// immutable encoder is safe for concurrent use; no pooled caller data escapes.
var fingerprintEncoder = func() cbor.EncMode {
	options := cbor.CoreDetEncOptions()
	options.NilContainers = cbor.NilContainerAsEmpty
	encoder, err := options.EncMode()
	if err != nil {
		panic(err)
	}
	return encoder
}()

type fingerprintToken struct {
	_        struct{} `cbor:",toarray"`
	Text     string
	Start    uint32
	End      uint32
	Position uint32
	Weight   uint8
	Origin   string
}

type fingerprintAnchor struct {
	_             struct{} `cbor:",toarray"`
	ID            string
	Element       string
	Text          string
	StartPosition uint32
	EndPosition   uint32
}

type fingerprintMetadata struct {
	_          struct{} `cbor:",toarray"`
	Key, Value string
}

type fingerprintFilter struct {
	_      struct{} `cbor:",toarray"`
	Key    string
	Values []string
}

type fingerprintSort struct {
	_                struct{} `cbor:",toarray"`
	Key, Type, Value string
}

// Fingerprint binds all supplied extraction content without analysing terms.
func Fingerprint(config state.Config, document Document) (format.Digest, error) {
	if err := config.Validate(); err != nil {
		return "", &state.Error{Code: state.CodeInvalidPlan, Message: "invalid fingerprint configuration", Cause: err}
	}
	doc, err := normaliseDocument(document)
	if err != nil {
		return "", err
	}
	e := doc.Extraction
	tokens := make([]fingerprintToken, len(e.Tokens))
	for i, t := range e.Tokens {
		tokens[i] = fingerprintToken{Text: t.Text, Start: t.Start, End: t.End, Position: t.Position, Weight: t.Weight, Origin: t.Origin}
	}
	anchors := make([]fingerprintAnchor, len(e.Anchors))
	for i, a := range e.Anchors {
		anchors[i] = fingerprintAnchor{ID: a.ID, Element: a.Element, Text: a.Text, StartPosition: a.StartPosition, EndPosition: a.EndPosition}
	}
	fields := e.Fields
	if fields == nil {
		fields = &analysis.Fields{}
	}
	metadata := make([]fingerprintMetadata, 0, len(fields.Meta))
	for _, key := range ordered(fields.Meta) {
		metadata = append(metadata, fingerprintMetadata{Key: key, Value: fields.Meta[key]})
	}
	filters := make([]fingerprintFilter, 0, len(fields.Filters))
	for _, key := range ordered(fields.Filters) {
		filters = append(filters, fingerprintFilter{Key: key, Values: fields.Filters[key]})
	}
	sorts := make([]fingerprintSort, 0, len(fields.Sorts))
	for _, key := range ordered(fields.Sorts) {
		value := fields.Sorts[key]
		sorts = append(sorts, fingerprintSort{Key: key, Type: value.Type, Value: value.Value})
	}
	raw, err := fingerprintEncoder.Marshal([]any{format.Analyser, []any{config.FormatMinor, append([]string{}, config.Metadata...)}, doc.URL, doc.Title, []any{e.Profile, e.Language, e.DisplayText, tokens, anchors}, metadata, filters, sorts})
	if err != nil {
		return "", &state.Error{Code: state.CodeInvalidPlan, Message: "cannot encode fingerprint", Cause: err}
	}
	digest := sha256.Sum256(raw)
	return format.Digest(hex.EncodeToString(digest[:])), nil
}
