package querydriver

import (
	"fmt"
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

func checkFieldReuse(o fieldReuseObservation) error { return nil }

var _ = fmt.Errorf
