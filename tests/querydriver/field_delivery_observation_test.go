package querydriver

import (
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/search"
)

func fieldDeliveryResult(id uint32, metadata bool) search.Result {
	locations := []search.FieldLocation{{Field: "body", WordCount: 2, Positions: []uint32{0}, Weights: []float64{24}}, {Field: "title", WordCount: 2, Positions: []uint32{0}, Weights: []float64{48}}}
	r := search.Result{DocID: id, Score: 1, Positions: []uint32{0}, Weights: []float64{24}, Locations: locations}
	if metadata {
		r.Positions, r.Weights = nil, nil
		r.Locations = []search.FieldLocation{{Field: "meta:description", WordCount: 2, Positions: []uint32{0}, Weights: []float64{24}}, locations[1]}
	}
	return r
}

func goodFieldPageObservation() fieldPageObservation {
	r := fieldDeliveryResult(1, false)
	response := search.Response{Total: 3, Results: []search.Result{r}, Facets: map[string]map[string]int{"tag": {"bird": 3}}}
	return fieldPageObservation{page: response, repeated: search.Response{Total: 3, Results: []search.Result{fieldDeliveryResult(1, false)}, Facets: map[string]map[string]int{"tag": {"bird": 3}}}, beyond: search.Response{Total: 3, Facets: map[string]map[string]int{"tag": {"bird": 3}}}, resultAfter: r.Reference(), referenceBefore: r.Reference(), referenceAfter: r.Reference(), expectedClosure: []string{"head.json", "manifest", "term"}, verifiedClosure: []string{"head.json", "manifest", "term"}}
}

func goodFieldHostObservation() fieldHostObservation {
	r := fieldDeliveryResult(0, true)
	resolved := fieldDeliveryResult(0, true)
	resolved.URL = "/a"
	resolved.Score = 0
	return fieldHostObservation{expected: map[string][]byte{"head.json": []byte("head"), "manifest": []byte("manifest"), "term": []byte("term")}, public: map[string][]byte{"head.json": []byte("head"), "manifest": []byte("manifest"), "term": []byte("term")}, expectedClosure: []string{"head.json", "manifest", "term"}, verifiedClosure: []string{"head.json", "manifest", "term"}, verified: true, committed: true, response: search.Response{Total: 1, Results: []search.Result{r}}, resolved: resolved}
}

func TestFieldDeliveryReviewedMismatches(t *testing.T) {
	for _, mode := range []string{"total", "facet", "wrong-document", "missing-title", "wrong-length", "wrong-weight", "beyond-total", "beyond-results", "eager-values", "result-alias", "reference-alias", "repeat", "closure"} {
		t.Run("page/"+mode, func(t *testing.T) {
			o := goodFieldPageObservation()
			if err := checkFieldPage(o); err != nil {
				t.Fatalf("valid observation: %v", err)
			}
			switch mode {
			case "total":
				o.page.Total = 1
			case "facet":
				o.page.Facets["tag"]["bird"] = 1
			case "wrong-document":
				o.page.Results[0].DocID = 0
			case "missing-title":
				o.page.Results[0].Locations = o.page.Results[0].Locations[:1]
			case "wrong-length":
				o.page.Results[0].Locations[0].WordCount = 3
			case "wrong-weight":
				o.page.Results[0].Locations[1].Weights[0] = 24
			case "beyond-total":
				o.beyond.Total = 0
			case "beyond-results":
				o.beyond.Results = o.page.Results
			case "eager-values":
				o.pageReads = []string{"values"}
			case "result-alias":
				o.resultAfter.Locations[0].Positions[0] = 99
			case "reference-alias":
				o.referenceAfter.Locations[1].Weights[0] = 99
			case "repeat":
				o.repeated.Results[0].Locations[0].Positions[0] = 99
			case "closure":
				o.verifiedClosure = o.verifiedClosure[:2]
			}
			if err := checkFieldPage(o); err == nil || !strings.Contains(err.Error(), "A-SC029-") {
				t.Fatalf("accepted %s: %v", mode, err)
			}
		})
	}
	for _, mode := range []string{"unverified", "dry-run", "uncommitted", "missing-object", "extra-private", "changed-object", "closure", "missing-location", "eager-url", "wrong-url", "wrong-length"} {
		t.Run("host/"+mode, func(t *testing.T) {
			o := goodFieldHostObservation()
			if err := checkFieldHost(o); err != nil {
				t.Fatalf("valid observation: %v", err)
			}
			switch mode {
			case "unverified":
				o.verified = false
			case "dry-run":
				o.dryRun = true
			case "uncommitted":
				o.committed = false
			case "missing-object":
				delete(o.public, "term")
			case "extra-private":
				o.public["private/root.json"] = []byte("private")
			case "changed-object":
				o.public["term"] = []byte("wrong")
			case "closure":
				o.verifiedClosure = o.verifiedClosure[:2]
			case "missing-location":
				o.response.Results[0].Locations = o.response.Results[0].Locations[:1]
			case "eager-url":
				o.response.Results[0].URL = "/a"
			case "wrong-url":
				o.resolved.URL = "/b"
			case "wrong-length":
				o.resolved.Locations[0].WordCount = 3
			}
			if err := checkFieldHost(o); err == nil || !strings.Contains(err.Error(), "A-SC029-040") {
				t.Fatalf("accepted %s: %v", mode, err)
			}
		})
	}
}
