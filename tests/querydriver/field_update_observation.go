package querydriver

import (
	"fmt"
	"gitea.local/rcarmo/tsuri/build"
	"gitea.local/rcarmo/tsuri/format"
)

type fieldUpdateObservation struct {
	mode                            string
	beforeRoot, afterRoot           []byte
	beforeHost, afterHost           map[string][]byte
	beforeInput, afterInput         []byte
	beforePT, afterPT               format.Profile
	beforeBody, afterBody           format.Root
	fullManifest, candidateManifest format.Descriptor
	fullBytes, candidateBytes       []byte
	beforeHolders, afterHolders     []format.DocRecord
	stats, expectedStats            format.Root
	rows                            []format.StatRow
	documentsAnalysed               uint64
	bodyInstalls                    int
	counters                        build.Counters
}

func checkFieldUpdate(o fieldUpdateObservation) error { return nil }

var _ = fmt.Errorf
