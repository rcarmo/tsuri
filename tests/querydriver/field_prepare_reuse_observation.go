package querydriver

import (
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

func checkFieldPrepareReuse(o fieldPrepareReuseObservation) error { return nil }
