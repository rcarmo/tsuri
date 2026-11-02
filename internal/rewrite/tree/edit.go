package tree

import (
	"context"
	"sort"

	"gitea.local/rcarmo/tsuri/internal/rewrite/format"
)

// A nil Item deletes the key. An upsert must carry precisely the same key.
type Mutation struct {
	Key  format.Key
	Item *Item
}
type levelItem struct {
	key   format.Key
	size  uint32
	row   Item
	entry format.Entry
}
type change struct {
	key  format.Key
	item *levelItem
}

func rowLevelItem(row Item) levelItem {
	return levelItem{key: row.key, size: uint32(len(row.data)), row: row}
}
func entryLevelItem(entry format.Entry) (levelItem, error) {
	raw, e := canonical.Marshal(entry)
	if e != nil {
		return levelItem{}, e
	}
	return levelItem{key: entry.High, size: uint32(len(raw)), entry: entry}, nil
}
func entrySequence(entries []format.Entry) ([]levelItem, error) {
	items := make([]levelItem, len(entries))
	for i, entry := range entries {
		item, e := entryLevelItem(entry)
		if e != nil {
			return nil, e
		}
		items[i] = item
	}
	return items, nil
}
func mergeChanges(old []levelItem, changes []change) []levelItem {
	result := make([]levelItem, 0, len(old)+len(changes))
	i, j := 0, 0
	for i < len(old) || j < len(changes) {
		if j == len(changes) {
			result = append(result, old[i:]...)
			break
		}
		cmp := 1
		if i < len(old) {
			cmp = format.Compare(old[i].key, changes[j].key)
		}
		if cmp < 0 {
			result = append(result, old[i])
			i++
			continue
		}
		if cmp == 0 {
			i++
		}
		if changes[j].item != nil {
			result = append(result, *changes[j].item)
		}
		j++
	}
	return result
}
func changeEnd(changes []change, key format.Key) int {
	return sort.Search(len(changes), func(i int) bool { return format.Compare(changes[i].key, key) > 0 })
}
func pointsFor(items []levelItem) []Point {
	points := make([]Point, len(items))
	for i, item := range items {
		points[i] = Point{Key: item.key, Size: item.size}
	}
	return points
}
func loadLevel(l *loader, entry format.Entry, level uint8) ([]levelItem, error) {
	if level == 0 {
		rows, e := l.rows(entry)
		if e != nil {
			return nil, e
		}
		items := make([]levelItem, len(rows))
		for i, row := range rows {
			items[i] = rowLevelItem(row)
		}
		return items, nil
	}
	entries, e := l.node(entry, level)
	if e != nil {
		return nil, e
	}
	return entrySequence(entries)
}
func (b *builder) packLevel(level uint8, items []levelItem) ([]format.Entry, error) {
	cuts, e := Cuts(b.collection.Role, level, pointsFor(items))
	if e != nil {
		return nil, e
	}
	var entries []format.Entry
	start := 0
	for _, end := range cuts {
		var record format.Record
		if level == 0 {
			rows := make([]Item, end-start)
			for i := range rows {
				rows[i] = items[start+i].row
			}
			record, e = b.collection.leaf(rows)
			if e != nil {
				return nil, e
			}
			d, e := b.emit(record)
			if e != nil {
				return nil, e
			}
			entry, e := rowSummary(rows, d)
			if e != nil {
				return nil, e
			}
			entries = append(entries, entry)
		} else {
			children := make([]format.Entry, end-start)
			for i := range children {
				children[i] = items[start+i].entry
			}
			record = format.Node{Role: b.collection.Role, Level: level, Entries: children}
			d, e := b.emit(record)
			if e != nil {
				return nil, e
			}
			entry, e := nodeSummary(children, d)
			if e != nil {
				return nil, e
			}
			entries = append(entries, entry)
		}
		start = end
	}
	return entries, nil
}
func entryChanges(old, next []format.Entry) ([]change, error) {
	result := map[string]change{}
	keyString := func(k format.Key) string { raw, _ := k.MarshalCBOR(); return string(raw) }
	previous := map[string]format.Entry{}
	for _, entry := range old {
		k := keyString(entry.High)
		result[k] = change{key: entry.High}
		previous[k] = entry
	}
	for _, entry := range next {
		k := keyString(entry.High)
		if old, ok := previous[k]; ok && sameEntry(old, entry) {
			delete(result, k)
			continue
		}
		item, e := entryLevelItem(entry)
		if e != nil {
			return nil, e
		}
		result[k] = change{key: entry.High, item: &item}
	}
	sorted := make([]change, 0, len(result))
	for _, ch := range result {
		sorted = append(sorted, ch)
	}
	sort.Slice(sorted, func(i, j int) bool { return format.Compare(sorted[i].key, sorted[j].key) < 0 })
	return sorted, nil
}

// editLevel keeps only the affected windows. A surviving old boundary can end
// a window only when the next edit's predecessor lies strictly after it.
func (b *builder) editLevel(l *loader, root format.Root, level uint8, changes []change) ([]change, error) {
	var result []change
	for len(changes) > 0 {
		cursor, e := seekChunk(l, root, level, changes[0].key)
		if e != nil {
			return nil, e
		}
		previous := cursor.clone()
		if ok, e := previous.move(-1); e != nil {
			return nil, e
		} else if ok {
			cursor = previous
		}
		var references []format.Entry
		var collected []levelItem
		for {
			reference, ok := cursor.entry()
			if !ok {
				return nil, fail(format.CodeInvalid, "empty edit cursor")
			}
			rows, e := loadLevel(l, reference, level)
			if e != nil {
				return nil, e
			}
			references = append(references, reference)
			collected = append(collected, rows...)
			nextCursor := cursor.clone()
			more, e := nextCursor.move(1)
			if e != nil {
				return nil, e
			}
			included := len(changes)
			if more {
				included = changeEnd(changes, reference.High)
			}
			merged := mergeChanges(collected, changes[:included])
			cuts, e := Cuts(b.collection.Role, level, pointsFor(merged))
			if e != nil {
				return nil, e
			}
			matchedEnd, matchedRef, consumed := -1, -1, 0
			for _, end := range cuts {
				if more && end == len(merged) {
					continue
				} // EOF alone is not a surviving cut.
				high := merged[end-1].key
				if format.Compare(high, changes[0].key) < 0 {
					continue
				}
				index := sort.Search(len(references), func(i int) bool { return format.Compare(references[i].High, high) >= 0 })
				if index == len(references) || format.Compare(references[index].High, high) != 0 {
					continue
				}
				applied := changeEnd(changes, high)
				if applied < len(changes) {
					var following format.Entry
					var exists bool
					if index+1 < len(references) {
						following, exists = references[index+1], true
					} else {
						following, exists = nextCursor.entry()
					}
					if !exists || format.Compare(changes[applied].key, following.High) <= 0 {
						continue
					}
				}
				matchedEnd, matchedRef, consumed = end, index, applied
				break
			}
			if matchedEnd >= 0 || !more {
				if matchedEnd < 0 {
					matchedEnd, matchedRef, consumed = len(merged), len(references)-1, len(changes)
				}
				emitted, e := b.packLevel(level, merged[:matchedEnd])
				if e != nil {
					return nil, e
				}
				updates, e := entryChanges(references[:matchedRef+1], emitted)
				if e != nil {
					return nil, e
				}
				result = append(result, updates...)
				changes = changes[consumed:]
				break
			}
			cursor = nextCursor
		}
	}
	return result, nil
}
func cloneRoot(root format.Root) format.Root {
	copy := root
	copy.Entries = append([]format.Entry(nil), root.Entries...)
	for i := range copy.Entries {
		copy.Entries[i].Aggregate = append([]uint64(nil), root.Entries[i].Aggregate...)
	}
	return copy
}
func (b *builder) collapse(l *loader, root format.Root) (format.Root, error) {
	for root.Level > 1 {
		var children []format.Entry
		fits := true
		for _, entry := range root.Entries {
			entries, e := l.node(entry, root.Level-1)
			if e != nil {
				return format.Root{}, e
			}
			children = append(children, entries...)
			size, e := rootSize(format.Root{Role: root.Role, Level: root.Level - 1, Entries: children})
			if e != nil {
				return format.Root{}, e
			}
			if size > RootLimit {
				fits = false
				break
			}
		}
		if !fits {
			break
		}
		root.Level--
		root.Entries = children
	}
	return root, nil
}
func Edit(ctx context.Context, fetch Fetch, c Collection, root format.Root, mutations []Mutation) (Result, error) {
	if e := ctx.Err(); e != nil {
		return Result{}, e
	}
	if e := checkRoot(c, root); e != nil {
		return Result{}, e
	}
	if len(mutations) == 0 {
		return Result{Root: cloneRoot(root)}, nil
	}
	changes := make([]change, len(mutations))
	for i, m := range mutations {
		if !keyValid(c.Role, m.Key) {
			return Result{}, fail(format.CodeInvalid, "mutation key")
		}
		if i > 0 {
			cmp := format.Compare(mutations[i-1].Key, m.Key)
			if cmp == 0 {
				return Result{}, fail(format.CodeDuplicate, "duplicate mutation")
			}
			if cmp > 0 {
				return Result{}, fail(format.CodeOrder, "unordered mutations")
			}
		}
		changes[i].key = m.Key
		if m.Item != nil {
			if m.Item.role != c.Role || format.Compare(m.Key, m.Item.key) != 0 {
				return Result{}, fail(format.CodeInvalid, "mutation row/key differs")
			}
			if e := c.checkItem(*m.Item); e != nil {
				return Result{}, e
			}
			item := rowLevelItem(*m.Item)
			changes[i].item = &item
		}
	}
	if root.Level == 0 {
		var items []Item
		for _, ch := range changes {
			if ch.item != nil {
				items = append(items, ch.item.row)
			}
		}
		return Build(ctx, c, items)
	}
	b := builder{ctx: ctx, collection: c, objects: map[format.Digest]Object{}}
	overlay := func(ctx context.Context, d format.Descriptor) ([]byte, error) {
		if o, ok := b.objects[d.Digest]; ok {
			return o.Stored, nil
		}
		if fetch == nil {
			return nil, fail(format.CodeInvalid, "missing fetcher")
		}
		return fetch(ctx, d)
	}
	l := newLoader(ctx, overlay, c)
	var e error
	for level := uint8(0); level < root.Level; level++ {
		changes, e = b.editLevel(l, root, level, changes)
		if e != nil {
			return Result{}, e
		}
		if len(changes) == 0 {
			return Result{Root: cloneRoot(root)}, nil
		}
	}
	oldEntries, e := entrySequence(root.Entries)
	if e != nil {
		return Result{}, e
	}
	merged := mergeChanges(oldEntries, changes)
	entries := make([]format.Entry, len(merged))
	for i, item := range merged {
		entries[i] = item.entry
	}
	next, e := b.finish(root.Level, entries)
	if e != nil {
		return Result{}, e
	}
	next, e = b.collapse(l, next)
	if e != nil {
		return Result{}, e
	}
	delta, e := Diff(ctx, overlay, c, root, next)
	if e != nil {
		return Result{}, e
	}
	objects := make(map[format.Digest]Object, len(delta.Added))
	for _, d := range delta.Added {
		object, ok := b.objects[d.Digest]
		if !ok {
			return Result{}, fail(format.CodeInvalid, "missing emitted object")
		}
		objects[d.Digest] = object
	}
	return Result{Root: cloneRoot(next), Objects: objectsSorted(objects), Replaced: delta.Removed}, nil
}
