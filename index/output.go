package index

import (
	"bytes"
	"context"
	"crypto/sha256"
	"fmt"
	"sort"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type AssetFile struct {
	Path  string
	Bytes []byte
}

type outputFile struct {
	path  string
	bytes []byte
}

type Output struct {
	head  []byte
	files []outputFile
}

// HeadProfiles derives Head.Profiles from Manifest.Profiles.
func HeadProfiles(profiles []format.ProfileRef) []format.HeadProfile {
	if len(profiles) == 0 {
		return nil
	}
	out := make([]format.HeadProfile, len(profiles))
	for i, p := range profiles {
		out[i] = format.HeadProfile{Name: p.Name, Path: p.Index.Path(), Digest: p.Index.Digest, Size: p.Index.StoredSize}
	}
	return out
}

// NewOutput snapshots a complete public generation and its declared asset files.
func NewOutput(ctx context.Context, generation GenerationResult, client *format.FileRef, assets []AssetFile) (*Output, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	objects := make(map[format.Digest]tree.Object, len(generation.Objects))
	references := make(map[format.Digest][]format.Descriptor, len(generation.Objects))
	for _, object := range generation.Objects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if err := object.Descriptor.Validate(false); err != nil {
			return nil, err
		}
		if _, exists := objects[object.Descriptor.Digest]; exists {
			return nil, invalid(format.CodeDuplicate, "duplicate output object")
		}
		record, err := format.DecodeRecord(object.Stored, object.Descriptor, format.Context{})
		if err != nil {
			return nil, err
		}
		refs, err := PublicReferences(record)
		if err != nil {
			return nil, err
		}
		objects[object.Descriptor.Digest] = object
		references[object.Descriptor.Digest] = refs
	}
	descriptor := generation.ManifestObject.Descriptor
	manifestObject, exists := objects[descriptor.Digest]
	if !exists || descriptor.Kind != format.KindManifest || manifestObject.Descriptor != descriptor || !bytes.Equal(manifestObject.Stored, generation.ManifestObject.Stored) {
		return nil, invalid(format.CodeInvalid, "output does not contain its exact manifest object")
	}
	stored, expected, err := format.Encode(generation.Manifest)
	if err != nil {
		return nil, err
	}
	if expected != descriptor || !bytes.Equal(stored, manifestObject.Stored) {
		return nil, invalid(format.CodeInvalid, "manifest model differs from its output object")
	}
	visited := make(map[format.Digest]bool, len(objects))
	queue := []format.Descriptor{descriptor}
	for len(queue) != 0 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		d := queue[len(queue)-1]
		queue = queue[:len(queue)-1]
		object, exists := objects[d.Digest]
		if !exists || object.Descriptor != d {
			return nil, invalid(format.CodeDescriptor, "output is missing a referenced object")
		}
		if visited[d.Digest] {
			continue
		}
		visited[d.Digest] = true
		queue = append(queue, references[d.Digest]...)
	}
	if len(visited) != len(objects) {
		return nil, invalid(format.CodeInvalid, "output contains unreachable objects")
	}
	declared := make(map[string]format.Asset, len(generation.Manifest.Assets))
	for _, asset := range generation.Manifest.Assets {
		if !strings.HasPrefix(asset.Path, "client/") {
			return nil, invalid(format.CodeInvalid, "output assets must be under client/")
		}
		declared[asset.Path] = asset
	}
	if len(assets) != len(declared) {
		return nil, invalid(format.CodeInvalid, "output assets differ from manifest")
	}
	files := make([]outputFile, 0, len(objects)+len(assets))
	seenAssets := make(map[string]bool, len(assets))
	for _, asset := range assets {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		d, exists := declared[asset.Path]
		if !exists || seenAssets[asset.Path] {
			return nil, invalid(format.CodeInvalid, "undeclared or duplicate output asset")
		}
		hash := sha256.Sum256(asset.Bytes)
		if uint64(len(asset.Bytes)) != uint64(d.Size) || format.Digest(fmt.Sprintf("%x", hash)) != d.Digest {
			return nil, invalid(format.CodeDigest, "output asset bytes differ from manifest")
		}
		seenAssets[asset.Path] = true
		files = append(files, outputFile{path: asset.Path, bytes: bytes.Clone(asset.Bytes)})
	}
	if client != nil {
		asset, exists := declared[client.Path]
		if !exists || asset.Digest != client.Digest || asset.Size != client.Size {
			return nil, invalid(format.CodeInvalid, "head entry differs from manifest assets")
		}
	}
	head, err := format.EncodeHead(format.Head{
		Schema:      format.HeadSchema,
		FormatMajor: format.Major,
		Manifest:    format.FileRef{Path: descriptor.Path(), Digest: descriptor.Digest, Size: descriptor.StoredSize},
		Profiles:    HeadProfiles(generation.Manifest.Profiles),
		Client:      client,
	})
	if err != nil {
		return nil, err
	}
	for _, object := range generation.Objects {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		files = append(files, outputFile{path: object.Descriptor.Path(), bytes: bytes.Clone(object.Stored)})
	}
	sort.Slice(files, func(i, j int) bool {
		left := files[i].path == descriptor.Path()
		right := files[j].path == descriptor.Path()
		if left != right {
			return !left
		}
		return files[i].path < files[j].path
	})
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	return &Output{head: head, files: files}, nil
}

func (output *Output) Write(ctx context.Context, destination string) error {
	return output.write(ctx, destination, nil)
}

// PublicReferences collects immediate child descriptors of a decoded public record.
func PublicReferences(record format.Record) ([]format.Descriptor, error) {
	refs := []format.Descriptor{}
	root := func(r format.Root) {
		for _, entry := range r.Entries {
			refs = append(refs, entry.Child)
		}
	}
	switch value := record.(type) {
	case *format.Manifest:
		for _, profile := range value.Profiles {
			refs = append(refs, profile.Index)
		}
	case *format.ProfileIndex:
		root(value.Filters)
		root(value.Terms)
		root(value.Pages)
		for _, s := range value.Sorts {
			root(s.Root)
		}
	case *format.PageLeaf:
		for _, page := range value.Pages {
			refs = append(refs, page.Fragment())
		}
	case *format.Node:
		if value.Role.LeafKind() == 0 {
			return nil, invalid(format.CodeDescriptor, "unknown tree role in public output")
		}
		root(format.Root(*value))
	case *format.TermLeaf:
		for _, term := range value.Terms {
			if term.Body.Chunked {
				root(term.Body.Root)
			}
		}
	case *format.FilterLeaf:
		for _, membership := range value.Memberships {
			if membership.Body.Chunked {
				root(membership.Body.Root)
			}
		}
	}
	return refs, nil
}
