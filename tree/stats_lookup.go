package tree

import (
	"context"
	"math"
	"sort"

	"gitea.local/rcarmo/tsuri/format"
)

// StatsLookup caches a bounded number of fully validated statistics chunks.
// It is operation-local and must not be used concurrently. The root and fetched
// immutable objects must not change during its lifetime.
type StatsLookup struct {
	loader *loader
	root   format.Root
	chunks []statsChunk
	next   int
}

type statsChunk struct {
	entry format.Entry
	rows  []format.StatRow
}

const statsLookupChunks = 16

func NewStatsLookup(ctx context.Context, fetch Fetch, c Collection, root format.Root) (*StatsLookup, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if c.Role != format.RoleStats {
		return nil, fail(format.CodeInvalid, "statistics lookup role")
	}
	if err := checkRoot(c, root); err != nil {
		return nil, err
	}
	return &StatsLookup{loader: newLoader(ctx, fetch, c), root: root}, nil
}

// Lookup returns an owned row. Missing IDs and cancellation retain Lookup's semantics.
func (s *StatsLookup) Lookup(ctx context.Context, id uint32) (format.StatRow, bool, error) {
	if err := ctx.Err(); err != nil {
		return format.StatRow{}, false, err
	}
	// Keep both decoded route nodes and the descriptor conflict inventory bounded.
	if len(s.loader.seen) >= 64 {
		s.loader = newLoader(ctx, s.loader.fetch, s.loader.collection)
	} else {
		s.loader.ctx = ctx
	}
	entries := s.root.Entries
	key := format.IDKey(id)
	for level := s.root.Level; level > 0; level-- {
		i := sort.Search(len(entries), func(i int) bool { return format.Compare(entries[i].High, key) >= 0 })
		if i == len(entries) || format.Compare(key, entries[i].Low) < 0 {
			return format.StatRow{}, false, nil
		}
		entry := entries[i]
		if level > 1 {
			var err error
			entries, err = s.loader.node(entry, level-1)
			if err != nil {
				return format.StatRow{}, false, err
			}
			continue
		}
		rows, err := s.rows(entry)
		if err != nil {
			return format.StatRow{}, false, err
		}
		j := sort.Search(len(rows), func(j int) bool { return rows[j].DocDelta >= id })
		if j == len(rows) || rows[j].DocDelta != id {
			return format.StatRow{}, false, nil
		}
		row := rows[j]
		row.Fields = append([]format.FieldWords(nil), row.Fields...)
		return row, true, nil
	}
	return format.StatRow{}, false, nil
}

func (s *StatsLookup) rows(entry format.Entry) ([]format.StatRow, error) {
	for _, chunk := range s.chunks {
		if chunk.entry.Child == entry.Child && sameEntry(chunk.entry, entry) {
			return chunk.rows, nil
		}
	}
	record, err := s.loader.record(entry.Child)
	if err != nil {
		return nil, err
	}
	leaf, ok := record.(*format.StatsLeaf)
	if !ok || len(leaf.Rows) == 0 {
		return nil, fail(format.CodeInvalid, "statistics leaf role")
	}
	rows := make([]format.StatRow, len(leaf.Rows))
	aggregate := make([]uint64, int(s.loader.collection.FieldCount)*2)
	var absolute uint64
	for i, row := range leaf.Rows {
		if err := s.loader.ctx.Err(); err != nil {
			return nil, err
		}
		absolute += uint64(row.DocDelta)
		if absolute > math.MaxUint32 {
			return nil, fail(format.CodeOverflow, "absolute ID")
		}
		row.DocDelta = uint32(absolute)
		for _, field := range row.Fields {
			if uint32(field.Field) >= s.loader.collection.FieldCount {
				return nil, fail(format.CodeInvalid, "statistics field outside manifest")
			}
			count := int(field.Field) * 2
			if aggregate[count] == math.MaxUint64 || uint64(field.Words) > math.MaxUint64-aggregate[count+1] {
				return nil, fail(format.CodeOverflow, "aggregate sum")
			}
			aggregate[count]++
			aggregate[count+1] += uint64(field.Words)
		}
		rows[i] = row
	}
	if uint64(len(rows)) > math.MaxUint32 {
		return nil, fail(format.CodeOverflow, "leaf count")
	}
	summary := format.Entry{Low: format.IDKey(rows[0].DocDelta), High: format.IDKey(rows[len(rows)-1].DocDelta), Child: entry.Child, Count: uint32(len(rows)), Aggregate: aggregate}
	if !sameEntry(summary, entry) {
		return nil, fail(format.CodeInvalid, "leaf range/count/aggregate differs from parent")
	}
	chunk := statsChunk{entry: entry, rows: rows}
	if len(s.chunks) < statsLookupChunks {
		s.chunks = append(s.chunks, chunk)
	} else {
		s.chunks[s.next] = chunk
		s.next = (s.next + 1) % statsLookupChunks
	}
	return rows, nil
}
