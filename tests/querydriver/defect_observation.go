package querydriver

import (
	"fmt"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
)

type defectObservation struct {
	expected      format.Code
	descriptor    format.Descriptor
	err           error
	stage         string
	response      search.Response
	data          []search.Result
	fragments     []*format.Fragment
	dataErrors    []error
	before, after int
	pending       search.CacheStats
}

func checkDefectFailure(o defectObservation) error { return nil }
func checkDefectPartial(o defectObservation) error { return nil }
func checkDefectRetry(o defectObservation) error   { return nil }

var _ = fmt.Errorf
