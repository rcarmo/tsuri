package querydriver

import (
	"bytes"
	"fmt"
	"reflect"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/tree"
)

type fieldPrepareReuseObservation struct {
	mode                                               string
	parent, full, installed, overlay                   []tree.Object
	released                                           []format.Descriptor
	candidateManifest, fullManifest                    tree.Object
	beforeRoot, afterRoot, beforeInput, afterInput     []byte
	beforeHost, afterHost, beforeObjects, afterObjects map[string][]byte
	beforeHolders, afterHolders                        []format.DocRecord
	postings                                           map[string][]format.Posting
	reused                                             map[string]int
	leaves                                             int
	analysed                                           uint64
}

func checkFieldPrepareReuse(o fieldPrepareReuseObservation) error {
	id := "A-SC029-050"
	if o.mode == "lexical" {
		id = "A-SC029-051"
	} else if o.mode != "posting" {
		return fmt.Errorf("unknown reuse mode")
	}
	fail := func(message string) error { return fmt.Errorf("%s %s", id, message) }
	if len(o.beforeRoot) == 0 || !bytes.Equal(o.beforeRoot, o.afterRoot) || len(o.beforeHost) == 0 || !reflect.DeepEqual(o.beforeHost, o.afterHost) || len(o.beforeObjects) == 0 || !reflect.DeepEqual(o.beforeObjects, o.afterObjects) || len(o.beforeInput) == 0 || !bytes.Equal(o.beforeInput, o.afterInput) {
		return fail("committed pointer, host, parent object or caller input changed")
	}
	if o.analysed != 1 || len(o.beforeHolders) == 0 || !reflect.DeepEqual(o.beforeHolders, o.afterHolders) {
		return fail("analysis or unchanged private holders differ")
	}
	if o.candidateManifest.Descriptor != o.fullManifest.Descriptor || len(o.fullManifest.Stored) == 0 || !bytes.Equal(o.candidateManifest.Stored, o.fullManifest.Stored) {
		return fail("manifest differs from complete generation")
	}
	before, err := fieldReuseObjects(o.parent)
	if err != nil {
		return fail(err.Error())
	}
	after, err := fieldReuseObjects(o.full)
	if err != nil {
		return fail(err.Error())
	}
	installed, err := fieldReuseObjects(o.installed)
	if err != nil {
		return fail(err.Error())
	}
	overlay, err := fieldReuseObjects(o.overlay)
	if err != nil {
		return fail(err.Error())
	}
	if len(before) == 0 || len(after) == 0 || !reflect.DeepEqual(after, overlay) {
		return fail("actual overlay differs from complete public closure")
	}
	added := map[format.Digest]tree.Object{}
	removed := map[format.Digest]format.Descriptor{}
	for digest, obj := range after {
		prior, ok := before[digest]
		if !ok {
			added[digest] = obj
		} else if prior.Descriptor != obj.Descriptor || !bytes.Equal(prior.Stored, obj.Stored) {
			return fail("retained object bytes differ")
		}
	}
	for digest, obj := range before {
		if _, ok := after[digest]; !ok {
			removed[digest] = obj.Descriptor
		}
	}
	if len(added) == 0 || !reflect.DeepEqual(added, installed) {
		return fail("installed objects differ from exact new public closure")
	}
	releases := map[format.Digest]format.Descriptor{}
	for _, d := range o.released {
		if _, ok := releases[d.Digest]; ok {
			return fail("duplicate public release")
		}
		releases[d.Digest] = d
	}
	if len(removed) == 0 || !reflect.DeepEqual(removed, releases) {
		return fail("public releases differ from exact old closure")
	}
	if o.leaves < 3 {
		return fail("fixture lacks three canonical leaves or chunks")
	}
	if o.mode == "posting" {
		if len(o.reused) != 2 || o.reused["heron"] < 2 || o.reused["marsh"] < 2 {
			return fail("distant posting chunks were not retained for both keys")
		}
	} else if len(o.reused) != 1 || o.reused["body"] < 2 {
		return fail("unchanged lexical leaves were not retained")
	}
	expectedTerms := 2
	count := 4096
	if o.mode == "lexical" {
		expectedTerms += 4096
		count = 1
	}
	if len(o.postings) != expectedTerms {
		return fail("term membership differs")
	}
	for _, key := range []string{"heron", "marsh"} {
		rows := o.postings[key]
		if len(rows) != count {
			return fail("posting membership differs")
		}
		for i, row := range rows {
			position := uint32(0)
			if key == "marsh" {
				position = 1
			}
			if i == 0 {
				position = 1 - position
			}
			expected := format.Posting{DocDelta: uint32(i), WordCount: 2, Surfaces: []string{key}, Runs: []format.Run{{Weight: 24, Positions: []uint32{position}}}}
			if !reflect.DeepEqual(row, expected) {
				return fail(fmt.Sprintf("%s posting %d differs from independent vector", key, i))
			}
		}
	}
	if o.mode == "lexical" {
		for i := 0; i < 4096; i++ {
			word := "kingzz"
			n := i
			for j := 0; j < 4; j++ {
				word += string(byte('a' + n%26))
				n /= 26
			}
			word += "q"
			expected := []format.Posting{{DocDelta: 1, WordCount: 4096, Surfaces: []string{word}, Runs: []format.Run{{Weight: 24, Positions: []uint32{uint32(i)}}}}}
			if !reflect.DeepEqual(o.postings[word], expected) {
				return fail(fmt.Sprintf("padding posting %d differs from independent vector", i))
			}
		}
	}
	return nil
}
