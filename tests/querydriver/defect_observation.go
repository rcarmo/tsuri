package querydriver

import (
	"errors"
	"fmt"
	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/search"
	"reflect"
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

func checkDefectFailure(o defectObservation) error {
	var e *search.Error
	expectedStage := "data"
	if o.descriptor.Kind == format.KindMemberChunk {
		expectedStage = "query"
	}
	if o.err == nil || !errors.As(o.err, &e) || e.Code != o.expected || e.Path != o.descriptor.Path() || o.stage != expectedStage {
		return fmt.Errorf("A-SC005-001 error %v, want %s at %s", o.err, o.expected, o.descriptor.Path())
	}
	return nil
}
func checkDefectPartial(o defectObservation) error {
	ok := false
	if o.stage == "query" {
		ok = o.err != nil && reflect.DeepEqual(o.response, search.Response{})
	} else if o.stage == "data" {
		ok = len(o.response.Results) == 2 && o.response.Total == 2 && len(o.data) == 2 && len(o.fragments) == 2 && len(o.dataErrors) == 2
		if ok {
			ok = o.response.Results[0].DocID == 3 && o.response.Results[1].DocID == 7 && o.dataErrors[0] == nil && o.dataErrors[1] != nil &&
				o.data[0].DocID == 3 && o.fragments[0] != nil && o.fragments[0].DocID == 3 && reflect.DeepEqual(o.data[1], search.Result{}) && o.fragments[1] == nil
		}
	}
	if !ok {
		return fmt.Errorf("A-SC005-002 incomplete failure boundary at %s: response=%+v data=%+v fragments=%+v errors=%v", o.stage, o.response, o.data, o.fragments, o.dataErrors)
	}
	return nil
}
func checkDefectRetry(o defectObservation) error {
	if e := checkDefectFailure(o); e != nil || o.after != o.before+1 || o.pending.PendingBytes != 0 || o.pending.PendingObjects != 0 {
		return fmt.Errorf("A-SC005-003 retry fetches %d->%d cache=%+v failure=%v", o.before, o.after, o.pending, e)
	}
	return nil
}
