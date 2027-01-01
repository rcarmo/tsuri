package format

import (
	"bytes"
	"crypto/sha256"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/rcarmo/tsuri/internal/jsonwire"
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

func appendFileRef(dst []byte, ref FileRef) []byte {
	dst = append(dst, `{"path":`...)
	dst = jsonwire.AppendString(dst, ref.Path)
	dst = append(dst, `,"digest":`...)
	dst = jsonwire.AppendString(dst, string(ref.Digest))
	dst = append(dst, `,"size":`...)
	dst = strconv.AppendUint(dst, uint64(ref.Size), 10)
	return append(dst, '}')
}

// EncodeHead emits the canonical compact JSON representation.
func EncodeHead(head Head) ([]byte, error) {
	if err := head.validate(); err != nil {
		return nil, err
	}
	data := make([]byte, 0, 256)
	data = append(data, `{"schema":`...)
	data = jsonwire.AppendString(data, head.Schema)
	data = append(data, `,"format_major":`...)
	data = strconv.AppendUint(data, uint64(head.FormatMajor), 10)
	data = append(data, `,"manifest":`...)
	data = appendFileRef(data, head.Manifest)
	if len(head.Profiles) > 0 {
		data = append(data, `,"profiles":[`...)
		for i, p := range head.Profiles {
			if i > 0 {
				data = append(data, ',')
			}
			data = append(data, `{"name":`...)
			data = jsonwire.AppendString(data, p.Name)
			data = append(data, `,"path":`...)
			data = jsonwire.AppendString(data, p.Path)
			data = append(data, `,"digest":`...)
			data = jsonwire.AppendString(data, string(p.Digest))
			data = append(data, `,"size":`...)
			data = strconv.AppendUint(data, uint64(p.Size), 10)
			data = append(data, '}')
		}
		data = append(data, ']')
	}
	if head.Client != nil {
		data = append(data, `,"client":`...)
		data = appendFileRef(data, *head.Client)
	}
	data = append(data, '}')
	if len(data) > MaxHeadSize {
		return nil, fail(CodeSize, "head exceeds 4 KiB")
	}
	return data, nil
}

// RestoreHead reconstructs the canonical head selected by a stored digest.
// Supply the profile references in canonical order when the stored head has them.
func RestoreHead(d Descriptor, assets []Asset, tag Digest, profiles ...HeadProfile) ([]byte, error) {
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
	head := Head{
		Schema: HeadSchema, FormatMajor: Major,
		Manifest: FileRef{Path: d.Path(), Digest: d.Digest, Size: d.StoredSize},
		Profiles: slices.Clone(profiles),
	}
	for _, client := range choices {
		head.Client = client
		raw, err := EncodeHead(head)
		if err == nil && Digest(fmt.Sprintf("%x", sha256.Sum256(raw))) == tag {
			return raw, nil
		}
	}
	return nil, fail(CodeDigest, "stored head tag differs from manifest and declared entries")
}

func headObject(raw []byte, required []string, optional []string) (map[string][]byte, error) {
	p := jsonwire.NewParser(raw)
	fields := make(map[string][]byte, len(required)+len(optional))
	err := p.ReadObject(func(key string) error {
		allowed := false
		for _, opt := range optional {
			allowed = allowed || key == opt
		}
		for _, name := range required {
			allowed = allowed || key == name
		}
		if _, exists := fields[key]; exists || !allowed {
			return fail(CodeMalformed, "unknown or duplicate head property %q", key)
		}
		val, e := p.ReadRawValue()
		if e != nil || bytes.Equal(bytes.TrimSpace(val), []byte("null")) {
			return fail(CodeMalformed, "invalid or null head property %q", key)
		}
		fields[key] = val
		return nil
	})
	if err != nil {
		if CodeOf(err) != "" {
			return nil, err
		}
		return nil, fail(CodeMalformed, "head JSON object: %v", err)
	}
	if err := p.EOF(); err != nil {
		return nil, fail(CodeMalformed, "trailing head JSON data")
	}
	for _, name := range required {
		if _, exists := fields[name]; !exists {
			return nil, fail(CodeMalformed, "missing head property %q", name)
		}
	}
	return fields, nil
}

func decodeFileRef(raw []byte) (FileRef, error) {
	sub, err := headObject(raw, []string{"path", "digest", "size"}, nil)
	if err != nil {
		return FileRef{}, err
	}
	pathStr, e1 := parseExactString(sub["path"])
	digestStr, e2 := parseExactString(sub["digest"])
	sz, e3 := parseExactUint32(sub["size"])
	if e1 != nil || e2 != nil || e3 != nil {
		return FileRef{}, fail(CodeMalformed, "head file ref shape")
	}
	return FileRef{Path: pathStr, Digest: Digest(digestStr), Size: sz}, nil
}

func parseExactString(raw []byte) (string, error) {
	p := jsonwire.NewParser(raw)
	s, err := p.ReadString()
	if err != nil {
		return "", err
	}
	return s, p.EOF()
}

func parseExactUint32(raw []byte) (uint32, error) {
	p := jsonwire.NewParser(raw)
	v, err := p.ReadUint32()
	if err != nil {
		return 0, err
	}
	return v, p.EOF()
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
	schema, e1 := parseExactString(fields["schema"])
	major, e2 := parseExactUint32(fields["format_major"])
	if e1 != nil || e2 != nil {
		return nil, fail(CodeMalformed, "head JSON shape")
	}
	manifest, err := decodeFileRef(fields["manifest"])
	if err != nil {
		return nil, err
	}
	var client *FileRef
	if rawClient, exists := fields["client"]; exists {
		cf, e := decodeFileRef(rawClient)
		if e != nil {
			return nil, e
		}
		client = &cf
	}
	var profiles []HeadProfile
	if rawProfiles, exists := fields["profiles"]; exists {
		ap := jsonwire.NewParser(rawProfiles)
		profiles = []HeadProfile{}
		if e := ap.ReadArray(func() error {
			item, ie := ap.ReadRawValue()
			if ie != nil {
				return ie
			}
			sub, se := headObject(item, []string{"name", "path", "digest", "size"}, nil)
			if se != nil {
				return se
			}
			nm, ne1 := parseExactString(sub["name"])
			pt, ne2 := parseExactString(sub["path"])
			dg, ne3 := parseExactString(sub["digest"])
			sz, ne4 := parseExactUint32(sub["size"])
			if ne1 != nil || ne2 != nil || ne3 != nil || ne4 != nil {
				return fail(CodeMalformed, "head profile shape")
			}
			profiles = append(profiles, HeadProfile{Name: nm, Path: pt, Digest: Digest(dg), Size: sz})
			return nil
		}); e != nil {
			if CodeOf(e) != "" {
				return nil, e
			}
			return nil, fail(CodeMalformed, "head profiles array: %v", e)
		}
		if e := ap.EOF(); e != nil {
			return nil, fail(CodeMalformed, "head profiles trailing data")
		}
	}
	head := Head{Schema: schema, FormatMajor: major, Manifest: manifest, Profiles: profiles, Client: client}
	if err := head.validate(); err != nil {
		return nil, err
	}
	return &head, nil
}
