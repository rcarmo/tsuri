package tree

import (
	"context"
	"fmt"
	"math"
	"slices"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
)

type Fetch func(context.Context, format.Descriptor) ([]byte, error)
type Object struct {
	Descriptor format.Descriptor
	Stored     []byte
}
type Result struct {
	Root     format.Root
	Objects  []Object
	Replaced []format.Descriptor
}
type builder struct {
	ctx        context.Context
	collection Collection
	objects    map[format.Digest]Object
	sink       func(Object) error
}

func (b *builder) emit(record format.Record) (format.Descriptor, error) {
	if e := b.ctx.Err(); e != nil {
		return format.Descriptor{}, e
	}
	stored, d, e := format.Encode(record)
	if e != nil {
		return d, e
	}
	if d.Kind == b.collection.Role.LeafKind() {
		if observe := workObserver(b.ctx).Chunk; observe != nil {
			observe(b.collection.Role, d)
		}
	}
	object := Object{Descriptor: d, Stored: stored}
	if b.sink != nil {
		if e := b.sink(object); e != nil {
			return format.Descriptor{}, e
		}
	} else {
		b.objects[d.Digest] = object
	}
	return d, nil
}
func sumAggregates(values [][]uint64) ([]uint64, error) {
	if len(values) == 0 {
		return nil, nil
	}
	width := len(values[0])
	if width == 0 {
		for _, v := range values {
			if len(v) != 0 {
				return nil, fail(format.CodeInvalid, "aggregate widths")
			}
		}
		return nil, nil
	}
	result := make([]uint64, width)
	for _, v := range values {
		if len(v) != width {
			return nil, fail(format.CodeInvalid, "aggregate widths")
		}
		for i, n := range v {
			if n > math.MaxUint64-result[i] {
				return nil, fail(format.CodeOverflow, "aggregate sum")
			}
			result[i] += n
		}
	}
	return result, nil
}
func rowSummary(items []Item, d format.Descriptor) (format.Entry, error) {
	if len(items) == 0 {
		return format.Entry{}, fail(format.CodeInvalid, "empty leaf")
	}
	if uint64(len(items)) > math.MaxUint32 {
		return format.Entry{}, fail(format.CodeOverflow, "leaf count")
	}
	values := make([][]uint64, len(items))
	for i, item := range items {
		values[i] = item.aggregate
	}
	agg, e := sumAggregates(values)
	if e != nil {
		return format.Entry{}, e
	}
	return format.Entry{Low: items[0].key, High: items[len(items)-1].key, Child: d, Count: uint32(len(items)), Aggregate: agg}, nil
}
func nodeSummary(entries []format.Entry, d format.Descriptor) (format.Entry, error) {
	if len(entries) == 0 {
		return format.Entry{}, fail(format.CodeInvalid, "empty node")
	}
	var count uint64
	values := make([][]uint64, len(entries))
	for i, entry := range entries {
		count += uint64(entry.Count)
		values[i] = entry.Aggregate
	}
	if count > math.MaxUint32 {
		return format.Entry{}, fail(format.CodeOverflow, "subtree count")
	}
	agg, e := sumAggregates(values)
	if e != nil {
		return format.Entry{}, e
	}
	return format.Entry{Low: entries[0].Low, High: entries[len(entries)-1].High, Child: d, Count: uint32(count), Aggregate: agg}, nil
}
func serialisableKey(k format.Key) bool {
	switch k.Type {
	case format.TextKeyType, format.IDKeyType:
		return true
	case format.DigestKeyType:
		return k.Digest.Valid()
	}
	return false
}
func sameEntry(a, b format.Entry) bool {
	return a.Child.Digest.Valid() && b.Child.Digest.Valid() && serialisableKey(a.Low) && serialisableKey(a.High) && serialisableKey(b.Low) && serialisableKey(b.High) && format.Compare(a.Low, b.Low) == 0 && format.Compare(a.High, b.High) == 0 && a.Child == b.Child && a.Count == b.Count && slices.Equal(a.Aggregate, b.Aggregate)
}
func sameRoot(a, b format.Root) bool {
	if a.Role != b.Role || a.Level != b.Level || len(a.Entries) != len(b.Entries) {
		return false
	}
	for i := range a.Entries {
		if !sameEntry(a.Entries[i], b.Entries[i]) {
			return false
		}
	}
	return true
}

// rootSize counts the canonical array encoding without serialising routing
// metadata during reads. The codec remains the independent byte oracle.
func rootSize(root format.Root) (int, error) {
	n := uint64(1) + cborHeadSize(uint64(root.Role)) + cborHeadSize(uint64(root.Level)) + cborHeadSize(uint64(len(root.Entries)))
	for _, e := range root.Entries {
		low, err := routingKeySize(e.Low)
		if err != nil {
			return 0, err
		}
		high, err := routingKeySize(e.High)
		if err != nil {
			return 0, err
		}
		if !e.Child.Digest.Valid() {
			return 0, fail(format.CodeDescriptor, "invalid digest")
		}
		// Entry has five fields; its descriptor has four and a 32-byte digest.
		n += 1 + low + high + 1 + cborHeadSize(uint64(e.Child.Kind)) + 34 + cborHeadSize(uint64(e.Child.StoredSize)) + cborHeadSize(uint64(e.Child.DecodedSize)) + cborHeadSize(uint64(e.Count)) + cborHeadSize(uint64(len(e.Aggregate)))
		for _, value := range e.Aggregate {
			n += cborHeadSize(value)
		}
	}
	if n > uint64(^uint(0)>>1) {
		return 0, fail(format.CodeSize, "root encoding exceeds int")
	}
	return int(n), nil
}
func cborHeadSize(n uint64) uint64 {
	switch {
	case n < 24:
		return 1
	case n <= math.MaxUint8:
		return 2
	case n <= math.MaxUint16:
		return 3
	case n <= math.MaxUint32:
		return 5
	default:
		return 9
	}
}
func routingKeySize(key format.Key) (uint64, error) {
	switch key.Type {
	case format.TextKeyType:
		return cborHeadSize(uint64(len(key.Text))) + uint64(len(key.Text)), nil
	case format.IDKeyType:
		return cborHeadSize(uint64(key.ID)), nil
	case format.DigestKeyType:
		if key.Digest.Valid() {
			return 34, nil
		}
		return 0, fail(format.CodeDescriptor, "invalid digest")
	default:
		return 0, fail(format.CodeInvalid, "unknown key type")
	}
}
func (b *builder) leaves(items []Item) ([]format.Entry, error) {
	points := make([]Point, len(items))
	for i, item := range items {
		if e := b.collection.checkItem(item); e != nil {
			return nil, e
		}
		points[i] = Point{Key: item.key, Size: item.EncodedSize()}
	}
	cuts, e := Cuts(b.collection.Role, 0, points)
	if e != nil {
		return nil, e
	}
	var entries []format.Entry
	start := 0
	for _, end := range cuts {
		r, e := b.collection.leaf(items[start:end])
		if e != nil {
			return nil, e
		}
		d, e := b.emit(r)
		if e != nil {
			return nil, e
		}
		entry, e := rowSummary(items[start:end], d)
		if e != nil {
			return nil, e
		}
		entries = append(entries, entry)
		start = end
	}
	return entries, nil
}
func (b *builder) nodes(level uint8, entries []format.Entry) ([]format.Entry, error) {
	points := make([]Point, len(entries))
	for i, entry := range entries {
		raw, e := canonical.Marshal(entry)
		if e != nil {
			return nil, e
		}
		points[i] = Point{Key: entry.High, Size: uint32(len(raw))}
	}
	cuts, e := Cuts(b.collection.Role, level, points)
	if e != nil {
		return nil, e
	}
	var result []format.Entry
	start := 0
	for _, end := range cuts {
		node := format.Node{Role: b.collection.Role, Level: level, Entries: entries[start:end]}
		d, e := b.emit(node)
		if e != nil {
			return nil, e
		}
		entry, e := nodeSummary(node.Entries, d)
		if e != nil {
			return nil, e
		}
		result = append(result, entry)
		start = end
	}
	return result, nil
}
func objectsSorted(objects map[format.Digest]Object) []Object {
	if len(objects) == 0 {
		return nil
	}
	result := make([]Object, 0, len(objects))
	for _, o := range objects {
		result = append(result, o)
	}
	sort.Slice(result, func(i, j int) bool { return result[i].Descriptor.Digest < result[j].Descriptor.Digest })
	return result
}
func (b *builder) finish(level uint8, entries []format.Entry) (format.Root, error) {
	root := format.Root{Role: b.collection.Role, Level: level, Entries: entries}
	if len(entries) == 0 {
		root.Level = 0
		return root, nil
	}
	for {
		size, e := rootSize(root)
		if e != nil {
			return format.Root{}, e
		}
		if size <= RootLimitFor(root.Role) {
			return root, root.Validate()
		}
		if root.Level >= format.MaxLevels-1 {
			return format.Root{}, fail(format.CodeInvalid, "tree exceeds eight layers")
		}
		next, e := b.nodes(root.Level, root.Entries)
		if e != nil {
			return format.Root{}, e
		}
		root.Level++
		root.Entries = next
	}
}
func Build(ctx context.Context, c Collection, items []Item) (Result, error) {
	if e := ctx.Err(); e != nil {
		return Result{}, e
	}
	if e := c.validate(); e != nil {
		return Result{}, e
	}
	b := builder{ctx: ctx, collection: c, objects: map[format.Digest]Object{}}
	entries, e := b.leaves(items)
	if e != nil {
		return Result{}, e
	}
	root, e := b.finish(1, entries)
	if e != nil {
		return Result{}, e
	}
	return Result{Root: root, Objects: objectsSorted(b.objects)}, nil
}

type loader struct {
	ctx        context.Context
	fetch      Fetch
	collection Collection
	seen       map[format.Digest]format.Descriptor
	cache      map[format.Digest]format.Record
}

func newLoader(ctx context.Context, f Fetch, c Collection) *loader {
	return &loader{ctx: ctx, fetch: f, collection: c, seen: map[format.Digest]format.Descriptor{}, cache: map[format.Digest]format.Record{}}
}
func (l *loader) record(d format.Descriptor) (format.Record, error) {
	if e := l.ctx.Err(); e != nil {
		return nil, e
	}
	if old, ok := l.seen[d.Digest]; ok && old != d {
		return nil, fail(format.CodeDescriptor, "conflicting descriptor for %s", d.Digest)
	}
	l.seen[d.Digest] = d
	if r, ok := l.cache[d.Digest]; ok {
		return r, nil
	}
	if l.fetch == nil {
		return nil, fail(format.CodeInvalid, "missing fetcher")
	}
	raw, e := l.fetch(l.ctx, d)
	if e != nil {
		return nil, fmt.Errorf("tree object %s: %w", d.Digest, e)
	}
	if observe := workObserver(l.ctx).Read; observe != nil {
		observe(l.collection.Role, d)
	}
	r, e := format.DecodeRecord(raw, d, l.collection.context())
	if e != nil {
		return nil, e
	}
	// Route nodes may be reused within this operation; decoded leaves are
	// consumed immediately and are not retained by the loader.
	if r.Kind() == format.KindNode {
		l.cache[d.Digest] = r
	}
	return r, nil
}
func (l *loader) rows(entry format.Entry) ([]Item, error) {
	r, e := l.record(entry.Child)
	if e != nil {
		return nil, e
	}
	return checkedRows(l.collection, entry, r)
}
func checkedRows(c Collection, entry format.Entry, r format.Record) ([]Item, error) {
	if r.Kind() != c.Role.LeafKind() {
		return nil, fail(format.CodeInvalid, "leaf role differs")
	}
	rows, e := c.split(r)
	if e != nil {
		return nil, e
	}
	summary, e := rowSummary(rows, entry.Child)
	if e != nil {
		return nil, e
	}
	if !sameEntry(summary, entry) {
		return nil, fail(format.CodeInvalid, "leaf range/count/aggregate differs from parent")
	}
	return rows, nil
}
func (l *loader) node(entry format.Entry, level uint8) ([]format.Entry, error) {
	r, e := l.record(entry.Child)
	if e != nil {
		return nil, e
	}
	return checkedEntries(l.collection, entry, level, r)
}
func checkedEntries(c Collection, entry format.Entry, level uint8, r format.Record) ([]format.Entry, error) {
	node, ok := r.(*format.Node)
	if !ok || node.Role != c.Role || node.Level != level {
		return nil, fail(format.CodeInvalid, "node role or level differs from parent")
	}
	summary, e := nodeSummary(node.Entries, entry.Child)
	if e != nil {
		return nil, e
	}
	if !sameEntry(summary, entry) {
		return nil, fail(format.CodeInvalid, "node range/count/aggregate differs from parent")
	}
	return node.Entries, nil
}
func checkRoot(c Collection, root format.Root) error {
	if e := c.validate(); e != nil {
		return e
	}
	if root.Role != c.Role {
		return fail(format.CodeInvalid, "root role differs")
	}
	if e := root.Validate(); e != nil {
		return e
	}
	if c.Role == format.RoleStats {
		for _, entry := range root.Entries {
			if len(entry.Aggregate) != int(c.FieldCount)*2 {
				return fail(format.CodeInvalid, "root statistics width differs")
			}
		}
	}
	size, e := rootSize(root)
	if e != nil {
		return e
	}
	if size > RootLimitFor(root.Role) {
		return fail(format.CodeInvalid, "root exceeds embedded limit")
	}
	return nil
}
func Lookup(ctx context.Context, fetch Fetch, c Collection, root format.Root, key format.Key) (Item, bool, error) {
	if e := ctx.Err(); e != nil {
		return Item{}, false, e
	}
	if e := checkRoot(c, root); e != nil {
		return Item{}, false, e
	}
	if !keyValid(c.Role, key) {
		return Item{}, false, fail(format.CodeInvalid, "lookup key")
	}
	l := newLoader(ctx, fetch, c)
	entries := root.Entries
	for level := root.Level; level > 0; level-- {
		i := sort.Search(len(entries), func(i int) bool { return format.Compare(entries[i].High, key) >= 0 })
		if i == len(entries) || format.Compare(key, entries[i].Low) < 0 {
			return Item{}, false, nil
		}
		entry := entries[i]
		if level == 1 {
			rows, e := l.rows(entry)
			if e != nil {
				return Item{}, false, e
			}
			j := sort.Search(len(rows), func(j int) bool { return format.Compare(rows[j].key, key) >= 0 })
			if j == len(rows) || format.Compare(rows[j].key, key) != 0 {
				return Item{}, false, nil
			}
			return rows[j], true, nil
		}
		var e error
		entries, e = l.node(entry, level-1)
		if e != nil {
			return Item{}, false, e
		}
	}
	return Item{}, false, nil
}
func Verify(ctx context.Context, fetch Fetch, c Collection, root format.Root) error {
	if e := ctx.Err(); e != nil {
		return e
	}
	if e := checkRoot(c, root); e != nil {
		return e
	}
	l := newLoader(ctx, fetch, c)
	var rows []Item
	var walk func([]format.Entry, uint8) error
	walk = func(entries []format.Entry, level uint8) error {
		for _, entry := range entries {
			if level == 1 {
				r, e := l.rows(entry)
				if e != nil {
					return e
				}
				rows = append(rows, r...)
			} else {
				children, e := l.node(entry, level-1)
				if e != nil {
					return e
				}
				if e = walk(children, level-1); e != nil {
					return e
				}
			}
		}
		return nil
	}
	if e := walk(root.Entries, root.Level); e != nil {
		return e
	}
	rebuilt, e := Build(ctx, c, rows)
	if e != nil {
		return e
	}
	if !sameRoot(root, rebuilt.Root) {
		return fail(format.CodeInvalid, "non-canonical tree shape")
	}
	return nil
}

// LevelOneEntries returns all level-1 leaf entries of root in key order,
// reading only internal routing nodes when root.Level > 1.
func LevelOneEntries(ctx context.Context, fetch Fetch, c Collection, root format.Root) ([]format.Entry, error) {
	if root.Level == 0 || len(root.Entries) == 0 {
		return nil, nil
	}
	if err := checkRoot(c, root); err != nil {
		return nil, err
	}
	if root.Level == 1 {
		return slices.Clone(root.Entries), nil
	}
	l := newLoader(ctx, fetch, c)
	var out []format.Entry
	var walk func([]format.Entry, uint8) error
	walk = func(entries []format.Entry, level uint8) error {
		for _, entry := range entries {
			if level == 1 {
				out = append(out, entry)
				continue
			}
			children, err := l.node(entry, level-1)
			if err != nil {
				return err
			}
			if err := walk(children, level-1); err != nil {
				return err
			}
		}
		return nil
	}
	if err := walk(root.Entries, root.Level); err != nil {
		return nil, err
	}
	return out, nil
}
