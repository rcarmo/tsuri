package state

import (
	"context"
	"fmt"
	"strings"
)

type KeyRecord struct {
	Key   string
	Value []byte
}

// PrefixRecords reads only an ordered prefix and its ancestor paths.
func (s RecordStore) PrefixRecords(ctx context.Context, root, prefix string) ([]KeyRecord, RecordCost, error) {
	t := s.transaction(ctx)
	if !validRecordRoot(root) || prefix == "" {
		return nil, t.cost, fmt.Errorf("invalid prefix lookup")
	}
	upper := []byte(prefix)
	for len(upper) > 0 && upper[len(upper)-1] == 255 {
		upper = upper[:len(upper)-1]
	}
	if len(upper) > 0 {
		upper[len(upper)-1]++
	}
	end := string(upper)
	out := []KeyRecord{}
	var walk func(string, int) error
	walk = func(r string, depth int) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		if r == "" {
			return nil
		}
		if depth > 128 {
			return fmt.Errorf("record tree too deep")
		}
		n, err := t.load(r)
		if err != nil {
			return err
		}
		if n.Key > prefix {
			if err = walk(n.Left, depth+1); err != nil {
				return err
			}
		}
		if strings.HasPrefix(n.Key, prefix) {
			out = append(out, KeyRecord{Key: n.Key, Value: append([]byte(nil), n.Value...)})
		}
		if end == "" || n.Key < end {
			return walk(n.Right, depth+1)
		}
		return nil
	}
	err := walk(root, 0)
	return out, t.cost, err
}
