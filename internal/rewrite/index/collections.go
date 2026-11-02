package index

import (
	"context"
	"slices"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
	"gitea.local/rcarmo/tsuri/internal/rewrite/tree"
)

func validName(value string) bool {
	return value != "" && utf8.ValidString(value) && !strings.ContainsRune(value, 0)
}

// finishCollection seals a complete emitted closure; callers own its object map.
func finishCollection(ctx context.Context, collection tree.Collection, items []tree.Item, objects map[format.Digest]tree.Object) (tree.Result, error) {
	result, err := tree.Build(ctx, collection, items)
	if err != nil {
		return tree.Result{}, err
	}
	if objects == nil {
		objects = make(map[format.Digest]tree.Object)
	}
	for _, object := range result.Objects {
		objects[object.Descriptor.Digest] = object
	}
	result.Objects = objectList(objects)
	if err := ctx.Err(); err != nil {
		return tree.Result{}, err
	}
	return result, nil
}

func objectList(objects map[format.Digest]tree.Object) []tree.Object {
	digests := make([]format.Digest, 0, len(objects))
	for digest := range objects {
		digests = append(digests, digest)
	}
	slices.Sort(digests)
	result := make([]tree.Object, 0, len(digests))
	for _, digest := range digests {
		result = append(result, objects[digest])
	}
	return result
}
