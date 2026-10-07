package index

import (
	"context"
	"fmt"
	"sort"
	"strconv"

	"gitea.local/rcarmo/tsuri/format"
)

type NumericDirectoryDelta struct {
	Root      format.Descriptor
	Files     map[string][]byte
	NodesRead uint64
}
type NumericObjectSource func(context.Context, format.Descriptor) ([]byte, error)

// UpdateNumericDirectory uses a fixed-depth numeric radix over uint32 IDs.
// A nil changed entry deletes that block; an empty descriptor is an empty tree.
func UpdateNumericDirectory(ctx context.Context, parent format.Descriptor, changes map[uint32]*format.DirEntry, fanout int, source NumericObjectSource) (NumericDirectoryDelta, error) {
	return UpdateNumericColumnDirectory(ctx, parent, changes, fanout, format.KindPostings, source)
}

// UpdateNumericColumnDirectory updates fixed-ID public column paths.
func UpdateNumericColumnDirectory(ctx context.Context, parent format.Descriptor, changes map[uint32]*format.DirEntry, fanout int, kind format.Kind, source NumericObjectSource) (NumericDirectoryDelta, error) {
	out := NumericDirectoryDelta{Files: map[string][]byte{}}
	if (kind != format.KindPostings && kind != format.KindQueryStats && kind != format.KindQueryValues && kind != format.KindFragmentRefs && kind != format.KindSortValues) || fanout < 2 || fanout > 4096 {
		return out, fmt.Errorf("invalid radix fanout")
	}
	fan := uint64(fanout)
	span := fan
	for span < 1<<32 {
		span *= fan
	}
	for id, e := range changes {
		if e != nil && (e.Low != DocKey(id) || e.Kind != kind || e.High < e.Low) {
			return out, fmt.Errorf("invalid changed block")
		}
	}
	var update func(format.Descriptor, uint64, uint64, map[uint32]*format.DirEntry) (format.Descriptor, string, string, error)
	update = func(old format.Descriptor, base, width uint64, delta map[uint32]*format.DirEntry) (format.Descriptor, string, string, error) {
		if err := ctx.Err(); err != nil {
			return format.Descriptor{}, "", "", err
		}
		childWidth := width / fan
		entries := map[uint64]format.DirEntry{}
		if old.Digest != "" {
			if source == nil {
				return format.Descriptor{}, "", "", fmt.Errorf("missing directory source")
			}
			stored, err := source(ctx, old)
			if err != nil {
				return format.Descriptor{}, "", "", err
			}
			r, err := format.DecodeRecord(old, stored)
			if err != nil {
				return format.Descriptor{}, "", "", err
			}
			dir, ok := r.(*format.Directory)
			if !ok {
				return format.Descriptor{}, "", "", fmt.Errorf("parent is not directory")
			}
			out.NodesRead++
			for _, e := range dir.Entries {
				low, err := strconv.ParseUint(e.Low, 10, 32)
				if err != nil || e.Low != DocKey(uint32(low)) {
					return format.Descriptor{}, "", "", fmt.Errorf("invalid numeric low")
				}
				high, err := strconv.ParseUint(e.High, 10, 32)
				if err != nil || e.High != DocKey(uint32(high)) || high < low || low < base || low >= base+width {
					return format.Descriptor{}, "", "", fmt.Errorf("invalid numeric bounds")
				}
				group := (low - base) / childWidth
				if _, exists := entries[group]; exists {
					return format.Descriptor{}, "", "", fmt.Errorf("duplicate radix group")
				}
				if (childWidth == 1 && e.Kind != kind) || (childWidth > 1 && e.Kind != format.KindDirectory) {
					return format.Descriptor{}, "", "", fmt.Errorf("wrong radix depth")
				}
				entries[group] = e
			}
		}
		groups := map[uint64]map[uint32]*format.DirEntry{}
		for id, e := range delta {
			group := (uint64(id) - base) / childWidth
			if groups[group] == nil {
				groups[group] = map[uint32]*format.DirEntry{}
			}
			groups[group][id] = e
		}
		for group, d := range groups {
			if childWidth == 1 {
				for _, e := range d {
					if e == nil {
						delete(entries, group)
					} else {
						entries[group] = *e
					}
				}
				continue
			}
			oldChild := format.Descriptor{}
			if e, ok := entries[group]; ok {
				oldChild = format.Descriptor{Kind: e.Kind, Digest: e.Digest, StoredSize: e.StoredSize, DecodedSize: e.DecodedSize}
			}
			next, low, high, err := update(oldChild, base+group*childWidth, childWidth, d)
			if err != nil {
				return format.Descriptor{}, "", "", err
			}
			if next.Digest == "" {
				delete(entries, group)
			} else {
				entries[group] = format.DirEntry{Low: low, High: high, Kind: next.Kind, Digest: next.Digest, StoredSize: next.StoredSize, DecodedSize: next.DecodedSize}
			}
		}
		if len(entries) == 0 {
			return format.Descriptor{}, "", "", nil
		}
		keys := make([]uint64, 0, len(entries))
		for k := range entries {
			keys = append(keys, k)
		}
		sort.Slice(keys, func(i, j int) bool { return keys[i] < keys[j] })
		list := make([]format.DirEntry, 0, len(keys))
		for _, k := range keys {
			list = append(list, entries[k])
		}
		stored, next, err := format.Encode(&format.Directory{Entries: list})
		if err != nil {
			return format.Descriptor{}, "", "", err
		}
		if next != old {
			out.Files[next.Path()] = stored
		}
		return next, list[0].Low, list[len(list)-1].High, nil
	}
	var err error
	out.Root, _, _, err = update(parent, 0, span, changes)
	return out, err
}
