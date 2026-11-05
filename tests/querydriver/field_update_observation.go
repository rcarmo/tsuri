package querydriver

import (
	"bytes"
	"fmt"
	"reflect"

	"gitea.local/rcarmo/tsuri/format"
)

type fieldUpdateObservation struct {
	mode                            string
	beforeRoot, afterRoot           []byte
	beforeHost, afterHost           map[string][]byte
	beforeInput, afterInput         []byte
	beforePT, afterPT               format.Profile
	beforeBody, afterBody           []format.Term // body rows of the shared terms tree
	fullManifest, candidateManifest format.Descriptor
	fullBytes, candidateBytes       []byte
	beforeHolders, afterHolders     []format.DocRecord
	stats, expectedStats            format.Root
	rows                            []format.StatRow
	documentsAnalysed               uint64
	bodyInstalls                    int
}

func checkFieldUpdate(o fieldUpdateObservation) error {
	id := map[string]string{"profile": "A-SC029-044", "title": "A-SC029-046", "body": "A-SC029-047", "stats": "A-SC029-048"}[o.mode]
	if id == "" {
		return fmt.Errorf("unknown field update mode")
	}
	if len(o.beforeRoot) == 0 || !bytes.Equal(o.beforeRoot, o.afterRoot) || len(o.beforeHost) == 0 || !reflect.DeepEqual(o.beforeHost, o.afterHost) || len(o.beforeInput) == 0 || !bytes.Equal(o.beforeInput, o.afterInput) {
		return fmt.Errorf("%s preparation changed committed parent, host or caller input", id)
	}
	if o.documentsAnalysed != 1 || !reflect.DeepEqual(o.beforeHolders, o.afterHolders) || len(o.beforeHolders) == 0 || o.fullManifest != o.candidateManifest || len(o.fullBytes) == 0 || !bytes.Equal(o.fullBytes, o.candidateBytes) {
		return fmt.Errorf("%s changed analysis, unchanged holders or full generation differ", id)
	}
	switch o.mode {
	case "profile":
		if o.beforePT.Name != "pt" || o.beforePT.Documents != 1 || !reflect.DeepEqual(o.beforePT, o.afterPT) {
			return fmt.Errorf("%s Portuguese profile changed", id)
		}
	case "body":
		if !reflect.DeepEqual(o.beforeBody, o.afterBody) || o.bodyInstalls != 0 {
			return fmt.Errorf("%s body terms or installed posting objects changed", id)
		}
	case "stats":
		expected := []format.StatRow{{DocDelta: 0, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 2}}}, {DocDelta: 1, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}, {DocDelta: 2, Fields: []format.FieldWords{{Field: 0, Words: 2}, {Field: 1, Words: 1}}}}
		if !reflect.DeepEqual(o.stats, o.expectedStats) || !reflect.DeepEqual(o.rows, expected) {
			return fmt.Errorf("%s sparse statistics differ from independent rows/tree", id)
		}
	}
	return nil
}
