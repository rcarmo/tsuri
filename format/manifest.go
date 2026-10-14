package format

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strings"
)

// Manifest and head schema names.
const (
	ManifestSchema       = "tsuri-manifest-v1"
	ColumnManifestSchema = "tsuri-manifest-v2"
	HotManifestSchema    = "tsuri-manifest-v3"
	QueryManifestSchema  = "tsuri-manifest-v4"
	FieldManifestSchema  = "tsuri-manifest-v5"
	HeadSchema           = "tsuri-head-v1"

	MaxHeadSize     = 4 << 10
	MaxManifestSize = 1 << 20
)

// Manifest describes one complete, immutable index generation.
type Manifest struct {
	Schema    string         `json:"schema"`
	Format    Version        `json:"format"`
	Analyser  string         `json:"analyser"`
	Ranking   string         `json:"ranking"`
	Lineage   string         `json:"lineage"`
	Revision  uint64         `json:"revision"`
	Languages []LanguageRoot `json:"languages"`
	Documents Descriptor     `json:"documents"`
	// Sorts maps each live sort field to its type, "number" or "string"
	// (TSURI-009.17).
	Sorts map[string]string `json:"sorts,omitempty"`
	// Client lists the browser client assets in path order (TSURI-012.3).
	Client []FileRef `json:"client,omitempty"`
}

// Manifest sort types.
const (
	SortNumber = "number"
	SortString = "string"
)

// Version is a format major and minor version.
type Version struct {
	Major uint32 `json:"major"`
	Minor uint32 `json:"minor"`
}

// LanguageRoot holds one language profile's statistics and postings
// directory root.
type LanguageRoot struct {
	Profile    string     `json:"profile"`
	Documents  uint32     `json:"documents"`
	TotalWords uint64     `json:"total_words"`
	Postings   Descriptor `json:"postings"`
	// Filters is the filter directory root, absent when the profile has
	// no filter memberships (TSURI-009.20).
	Filters      *Descriptor           `json:"filters,omitempty"`
	QueryStats   *Descriptor           `json:"query_stats,omitempty"`
	QueryValues  *Descriptor           `json:"query_values,omitempty"`
	FragmentRefs *Descriptor           `json:"fragment_refs,omitempty"`
	SortValues   map[string]Descriptor `json:"sort_values,omitempty"`
	Fields       []FieldRoot           `json:"fields,omitempty"`
}

// FieldRoot binds independent postings and length statistics to a field identity.
type FieldRoot struct {
	Name       string     `json:"name"`
	Documents  uint32     `json:"documents"`
	TotalWords uint64     `json:"total_words"`
	Postings   Descriptor `json:"postings"`
	QueryStats Descriptor `json:"query_stats"`
}

// Head points to the current manifest.
type Head struct {
	Schema      string  `json:"schema"`
	FormatMajor uint32  `json:"format_major"`
	Manifest    FileRef `json:"manifest"`
	// Client names the browser client entry (TSURI-012.3).
	Client *FileRef `json:"client,omitempty"`
}

// FileRef names a file by path, SHA-256 and byte size.
type FileRef struct {
	Path   string `json:"path"`
	Digest string `json:"digest"`
	Size   uint32 `json:"size"`
}

// IsColumnManifest reports schemas with per-profile query/display columns.
func IsColumnManifest(schema string) bool {
	return schema == ColumnManifestSchema || schema == HotManifestSchema || schema == QueryManifestSchema || schema == FieldManifestSchema
}

// HasHotPostings reports schemas that explicitly admit document-block wrappers.
func HasHotPostings(schema string) bool {
	return schema == HotManifestSchema || schema == QueryManifestSchema || schema == FieldManifestSchema
}

// Validate checks the manifest's own fields and descriptor syntax.
func (m *Manifest) Validate() error {
	if m.Schema != ManifestSchema && !IsColumnManifest(m.Schema) {
		return fail(CodeUnsupportedSchema, "manifest schema %q", m.Schema)
	}
	if m.Format.Major != Major {
		return fail(CodeUnsupportedMajor, "manifest format major %d, supported %d", m.Format.Major, Major)
	}
	if m.Analyser == "" || m.Ranking == "" || m.Lineage == "" {
		return fail(CodeInvalid, "manifest without analyser, ranking or lineage")
	}
	columns := IsColumnManifest(m.Schema)
	if columns {
		if m.Documents != (Descriptor{}) || (len(m.Languages) == 0 && m.Schema != FieldManifestSchema) {
			return fail(CodeInvalid, "column manifest has legacy documents or no profiles")
		}
	} else if err := checkDescriptor(m.Documents, KindDirectory); err != nil {
		return err
	}
	for i, l := range m.Languages {
		if l.Profile == "" || (i > 0 && m.Languages[i-1].Profile >= l.Profile) {
			return orderOrDuplicate(i > 0 && m.Languages[i-1].Profile == l.Profile, "language profile %q", l.Profile)
		}
		if l.Documents == 0 {
			return fail(CodeInvalid, "language %q without documents", l.Profile)
		}
		if m.Schema == FieldManifestSchema {
			if l.Postings != (Descriptor{}) {
				return fail(CodeInvalid, "field profile %q has language-level postings", l.Profile)
			}
			if err := validateFieldRoots(l); err != nil {
				return err
			}
		} else if len(l.Fields) != 0 {
			return fail(CodeInvalid, "manifest %q has field roots", m.Schema)
		}
		if !columns || l.Postings != (Descriptor{}) {
			if err := checkDescriptor(l.Postings, KindDirectory); err != nil {
				return err
			}
		}
		if m.Schema == QueryManifestSchema || m.Schema == FieldManifestSchema {
			if l.QueryStats == nil {
				return fail(CodeInvalid, "profile %q lacks query stats root", l.Profile)
			}
			if err := checkDescriptor(*l.QueryStats, KindDirectory); err != nil {
				return err
			}
		} else if l.QueryStats != nil {
			return fail(CodeInvalid, "manifest %q has query stats root", m.Schema)
		}
		if columns {
			if l.QueryValues == nil || l.FragmentRefs == nil {
				return fail(CodeInvalid, "profile %q lacks query or reference roots", l.Profile)
			}
			for _, d := range []Descriptor{*l.QueryValues, *l.FragmentRefs} {
				if err := checkDescriptor(d, KindDirectory); err != nil {
					return err
				}
			}
			for field, d := range l.SortValues {
				if !FieldText(field) || m.Sorts[field] == "" {
					return fail(CodeInvalid, "undeclared sort %q", field)
				}
				if err := checkDescriptor(d, KindDirectory); err != nil {
					return err
				}
			}
		} else if l.QueryValues != nil || l.FragmentRefs != nil || len(l.SortValues) != 0 {
			return fail(CodeInvalid, "legacy manifest has column roots")
		}
		if l.Filters != nil {
			if err := checkDescriptor(*l.Filters, KindDirectory); err != nil {
				return err
			}
		}
	}
	if len(m.Client) > 0 {
		if err := CheckClient(m.Client); err != nil {
			return err
		}
	}
	for f, t := range m.Sorts {
		if !FieldText(f) || (t != SortNumber && t != SortString) {
			return fail(CodeInvalid, "manifest sort %q of type %q", f, t)
		}
	}
	return nil
}

// Language returns the root for profile, if present.
func (m *Manifest) Language(profile string) (LanguageRoot, bool) {
	for _, l := range m.Languages {
		if l.Profile == profile {
			return l, true
		}
	}
	return LanguageRoot{}, false
}

func checkDescriptor(d Descriptor, kind Kind) error {
	if d.Kind != kind || !isDigest(d.Digest) {
		return fail(CodeDescriptor, "descriptor %+v, want kind %d", d, kind)
	}
	if d.StoredSize == 0 || d.StoredSize > MaxStoredSize || d.DecodedSize == 0 || d.DecodedSize > MaxDecodedSize {
		return fail(CodeSize, "descriptor sizes %d/%d", d.StoredSize, d.DecodedSize)
	}
	return nil
}

// EncodeJSON returns v as compact JSON followed by a newline.
func EncodeJSON(v any) ([]byte, error) {
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(v); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

// DecodeHead parses and checks head bytes.
func DecodeHead(b []byte) (Head, error) {
	var h Head
	if len(b) > MaxHeadSize {
		return h, fail(CodeSize, "head of %d bytes", len(b))
	}
	if err := decodeStrictJSON(b, &h); err != nil {
		return h, err
	}
	if h.Schema != HeadSchema {
		return h, fail(CodeUnsupportedSchema, "head schema %q", h.Schema)
	}
	if h.FormatMajor != Major {
		return h, fail(CodeUnsupportedMajor, "head format major %d, supported %d", h.FormatMajor, Major)
	}
	if !isDigest(h.Manifest.Digest) || h.Manifest.Path != ManifestPath(h.Manifest.Digest) || h.Manifest.Size == 0 || h.Manifest.Size > MaxManifestSize {
		return h, fail(CodeDescriptor, "head manifest reference %+v", h.Manifest)
	}
	if h.Client != nil {
		if _, name, _ := clientPath(h.Client.Path); name != ClientEntry {
			return h, fail(CodeDescriptor, "head client %s is not an entry", h.Client.Path)
		}
		if err := checkClientRef(*h.Client); err != nil {
			return h, err
		}
	}
	return h, nil
}

// DecodeManifest verifies b against ref and parses and checks it.
func DecodeManifest(ref FileRef, b []byte) (*Manifest, error) {
	if uint64(len(b)) != uint64(ref.Size) {
		return nil, fail(CodeSize, "manifest of %d bytes, head declares %d", len(b), ref.Size)
	}
	if sum := sha256.Sum256(b); hex.EncodeToString(sum[:]) != ref.Digest {
		return nil, fail(CodeDigest, "manifest does not match %s", ref.Digest)
	}
	var m Manifest
	if err := decodeStrictJSON(b, &m); err != nil {
		return nil, err
	}
	if err := m.Validate(); err != nil {
		return nil, err
	}
	return &m, nil
}

// ManifestPath returns the path of the manifest with the given digest.
func ManifestPath(digest string) string { return "manifests/" + digest + ".json" }

func decodeStrictJSON(b []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(b))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return &Error{Code: CodeMalformed, Msg: "JSON", Err: err}
	}
	if dec.More() || strings.TrimSpace(string(b[dec.InputOffset():])) != "" {
		return fail(CodeMalformed, "data after JSON value")
	}
	return nil
}
