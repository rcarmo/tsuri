package querydriver

import (
	"fmt"
	"math"
	"reflect"
	"slices"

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

func fieldDeliveryLocations(metadata bool) []search.FieldLocation {
	if metadata {
		return []search.FieldLocation{{Field: "meta:description", WordCount: 2, Positions: []uint32{0}, Weights: []float64{24}}, {Field: "title", WordCount: 2, Positions: []uint32{0}, Weights: []float64{48}}}
	}
	return []search.FieldLocation{{Field: "body", WordCount: 2, Positions: []uint32{0}, Weights: []float64{24}}, {Field: "title", WordCount: 2, Positions: []uint32{0}, Weights: []float64{48}}}
}

func checkFieldDeliveryResult(r search.Result, id uint32, metadata bool) bool {
	if r.DocID != id || r.URL != "" || math.IsNaN(r.Score) || math.IsInf(r.Score, 0) || r.Score <= 0 || !reflect.DeepEqual(r.Locations, fieldDeliveryLocations(metadata)) {
		return false
	}
	if metadata {
		return len(r.Positions) == 0 && len(r.Weights) == 0
	}
	return slices.Equal(r.Positions, []uint32{0}) && slices.Equal(r.Weights, []float64{24})
}

func checkFieldPage(o fieldPageObservation) error {
	facets := map[string]map[string]int{"tag": {"bird": 3}}
	if o.page.Total != 3 || len(o.page.Results) != 1 || !reflect.DeepEqual(o.page.Facets, facets) || !checkFieldDeliveryResult(o.page.Results[0], 1, false) {
		return fmt.Errorf("A-SC029-030 wrong selected field page: %+v", o.page)
	}
	if o.beyond.Total != 3 || len(o.beyond.Results) != 0 || !reflect.DeepEqual(o.beyond.Facets, facets) || !reflect.DeepEqual(o.page, o.repeated) || len(o.pageReads) != 0 {
		return fmt.Errorf("A-SC029-030 wrong total, facets, repeated query or eager page reads")
	}
	for _, ref := range []search.ResultReference{o.resultAfter, o.referenceBefore, o.referenceAfter} {
		if !reflect.DeepEqual(ref, o.page.Results[0].Reference()) {
			return fmt.Errorf("A-SC029-030 returned field coordinates alias result storage")
		}
	}
	if len(o.expectedClosure) < 3 || !slices.Equal(o.expectedClosure, o.verifiedClosure) {
		return fmt.Errorf("A-SC029-035 deep field closure differs from independent traversal")
	}
	return nil
}
func checkFieldHost(o fieldHostObservation) error {
	if !o.verified || o.dryRun || !o.committed || len(o.expected) < 3 || !reflect.DeepEqual(o.expected, o.public) || len(o.expectedClosure) != len(o.expected) || !slices.Equal(o.expectedClosure, o.verifiedClosure) {
		return fmt.Errorf("A-SC029-040 field publication, commit or exact closure differs")
	}
	if o.response.Total != 1 || len(o.response.Results) != 1 || !checkFieldDeliveryResult(o.response.Results[0], 0, true) || o.resolved.URL != "/a" {
		return fmt.Errorf("A-SC029-040 wrong compact or lazy field results")
	}
	resolved := o.resolved
	resolved.URL = ""
	if !reflect.DeepEqual(resolved, o.response.Results[0]) {
		return fmt.Errorf("A-SC029-040 lazy data changed field coordinates")
	}
	return nil
}
