package search

import (
	"context"
	"reflect"
	"testing"
)

func FuzzRouteRanges(f *testing.F) {
	if testing.Short() {
		f.Skip("full suite")
	}
	base := routedFixture(f)
	f.Add(uint16(5), uint16(601), uint8(0), true)
	f.Add(uint16(311), uint16(1500), uint8(1), false)
	f.Add(uint16(2), uint16(0), uint8(2), true)
	f.Fuzz(func(t *testing.T, a, b uint16, mode uint8, staged bool) {
		source := &metadataFixture{files: base.f.files}
		e, err := Open(context.Background(), source)
		if err != nil {
			t.Fatal(err)
		}
		budget := []int64{-1, 1, 0}[(mode/4)%3]
		e.options.CacheBytes = budget
		source.requests = nil
		fixture := &routeFixture{e: e, f: source, c: base.c, root: base.root, keys: base.keys, records: base.records}
		i, j := int(a)%len(base.keys), int(b)%len(base.keys)
		if i > j {
			i, j = j, i
		}
		var span routeSpan
		switch mode % 4 {
		case 0:
			span = routeSpan{Low: textKey(base.keys[i]), High: textKey(base.keys[i])}
		case 1:
			span = routeSpan{Low: textKey(base.keys[i]), High: textKey(base.keys[j])}
		case 2:
			span = routeSpan{Prefix: []string{"alpha0", "βή", "魚01", "\U0010ffff", "missing", "alpha0399-", ""}[a%7]}
		}
		paths, wantLeaves := oraclePaths(fixture, span)
		var wantKeys []string
		for _, key := range base.keys {
			if spanHas(key, span) {
				wantKeys = append(wantKeys, key)
			}
		}
		q := e.beginRequest()
		r, err := newRoute(context.Background(), q, base.c, base.root, span)
		if err != nil {
			t.Fatal(err)
		}
		keys, leaves := readRoute(t, r, staged)
		if !reflect.DeepEqual(keys, wantKeys) || !reflect.DeepEqual(leaves, wantLeaves) {
			t.Fatalf("range differs from oracle: keys %d/%d leaves %d/%d", len(keys), len(wantKeys), len(leaves), len(wantLeaves))
		}
		var gotPaths []string
		for _, need := range source.requests {
			gotPaths = append(gotPaths, need.Path)
		}
		if !reflect.DeepEqual(gotPaths, paths) {
			t.Fatal("range fetched outside its routes")
		}
		if err = q.finish(context.Background()); err != nil {
			t.Fatal(err)
		}
		assertCacheState(t, e)
		if len(q.routes) != 0 || len(q.seen) != 0 || r.loading != nil || len(r.stack) != 0 {
			t.Fatal("completed route retained operation scratch")
		}
	})
}
