package querydriver

import (
	"fmt"
	"gitea.local/rcarmo/tsuri/search"
)

type fieldPageObservation struct {
	page, repeated, beyond                       search.Response
	resultAfter, referenceBefore, referenceAfter search.ResultReference
	pageReads                                    []string
	expectedClosure, verifiedClosure             []string
}

type fieldHostObservation struct {
	expected, public                 map[string][]byte
	expectedClosure, verifiedClosure []string
	verified, dryRun                 bool
	committed                        bool
	response                         search.Response
	resolved                         search.Result
}

func checkFieldPage(o fieldPageObservation) error { return nil }
func checkFieldHost(o fieldHostObservation) error { return nil }

var _ = fmt.Errorf
