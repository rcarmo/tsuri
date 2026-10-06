package state

import (
	"fmt"
	"strconv"

	"gitea.local/rcarmo/tsuri/format"
)

func (s *State) checkColumns() error {
	columns := s.QueryStats != nil || s.QueryValues != nil || s.FragmentRefs != nil || s.SortValues != nil
	if !columns {
		return nil
	}
	if s.QueryValues == nil || s.FragmentRefs == nil || len(s.DocValues) != 0 {
		return fail(CodeCorrupt, "partial or mixed column state")
	}
	check := func(pr string, buckets map[uint32]format.DirEntry, kind format.Kind) error {
		if pr == "" || len(buckets) == 0 {
			return fail(CodeCorrupt, "empty column profile %q", pr)
		}
		for b, e := range buckets {
			lo, err := strconv.ParseUint(e.Low, 10, 32)
			hi, errHi := strconv.ParseUint(e.High, 10, 32)
			n := uint64(s.Options.DocsPerLeaf)
			if err != nil || errHi != nil || e.Low != fmt.Sprintf("%010d", lo) || e.High != fmt.Sprintf("%010d", hi) || lo > hi || lo/n != uint64(b) || hi/n != uint64(b) || e.Kind != kind {
				return fail(CodeCorrupt, "profile %s bucket %d invalid column range or kind", pr, b)
			}
			if size, ok := s.Inventory[e.Descriptor().Path()]; !ok || size != e.StoredSize {
				return fail(CodeCorrupt, "profile %s bucket %d column absent from inventory", pr, b)
			}
		}
		return nil
	}
	if s.QueryStats != nil {
		if len(s.QueryStats) != len(s.QueryValues) {
			return fail(CodeCorrupt, "query stats profiles differ")
		}
		for pr := range s.QueryValues {
			if s.QueryStats[pr] == nil {
				return fail(CodeCorrupt, "missing query stats profile %s", pr)
			}
		}
		for pr, bs := range s.QueryStats {
			if err := check(pr, bs, format.KindQueryStats); err != nil {
				return err
			}
		}
	}
	for pr, bs := range s.QueryValues {
		if err := check(pr, bs, format.KindQueryValues); err != nil {
			return err
		}
	}
	for pr, bs := range s.FragmentRefs {
		if err := check(pr, bs, format.KindFragmentRefs); err != nil {
			return err
		}
	}
	for pr, fields := range s.SortValues {
		if len(fields) == 0 {
			return fail(CodeCorrupt, "profile %s empty sort columns", pr)
		}
		for field, bs := range fields {
			if !format.FieldText(field) {
				return fail(CodeCorrupt, "invalid sort field %q", field)
			}
			if err := check(pr, bs, format.KindSortValues); err != nil {
				return err
			}
		}
	}
	return nil
}
