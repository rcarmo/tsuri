package querydriver

import (
	"bytes"
	"fmt"
	"reflect"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type fieldReuseObservation struct {
	parent, full, delta         tree.Result
	beforeInput, afterInput     []byte
	beforeObjects, afterObjects map[string][]byte
	postings                    []format.Posting
	reused                      int
}

func fieldReuseObjects(objects []tree.Object) (map[format.Digest]tree.Object, error) {
	result := map[format.Digest]tree.Object{}
	for _, obj := range objects {
		if _, ok := result[obj.Descriptor.Digest]; ok {
			return nil, fmt.Errorf("duplicate object")
		}
		result[obj.Descriptor.Digest] = obj
	}
	return result, nil
}

func checkFieldReuse(o fieldReuseObservation) error {
	fail := func(message string) error { return fmt.Errorf("A-SC029-049 %s", message) }
	if len(o.beforeInput) == 0 || !bytes.Equal(o.beforeInput, o.afterInput) || len(o.beforeObjects) == 0 || !reflect.DeepEqual(o.beforeObjects, o.afterObjects) {
		return fail("caller or parent bytes changed")
	}
	if !reflect.DeepEqual(o.delta.Root, o.full.Root) {
		return fail("edited terms root differs from full build")
	}
	before, err := fieldReuseObjects(o.parent.Objects)
	if err != nil {
		return fail(err.Error())
	}
	after, err := fieldReuseObjects(o.full.Objects)
	if err != nil {
		return fail(err.Error())
	}
	actual, err := fieldReuseObjects(o.delta.Objects)
	if err != nil {
		return fail(err.Error())
	}
	added := map[format.Digest]tree.Object{}
	removed := map[format.Digest]format.Descriptor{}
	reused := 0
	for digest, obj := range after {
		prior, ok := before[digest]
		if !ok {
			added[digest] = obj
			continue
		}
		if prior.Descriptor != obj.Descriptor || !bytes.Equal(prior.Stored, obj.Stored) {
			return fail("reused descriptor bytes differ")
		}
		if obj.Descriptor.Kind == format.KindPostingChunk {
			reused++
		}
	}
	for digest, obj := range before {
		if _, ok := after[digest]; !ok {
			removed[digest] = obj.Descriptor
		}
	}
	if !reflect.DeepEqual(added, actual) || len(added) == 0 {
		return fail("emitted delta differs from exact new closure")
	}
	releases := map[format.Digest]format.Descriptor{}
	for _, d := range o.delta.Replaced {
		if _, ok := releases[d.Digest]; ok {
			return fail("duplicate release")
		}
		releases[d.Digest] = d
	}
	if !reflect.DeepEqual(removed, releases) || len(removed) == 0 {
		return fail("released descriptors differ from exact parent closure")
	}
	if reused < 2 || o.reused != reused {
		return fail("distant posting chunks were not retained")
	}
	if len(o.postings) != 4096 {
		return fail("posting membership differs")
	}
	for i, row := range o.postings {
		position := uint32(0)
		if i == 0 {
			position = 1
		}
		expected := format.Posting{DocDelta: uint32(i), WordCount: 3, Surfaces: []string{"heron"}, Runs: []format.Run{{Weight: 24, Positions: []uint32{position}}}}
		if !reflect.DeepEqual(row, expected) {
			return fail(fmt.Sprintf("posting %d differs from independent vector", i))
		}
	}
	return nil
}
