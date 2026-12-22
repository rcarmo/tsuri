package format

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"
	"unicode/utf8"
)

const HeadSchema = "tsuri-head-v1"
const MaxHeadSize = 4 << 10
const MaxManifestStoredSize = 1 << 20
const ClientSnapshotLifetime = 10 * time.Minute

type FileRef struct {
	Path   string `json:"path"`
	Digest Digest `json:"digest"`
	Size   uint32 `json:"size"`
}

type HeadProfile struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	Digest Digest `json:"digest"`
	Size   uint32 `json:"size"`
}

func (p HeadProfile) FileRef() FileRef {
	return FileRef{Path: p.Path, Digest: p.Digest, Size: p.Size}
}

type Head struct {
	Schema      string        `json:"schema"`
	FormatMajor uint32        `json:"format_major"`
	Manifest    FileRef       `json:"manifest"`
	Profiles    []HeadProfile `json:"profiles,omitempty"`
	Client      *FileRef      `json:"client,omitempty"`
}

func (head Head) validate() error {
	if head.Schema != HeadSchema {
		return fail(CodeUnsupportedSchema, "head schema %q", head.Schema)
	}
	if head.FormatMajor != Major {
		return fail(CodeUnsupportedMajor, "head format major %d", head.FormatMajor)
	}
	for _, ref := range []*FileRef{&head.Manifest, head.Client} {
		if ref == nil {
			continue
		}
		if !ref.Digest.Valid() {
			return fail(CodeDescriptor, "invalid head file digest")
		}
		if ref.Size == 0 {
			return fail(CodeInvalid, "empty head file")
		}
	}
	if head.Manifest.Size > MaxManifestStoredSize {
		return fail(CodeSize, "stored manifest exceeds 1 MiB")
	}
	if head.Manifest.Path != "manifests/"+string(head.Manifest.Digest)+".cbor.gz" {
		return fail(CodeInvalid, "invalid manifest path")
	}
	prevProf := ""
	for i, p := range head.Profiles {
		if err := order(prevProf, p.Name, i == 0); err != nil {
			return err
		}
		prevProf = p.Name
		if !p.Digest.Valid() {
			return fail(CodeDescriptor, "invalid head profile digest")
		}
		if p.Size == 0 || p.Size > MaxManifestStoredSize {
			return fail(CodeSize, "invalid head profile size")
		}
		if p.Path != "manifests/"+string(p.Digest)+".cbor.gz" {
			return fail(CodeInvalid, "invalid head profile path")
		}
	}
	if head.Client != nil {
		build := strings.TrimSuffix(strings.TrimPrefix(head.Client.Path, "client/"), "/tsuri.js")
		if len(build) != 16 || head.Client.Path != "client/"+build+"/tsuri.js" {
			return fail(CodeInvalid, "invalid client entry path")
		}
		for _, char := range build {
			if !(char >= '0' && char <= '9' || char >= 'a' && char <= 'f') {
				return fail(CodeInvalid, "invalid client build ID")
			}
		}
	}
	return nil
}

// EncodeHead emits the canonical compact JSON representation.
func EncodeHead(head Head) ([]byte, error) {
	if err := head.validate(); err != nil {
		return nil, err
	}
	data, err := json.Marshal(head)
	if err != nil {
		return nil, fail(CodeMalformed, "head JSON: %v", err)
	}
	if len(data) > MaxHeadSize {
		return nil, fail(CodeSize, "head exceeds 4 KiB")
	}
	return data, nil
}

// RestoreHead reconstructs the canonical head selected by a stored digest.
func RestoreHead(d Descriptor, assets []Asset, tag Digest) ([]byte, error) {
	if err := d.Validate(false); err != nil {
		return nil, err
	}
	if d.Kind != KindManifest || !tag.Valid() {
		return nil, fail(CodeDescriptor, "invalid stored head identity")
	}
	choices := []*FileRef{nil}
	for _, asset := range assets {
		choices = append(choices, &FileRef{Path: asset.Path, Digest: asset.Digest, Size: asset.Size})
	}
	for _, client := range choices {
		raw, err := EncodeHead(Head{Schema: HeadSchema, FormatMajor: Major, Manifest: FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize}, Client: client})
		if err == nil && Digest(fmt.Sprintf("%x", sha256.Sum256(raw))) == tag {
			return raw, nil
		}
	}
	return nil, fail(CodeDigest, "stored head tag differs from manifest and declared entries")
}

func headObject(raw []byte, required []string, optional []string) (map[string]json.RawMessage, error) {
	decoder := json.NewDecoder(bytes.NewReader(raw))
	token, err := decoder.Token()
	if err != nil || token != json.Delim('{') {
		return nil, fail(CodeMalformed, "expected a head JSON object")
	}
	fields := make(map[string]json.RawMessage, len(required)+len(optional))
	for decoder.More() {
		token, err := decoder.Token()
		if err != nil {
			return nil, fail(CodeMalformed, "head JSON property: %v", err)
		}
		key, ok := token.(string)
		if !ok {
			return nil, fail(CodeMalformed, "head JSON property is not a string")
		}
		allowed := false
		for _, opt := range optional {
			allowed = allowed || key == opt
		}
		for _, name := range required {
			allowed = allowed || key == name
		}
		if _, exists := fields[key]; exists || !allowed {
			return nil, fail(CodeMalformed, "unknown or duplicate head property %q", key)
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, fail(CodeMalformed, "invalid or null head property %q", key)
		}
		fields[key] = value
	}
	if token, err := decoder.Token(); err != nil || token != json.Delim('}') {
		return nil, fail(CodeMalformed, "incomplete head JSON object")
	}
	if _, err := decoder.Token(); err != io.EOF {
		return nil, fail(CodeMalformed, "trailing head JSON data")
	}
	for _, name := range required {
		if _, exists := fields[name]; !exists {
			return nil, fail(CodeMalformed, "missing head property %q", name)
		}
	}
	return fields, nil
}

// DecodeHead validates bounded JSON without exposing a partial result.
func DecodeHead(data []byte) (*Head, error) {
	if len(data) > MaxHeadSize {
		return nil, fail(CodeSize, "head exceeds 4 KiB")
	}
	if !utf8.Valid(data) {
		return nil, fail(CodeMalformed, "head JSON is not UTF-8")
	}
	fields, err := headObject(data, []string{"schema", "format_major", "manifest"}, []string{"client", "profiles"})
	if err != nil {
		return nil, err
	}
	for _, name := range []string{"manifest", "client"} {
		if raw, exists := fields[name]; exists {
			if _, err := headObject(raw, []string{"path", "digest", "size"}, nil); err != nil {
				return nil, err
			}
		}
	}
	if rawProfiles, exists := fields["profiles"]; exists {
		var items []json.RawMessage
		dec := json.NewDecoder(bytes.NewReader(rawProfiles))
		if err := dec.Decode(&items); err != nil {
			return nil, fail(CodeMalformed, "head profiles array: %v", err)
		}
		for _, item := range items {
			if _, err := headObject(item, []string{"name", "path", "digest", "size"}, nil); err != nil {
				return nil, err
			}
		}
	}
	var head Head
	if err := json.Unmarshal(data, &head); err != nil {
		return nil, fail(CodeMalformed, "head JSON shape: %v", err)
	}
	if err := head.validate(); err != nil {
		return nil, err
	}
	return &head, nil
}
