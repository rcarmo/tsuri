package tree

import (
	"context"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

// Observer reports successful physical fetches and completed leaf encodings.
// Callbacks run synchronously and must be concurrency-safe if a context is shared.
type Observer struct {
	Read  func(format.Role, format.Descriptor)
	Chunk func(format.Role, format.Descriptor)
}

type observerKey struct{}

// Observe attaches an observer to this context without changing its parent.
func Observe(ctx context.Context, observer Observer) context.Context {
	return context.WithValue(ctx, observerKey{}, observer)
}

func workObserver(ctx context.Context) Observer {
	observer, _ := ctx.Value(observerKey{}).(Observer)
	return observer
}

// HasReference routes a known reference at its object level, without reading
// leaf data. A matching digest must also have identical parent metadata.
func HasReference(ctx context.Context, fetch Fetch, c Collection, root format.Root, level uint8, entry format.Entry) (bool, error) {
	if err := ctx.Err(); err != nil {
		return false, err
	}
	if err := checkRoot(c, root); err != nil {
		return false, err
	}
	if level >= format.MaxLevels || entry.Count == 0 || !keyValid(c.Role, entry.Low) || !keyValid(c.Role, entry.High) || format.Compare(entry.Low, entry.High) > 0 {
		return false, fail(format.CodeInvalid, "invalid reference range, count or height")
	}
	if err := entry.Child.Validate(c.Context.Private); err != nil {
		return false, err
	}
	kind := format.KindNode
	if level == 0 {
		kind = c.Role.LeafKind()
	}
	if entry.Child.Kind != kind {
		return false, fail(format.CodeInvalid, "reference kind differs from role or height")
	}
	if root.Level <= level || len(root.Entries) == 0 || format.Compare(entry.Low, root.Entries[0].Low) < 0 || format.Compare(entry.High, root.Entries[len(root.Entries)-1].High) > 0 {
		return false, nil
	}
	cursor, err := seekChunk(newLoader(ctx, fetch, c), root, level, entry.High)
	if err != nil {
		return false, err
	}
	actual, exists := cursor.entry()
	if !exists || actual.Child.Digest != entry.Child.Digest {
		return false, nil
	}
	if !sameEntry(actual, entry) {
		return false, fail(format.CodeInvalid, "shared reference metadata differs")
	}
	return true, nil
}
