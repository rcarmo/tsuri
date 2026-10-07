package state

import (
	"context"
	"fmt"
	"math"
	"reflect"
	"testing"
)

func TestMembersRangeScaling(t *testing.T) {
	for _, size := range []int{1000, 10000} {
		t.Run(fmt.Sprint(size), func(t *testing.T) {
			ctx := context.Background()
			s := RecordStore{Dir: t.TempDir()}
			route := RecordRoute{Profile: "en", Field: "body", Term: "common"}
			changes := make([]RecordChange, size)
			for i := range changes {
				changes[i] = RecordChange{Key: memberKey(route, uint32(i)), Value: []byte{1}}
			}
			root, _, err := s.Apply(ctx, "", changes)
			if err != nil {
				t.Fatal(err)
			}
			ids, cost, err := s.MembersRange(ctx, root, route, 4, 7)
			if err != nil || !reflect.DeepEqual(ids, []uint32{4, 5, 6, 7}) || cost.NodesRead > 100 {
				t.Fatalf("A-SC045-002 ids=%v cost=%+v %v", ids, cost, err)
			}
			t.Logf("%d common-term members: 4-ID bucket reads %d nodes", size, cost.NodesRead)
		})
	}
}
func TestMembersRangeEdges(t *testing.T) {
	ctx := context.Background()
	s := RecordStore{Dir: t.TempDir()}
	route := RecordRoute{Profile: "en", Field: "body", Term: "edge"}
	root, _, err := s.Apply(ctx, "", []RecordChange{{Key: memberKey(route, math.MaxUint32), Value: []byte{1}}, {Key: memberKey(route, 0), Value: []byte{1}}})
	if err != nil {
		t.Fatal(err)
	}
	ids, _, err := s.MembersRange(ctx, root, route, math.MaxUint32, math.MaxUint32)
	if err != nil || !reflect.DeepEqual(ids, []uint32{math.MaxUint32}) {
		t.Fatalf("max edge %v %v", ids, err)
	}
	if _, _, err = s.MembersRange(ctx, root, route, 2, 1); err == nil {
		t.Fatal("inverted interval accepted")
	}
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if _, _, err = s.MembersRange(cancelled, root, route, 0, 1); err == nil {
		t.Fatal("cancel ignored")
	}
}
