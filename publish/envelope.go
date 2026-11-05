// Package publish verifies prepared deltas and controls head-last publication.
package publish

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
	"gitea.local/rcarmo/tsuri/tree"
)

type envelope struct {
	objects        map[format.Digest]tree.Object
	records        map[format.Digest]format.Record
	head           *format.Head
	parentManifest *format.Manifest
	changes        build.ChangeSet
}

func invalid(message string) error {
	return &state.Error{Code: state.CodeInvalidPlan, Message: message}
}

// checkEnvelope validates identities and declarations. Contextual tree and row
// verification must succeed separately before a plan can be published.
func checkEnvelope(ctx context.Context, s *state.Store, p *build.Plan) (envelope, error) {
	result := envelope{objects: map[format.Digest]tree.Object{}, records: map[format.Digest]format.Record{}}
	if err := ctx.Err(); err != nil {
		return result, err
	}
	if s == nil || p == nil {
		return result, invalid("missing store or plan")
	}
	current, err := s.Root(ctx)
	if err != nil {
		return result, err
	}
	if (p.Parent == nil) != (current == nil) {
		return result, invalid("plan parent is not the published snapshot")
	}
	if current != nil {
		data, e := state.EncodePointer(p.Parent.Pointer)
		if e != nil || hash(data) != p.Parent.Digest || p.Parent.Digest != current.Digest {
			return result, invalid("plan parent pointer identity differs")
		}
		raw, e := s.Fetch(ctx, current.Pointer.Manifest)
		if e != nil {
			return result, e
		}
		record, e := format.DecodeRecord(raw, current.Pointer.Manifest, format.Context{})
		if e != nil {
			return result, e
		}
		m, ok := record.(*format.Manifest)
		if !ok || m.Lineage != current.Pointer.Lineage || m.Revision != current.Pointer.Revision || m.Analyser != current.Pointer.Analyser {
			return result, invalid("published manifest identity differs")
		}
		result.parentManifest = m
		if p.ParentManifest == nil {
			return result, invalid("missing parent manifest model")
		}
		if e = manifestBytes(*p.ParentManifest, tree.Object{Descriptor: current.Pointer.Manifest, Stored: raw}); e != nil {
			return result, e
		}
		if _, e = checkedHead(p.ParentHead, current.Pointer.Manifest, current.Pointer.HeadTag, m.Assets); e != nil {
			return result, e
		}
	} else if p.ParentManifest != nil || len(p.ParentHead) != 0 {
		return result, invalid("initial plan declares a parent generation")
	}
	if p.Spooled() {
		if p.Parent != nil {
			return result, invalid("spooled plan requires an initial parent")
		}
		result.changes.Complete = p.Changes.Complete
		index := 0
		err = p.WalkSpooledChanges(ctx, func(actual build.Change) error {
			if index >= len(p.Changes.Changes) {
				return invalid("spooled plan omits input changes")
			}
			declared := p.Changes.Changes[index]
			index++
			if actual.Upsert == nil {
				if declared.Upsert != nil || actual.Remove != declared.Remove {
					return invalid("spooled plan removal differs")
				}
				result.changes.Changes = append(result.changes.Changes, build.Change{Remove: actual.Remove})
				return nil
			}
			if declared.Remove != "" || declared.Upsert == nil || declared.Upsert.SourceKey != actual.Upsert.SourceKey || declared.Upsert.URL != actual.Upsert.URL || declared.Upsert.Title != actual.Upsert.Title {
				return invalid("spooled plan document identity differs")
			}
			doc := &build.Document{SourceKey: actual.Upsert.SourceKey, URL: actual.Upsert.URL, Title: actual.Upsert.Title}
			result.changes.Changes = append(result.changes.Changes, build.Change{Upsert: doc})
			return nil
		})
		if err == nil && index != len(p.Changes.Changes) {
			err = invalid("spooled plan adds input changes")
		}
	} else {
		result.changes, err = build.Normalise(p.Changes)
	}
	if err != nil {
		return result, err
	}
	if len(p.Pointer.Config.Metadata) > 254 {
		return result, invalid("metadata field indices exceed uint8")
	}
	if err = p.Pointer.Validate(false); err != nil {
		return result, invalid("invalid candidate pointer")
	}
	if err = manifestBytes(p.Manifest, p.ManifestObject); err != nil {
		return result, err
	}
	if p.ManifestObject.Descriptor != p.Pointer.Manifest || p.Manifest.Lineage != p.Pointer.Lineage || p.Manifest.Revision != p.Pointer.Revision || p.Manifest.Analyser != p.Pointer.Analyser {
		return result, invalid("candidate manifest and pointer identities differ")
	}
	result.head, err = checkedHead(p.Head, p.Pointer.Manifest, p.Pointer.HeadTag, p.Manifest.Assets)
	if err != nil {
		return result, err
	}
	if p.Unchanged {
		if current == nil {
			return result, invalid("initial plan cannot be unchanged")
		}
		data, e := state.EncodePointer(p.Pointer)
		if e != nil || hash(data) != current.Digest {
			return result, invalid("unchanged pointer differs")
		}
		if len(p.Public)+len(p.Private)+len(p.Released)+len(p.ClientFiles) != 0 {
			return result, invalid("unchanged plan has a writable delta")
		}
		return result, nil
	}
	revision := uint64(0)
	if current != nil {
		revision = current.Pointer.Revision
		if p.Pointer.Lineage != current.Pointer.Lineage {
			return result, invalid("candidate changes lineage")
		}
		if !sameConfig(current.Pointer.Config, p.Pointer.Config) && !p.Changes.Complete {
			return result, invalid("configuration change is incomplete")
		}
	}
	next, e := state.NextRevision(revision)
	if e != nil || p.Pointer.Revision != next {
		return result, invalid("candidate does not follow published revision")
	}
	retained := []state.Generation{}
	if current != nil {
		retained = current.Pointer.Retained
	}
	if !sameRetained(p.Pointer.Retained, retained) {
		return result, invalid("prepared retention differs from published parent")
	}
	manifests := 0
	for index, objects := range [][]tree.Object{p.Public, p.Private} {
		for _, object := range objects {
			if err = ctx.Err(); err != nil {
				return result, err
			}
			d := object.Descriptor
			if _, exists := result.objects[d.Digest]; exists {
				return result, invalid("duplicate object digest")
			}
			record, e := format.DecodeRecord(object.Stored, d, format.Context{Private: true})
			if e != nil {
				return result, invalid("invalid object bytes or descriptor")
			}
			private := d.Kind.Private()
			if n, ok := record.(*format.Node); ok {
				private = n.Role >= format.RoleDocs
			}
			if private != (index == 1) {
				return result, invalid("object is on the wrong public/private side")
			}
			if d.Kind == format.KindManifest {
				manifests++
				if d != p.ManifestObject.Descriptor || !bytes.Equal(object.Stored, p.ManifestObject.Stored) {
					return result, invalid("unexpected manifest upload")
				}
			}
			result.objects[d.Digest] = object
			result.records[d.Digest] = record
		}
	}
	if manifests != 1 {
		return result, invalid("candidate manifest must occur exactly once among uploads")
	}
	for i, d := range p.Released {
		if e = d.Validate(true); e != nil {
			return result, invalid("invalid released descriptor")
		}
		if i > 0 && p.Released[i-1].Digest >= d.Digest {
			return result, invalid("releases are not ordered and unique")
		}
		if _, added := result.objects[d.Digest]; added {
			return result, invalid("object is both added and released")
		}
	}
	if err = checkAssets(result.parentManifest, p); err != nil {
		return result, err
	}
	return result, nil
}

func hash(data []byte) format.Digest { return format.Digest(fmt.Sprintf("%x", sha256.Sum256(data))) }
func manifestBytes(m format.Manifest, object tree.Object) error {
	d := object.Descriptor
	if d.Kind != format.KindManifest || d.StoredSize > 256<<10 {
		return invalid("invalid manifest descriptor or stored size")
	}
	stored, expected, err := format.Encode(m)
	if err != nil || expected != d || !bytes.Equal(stored, object.Stored) {
		return invalid("manifest model differs from canonical stored bytes")
	}
	return nil
}
func checkedHead(raw []byte, d format.Descriptor, tag format.Digest, assets []format.Asset) (*format.Head, error) {
	h, err := format.DecodeHead(raw)
	if err != nil {
		return h, invalid("invalid head bytes")
	}
	canonical, err := format.EncodeHead(*h)
	if err != nil || !bytes.Equal(raw, canonical) || hash(raw) != tag {
		return h, invalid("head bytes or hash are not canonical")
	}
	if h.Manifest.Path != d.Path() || h.Manifest.Digest != d.Digest || h.Manifest.Size != d.StoredSize {
		return h, invalid("head manifest differs from pointer")
	}
	if h.Client != nil {
		found := false
		for _, asset := range assets {
			if asset.Path == h.Client.Path && asset.Digest == h.Client.Digest && asset.Size == h.Client.Size {
				found = true
				break
			}
		}
		if !found {
			return h, invalid("head client is not declared in manifest")
		}
	}
	return h, nil
}
func sameConfig(a, b state.Config) bool {
	return a.FormatMinor == b.FormatMinor && slices.Equal(a.Metadata, b.Metadata)
}
func sameRetained(a, b []state.Generation) bool {
	x, e := json.Marshal(append([]state.Generation{}, a...))
	if e != nil {
		return false
	}
	y, e := json.Marshal(append([]state.Generation{}, b...))
	return e == nil && bytes.Equal(x, y)
}
func checkAssets(parent *format.Manifest, p *build.Plan) error {
	old := map[string]format.Asset{}
	if parent != nil {
		for _, a := range parent.Assets {
			old[a.Path] = a
		}
	}
	required := map[string]format.Asset{}
	for _, a := range p.Manifest.Assets {
		if !strings.HasPrefix(a.Path, "client/") {
			return invalid("asset is outside client namespace")
		}
		if prior, exists := old[a.Path]; exists {
			if prior != a {
				return invalid("published asset path changed bytes")
			}
		} else {
			required[a.Path] = a
		}
	}
	for _, file := range p.ClientFiles {
		a, exists := required[file.Path]
		if !exists || uint64(len(file.Bytes)) != uint64(a.Size) || hash(file.Bytes) != a.Digest {
			return invalid("client file is duplicated undeclared inherited or corrupt")
		}
		delete(required, file.Path)
	}
	if len(required) != 0 {
		return invalid("newly declared client bytes are missing")
	}
	return nil
}
