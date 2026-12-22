package index

import (
	"context"
	"sort"

	"gitea.local/rcarmo/tsuri/analysis"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type GenerationOptions struct {
	Lineage  string
	Revision uint64
	Metadata []string
	Assets   []format.Asset
}

type GenerationResult struct {
	Manifest       format.Manifest
	ManifestObject tree.Object
	ProfileIndexes map[string]format.ProfileIndex
	Objects        []tree.Object
	Contributions  []Contribution
}

// BuildGeneration assembles a complete public closure without filesystem I/O.
func BuildGeneration(ctx context.Context, options GenerationOptions, documents []Document) (GenerationResult, error) {
	if err := ctx.Err(); err != nil {
		return GenerationResult{}, err
	}
	if options.Revision == 0 {
		return GenerationResult{}, invalid(format.CodeInvalid, "generation revision must be non-zero")
	}
	if _, err := fieldNames(options.Metadata); err != nil {
		return GenerationResult{}, err
	}
	manifest := format.Manifest{Lineage: options.Lineage, Revision: options.Revision, Analyser: format.Analyser, Ranking: format.Ranking, Assets: append([]format.Asset{}, options.Assets...), Profiles: []format.ProfileRef{}}
	if err := manifest.Validate(); err != nil {
		return GenerationResult{}, err
	}
	ids := make(map[uint32]struct{}, len(documents))
	urls := make(map[string]struct{}, len(documents))
	groups := make(map[string][]Document)
	for _, doc := range documents {
		if err := ctx.Err(); err != nil {
			return GenerationResult{}, err
		}
		if _, exists := ids[doc.ID]; exists {
			return GenerationResult{}, invalid(format.CodeDuplicate, "duplicate generation document ID")
		}
		if _, exists := urls[doc.URL]; exists {
			return GenerationResult{}, invalid(format.CodeDuplicate, "duplicate live URL")
		}
		ids[doc.ID], urls[doc.URL] = struct{}{}, struct{}{}
		profile := analysis.ProfileFor(doc.Extraction.Language).Name
		groups[profile] = append(groups[profile], doc)
	}
	objects := make(map[format.Digest]tree.Object)
	profileIndexes := make(map[string]format.ProfileIndex, len(groups))
	contributions := []Contribution{}
	sortTypes := make(map[string]uint8)
	for _, name := range mapKeys(groups) {
		profile, err := BuildProfile(ctx, name, options.Metadata, groups[name])
		if err != nil {
			return GenerationResult{}, err
		}
		for _, root := range profile.ProfileIndex.Sorts {
			if kind, exists := sortTypes[root.Field]; exists && kind != root.Type {
				return GenerationResult{}, ErrSortTypeConflict
			}
			sortTypes[root.Field] = root.Type
		}
		manifest.Profiles = append(manifest.Profiles, profile.Ref)
		profileIndexes[name] = profile.ProfileIndex
		contributions = append(contributions, profile.Contributions...)
		for _, object := range profile.Objects {
			objects[object.Descriptor.Digest] = object
		}
	}
	stored, descriptor, err := format.Encode(manifest)
	if err != nil {
		return GenerationResult{}, err
	}
	if descriptor.StoredSize > format.MaxManifestStoredSize {
		return GenerationResult{}, invalid(format.CodeSize, "stored manifest exceeds 1 MiB")
	}
	object := tree.Object{Descriptor: descriptor, Stored: stored}
	objects[descriptor.Digest] = object
	sort.Slice(contributions, func(i, j int) bool { return contributions[i].DocID < contributions[j].DocID })
	result := GenerationResult{Manifest: manifest, ManifestObject: object, ProfileIndexes: profileIndexes, Objects: objectList(objects), Contributions: contributions}
	if err := ctx.Err(); err != nil {
		return GenerationResult{}, err
	}
	return result, nil
}
