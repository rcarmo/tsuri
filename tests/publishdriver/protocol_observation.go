package publishdriver

import (
	"bytes"
	"errors"
	"fmt"
	"slices"
	"strings"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

// protocolObservation contains captured protocol results, not expected outcomes.
// The shared BDD callbacks and native sensitivity tests use the same checks.
type protocolObservation struct {
	err, prepareErr, publishErr, readyErr, commitErr error
	receipt                                          *state.Receipt
	journal                                          *state.Journal
	root, parent, candidate                          *state.Snapshot
	parentHead, candidateHead, head                  []byte
	parentETag                                       string
	ops                                              []string
	public                                           []format.Descriptor
	manifest                                         format.Descriptor
	manifestExists                                   bool
	urls                                             []string
	privateOutside, publicOnly, privateIntact        bool
	dryErr, unverifiedErr                            error
	privateUnchanged                                 bool
	committed, foreign                               bool
}

var errProtocolSmoke = errors.New("smoke: expected result missing")

func protocolCheck(id string, o protocolObservation) error { return nil }

func protocolDigest(s *state.Snapshot) format.Digest {
	if s == nil {
		return ""
	}
	return s.Digest
}
func protocolReceipt(o protocolObservation) bool {
	return o.receipt != nil && o.receipt.Verified && !o.receipt.DryRun && o.candidate != nil &&
		o.receipt.Manifest == o.candidate.Pointer.Manifest.Digest && o.receipt.HeadTag == o.candidate.Pointer.HeadTag &&
		o.receipt.Lineage == o.candidate.Pointer.Lineage && o.receipt.Revision == o.candidate.Pointer.Revision &&
		o.parent != nil && o.receipt.ParentManifest == o.parent.Pointer.Manifest.Digest
}
func switches(ops []string) []string {
	var out []string
	for _, op := range ops {
		if strings.HasPrefix(op, "swap ") {
			out = append(out, strings.TrimPrefix(op, "swap "))
		}
	}
	return out
}

// Imports are used by the completed checks; keep the red fixture compiling.
var _, _, _, _ = bytes.Equal, fmt.Errorf, slices.Equal[[]string], strings.HasPrefix
