package index

import (
	"context"
	"fmt"
	"sort"
	"strings"
	"unicode/utf8"

	"gitea.local/rcarmo/tsuri/format"
)

func lexicalCommon(a, b string) string {
	n := len(a)
	if len(b) < n {
		n = len(b)
	}
	i := 0
	for i < n && a[i] == b[i] {
		i++
	}
	return a[:i]
}

// UpdateLexicalDirectory uses compressed byte prefixes, encoded as ordinary
// public directories with actual key bounds. Unary directory paths collapse.
func UpdateLexicalDirectory(ctx context.Context, parent format.Descriptor, changes map[string]*format.Descriptor, source NumericObjectSource) (NumericDirectoryDelta, error) {
	return UpdateLexicalLeafDirectory(ctx, parent, changes, format.KindPostingsRoot, source)
}

// UpdateLexicalLeafDirectory also supports existing filter-value leaves.
func UpdateLexicalLeafDirectory(ctx context.Context, parent format.Descriptor, changes map[string]*format.Descriptor, kind format.Kind, source NumericObjectSource) (NumericDirectoryDelta, error) {
	out := NumericDirectoryDelta{Files: map[string][]byte{}}
	if kind != format.KindPostingsRoot && kind != format.KindFilters {
		return out, fmt.Errorf("invalid lexical leaf kind")
	}
	for key, d := range changes {
		if key == "" || len(key) > 512 || !utf8.ValidString(key) || (kind == format.KindPostingsRoot && strings.ContainsRune(key, 0)) || (d != nil && d.Kind != kind) {
			return out, fmt.Errorf("invalid lexical change")
		}
	}
	var update func(format.Descriptor, map[string]*format.Descriptor, int) (format.Descriptor, string, string, error)
	update = func(old format.Descriptor, delta map[string]*format.Descriptor, depth int) (format.Descriptor, string, string, error) {
		if err := ctx.Err(); err != nil {
			return format.Descriptor{}, "", "", err
		}
		if depth > 16 {
			return format.Descriptor{}, "", "", fmt.Errorf("lexical branching exceeds reader depth")
		}
		var prior []format.DirEntry
		prefix := ""
		hasPrefix := false
		include := func(k string) {
			if !hasPrefix {
				prefix = k
				hasPrefix = true
			} else {
				prefix = lexicalCommon(prefix, k)
			}
		}
		if old.Digest != "" {
			if source == nil {
				return format.Descriptor{}, "", "", fmt.Errorf("missing lexical source")
			}
			b, e := source(ctx, old)
			if e != nil {
				return format.Descriptor{}, "", "", e
			}
			r, e := format.DecodeRecord(old, b)
			if e != nil {
				return format.Descriptor{}, "", "", e
			}
			dir, ok := r.(*format.Directory)
			if !ok {
				return format.Descriptor{}, "", "", fmt.Errorf("lexical parent not directory")
			}
			out.NodesRead++
			prior = dir.Entries
			for _, entry := range prior {
				if len(entry.Low) > 512 || len(entry.High) > 512 || (entry.Kind != format.KindDirectory && entry.Kind != kind) || (entry.Kind == kind && entry.Low != entry.High) {
					return format.Descriptor{}, "", "", fmt.Errorf("invalid compressed lexical entry")
				}
				include(entry.Low)
				include(entry.High)
			}
		}
		oldPrefix := prefix
		for key, d := range delta {
			if d != nil {
				include(key)
			}
		}
		if !hasPrefix {
			return format.Descriptor{}, "", "", nil
		}
		group := func(key string) int {
			if key == prefix {
				return -1
			}
			return int(key[len(prefix)])
		}
		entries := map[int]format.DirEntry{}
		if len(prior) > 0 && len(prefix) < len(oldPrefix) {
			entries[group(prior[0].Low)] = format.DirEntry{Low: prior[0].Low, High: prior[len(prior)-1].High, Kind: old.Kind, Digest: old.Digest, StoredSize: old.StoredSize, DecodedSize: old.DecodedSize}
		} else {
			for _, entry := range prior {
				g := group(entry.Low)
				if group(entry.High) != g || (g == -1 && entry.Kind != kind) {
					return format.Descriptor{}, "", "", fmt.Errorf("invalid compressed branch")
				}
				if _, exists := entries[g]; exists {
					return format.Descriptor{}, "", "", fmt.Errorf("duplicate compressed branch")
				}
				entries[g] = entry
			}
		}
		groups := map[int]map[string]*format.Descriptor{}
		for key, d := range delta {
			if !strings.HasPrefix(key, prefix) {
				if d == nil {
					continue
				}
				return format.Descriptor{}, "", "", fmt.Errorf("invalid changed prefix")
			}
			g := group(key)
			if groups[g] == nil {
				groups[g] = map[string]*format.Descriptor{}
			}
			groups[g][key] = d
		}
		for g, deltas := range groups {
			if g == -1 {
				d := deltas[prefix]
				if d == nil {
					delete(entries, g)
				} else {
					entries[g] = format.DirEntry{Low: prefix, High: prefix, Kind: d.Kind, Digest: d.Digest, StoredSize: d.StoredSize, DecodedSize: d.DecodedSize}
				}
				continue
			}
			oldChild := format.Descriptor{}
			if e, ok := entries[g]; ok {
				if e.Kind == kind { // Turn a terminal into a child directory before splitting it.
					b, d, err := format.Encode(&format.Directory{Entries: []format.DirEntry{e}})
					if err != nil {
						return format.Descriptor{}, "", "", err
					}
					out.Files[d.Path()] = b
					oldChild = d
				} else {
					oldChild = e.Descriptor()
				}
			}
			childSource := source
			source = func(ctx context.Context, d format.Descriptor) ([]byte, error) {
				if b, ok := out.Files[d.Path()]; ok {
					return b, nil
				}
				if childSource == nil {
					return nil, fmt.Errorf("missing source")
				}
				return childSource(ctx, d)
			}
			next, low, high, e := update(oldChild, deltas, depth+1)
			source = childSource
			if e != nil {
				return format.Descriptor{}, "", "", e
			}
			if next.Digest == "" {
				delete(entries, g)
			} else {
				entries[g] = format.DirEntry{Low: low, High: high, Kind: next.Kind, Digest: next.Digest, StoredSize: next.StoredSize, DecodedSize: next.DecodedSize}
			}
		}
		if len(entries) == 0 {
			return format.Descriptor{}, "", "", nil
		}
		keys := make([]int, 0, len(entries))
		for k := range entries {
			keys = append(keys, k)
		}
		sort.Ints(keys)
		list := make([]format.DirEntry, 0, len(keys))
		for _, k := range keys {
			list = append(list, entries[k])
		}
		if len(list) == 1 && list[0].Kind == format.KindDirectory {
			return list[0].Descriptor(), list[0].Low, list[0].High, nil
		}
		b, next, e := format.Encode(&format.Directory{Entries: list})
		if e != nil {
			return format.Descriptor{}, "", "", e
		}
		if next != old {
			out.Files[next.Path()] = b
		}
		return next, list[0].Low, list[len(list)-1].High, nil
	}
	var err error
	out.Root, _, _, err = update(parent, changes, 0)
	return out, err
}
