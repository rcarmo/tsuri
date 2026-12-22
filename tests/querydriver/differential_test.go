package querydriver

import (
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
)

func copyDifferential[T any](t *testing.T, value T) T {
	t.Helper()
	b, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	var out T
	if err = json.Unmarshal(b, &out); err != nil {
		t.Fatal(err)
	}
	return out
}
func cloneDifferentialManifest(m *format.Manifest) *format.Manifest {
	out := *m
	out.Profiles = slices.Clone(m.Profiles)
	return &out
}
func cloneDifferentialProfiles(in map[string]format.ProfileIndex) map[string]format.ProfileIndex {
	out := make(map[string]format.ProfileIndex, len(in))
	for k, v := range in {
		v.Fields = slices.Clone(v.Fields)
		out[k] = v
	}
	return out
}

func TestDifferentialReviewedMismatches(t *testing.T) {
	base := &differentialWorld{root: filepath.Join("..", "..")}
	t.Cleanup(func() {
		if base.tmp != "" {
			if err := os.RemoveAll(base.tmp); err != nil {
				t.Error(err)
			}
		}
	})
	for _, setup := range []func() error{base.differentialSequence, base.applyIncrementally, base.buildFromScratch, base.resultsAgree, base.scoresAgree, base.statisticsLive, base.registriesDiffer} {
		if err := setup(); err != nil {
			t.Fatal(err)
		}
	}
	positive := ""
	for _, q := range base.queries {
		if q.Text != "" && len(base.left[q.ID].Rows) > 0 {
			positive = q.ID
			break
		}
	}
	if positive == "" {
		t.Fatal("no positive text fixture")
	}
	for _, tc := range []struct {
		name, id string
		change   func(*differentialWorld)
		check    func(*differentialWorld) error
	}{
		{"reviewed URLs", "A-SC011-001", func(w *differentialWorld) { w.queries[0].After = []string{"/wrong.html"} }, (*differentialWorld).resultsCompared},
		{"total", "A-SC011-001", func(w *differentialWorld) { o := w.left[positive]; o.Total++; w.left[positive] = o }, (*differentialWorld).resultsCompared},
		{"missing response", "A-SC011-001", func(w *differentialWorld) { delete(w.left, "Q13") }, (*differentialWorld).resultsCompared},
		{"positions", "A-SC011-001", func(w *differentialWorld) {
			o := w.left[positive]
			o.Rows[0].Positions = []uint32{999}
			w.left[positive] = o
		}, (*differentialWorld).resultsCompared},
		{"excerpts", "A-SC011-001", func(w *differentialWorld) { o := w.left[positive]; o.Rows[0].Excerpt = "wrong"; w.left[positive] = o }, (*differentialWorld).resultsCompared},
		{"facets", "A-SC011-001", func(w *differentialWorld) {
			for _, q := range w.queries {
				if q.Facets && len(q.FacetsAfter) > 0 {
					for field, values := range q.FacetsAfter {
						for key := range values {
							values[key]++
							q.FacetsAfter[field] = values
							return
						}
					}
				}
			}
		}, (*differentialWorld).resultsCompared},
		{"non-finite score", "A-SC011-002", func(w *differentialWorld) { o := w.left[positive]; o.Rows[0].Score = math.NaN(); w.left[positive] = o }, (*differentialWorld).scoresAgree},
		{"score tolerance", "A-SC011-002", func(w *differentialWorld) { o := w.left[positive]; o.Rows[0].Score *= 2; w.left[positive] = o }, (*differentialWorld).scoresAgree},
		{"zero text score", "A-SC011-002", func(w *differentialWorld) { o := w.left[positive]; o.Rows[0].Score = 0; w.left[positive] = o }, (*differentialWorld).scoresAgree},
		{"profile words", "A-SC011-003", func(w *differentialWorld) {
			p := w.incr.profiles[w.incr.manifest.Profiles[0].Name]
			p.Fields = slices.Clone(p.Fields)
			p.Fields[0].TotalWords++
			w.incr.profiles[p.Name] = p
		}, (*differentialWorld).statisticsLive},
		{"field documents", "A-SC011-003", func(w *differentialWorld) {
			p := w.incr.profiles[w.incr.manifest.Profiles[0].Name]
			p.Fields = slices.Clone(p.Fields)
			p.Fields[0].Documents++
			w.incr.profiles[p.Name] = p
		}, (*differentialWorld).statisticsLive},
		{"profile documents", "A-SC011-003", func(w *differentialWorld) { w.incr.manifest.Profiles[0].Documents++ }, (*differentialWorld).statisticsLive},
		{"live key count", "A-SC011-003", func(w *differentialWorld) { delete(w.incr.ids, "p1") }, (*differentialWorld).statisticsLive},
		{"same IDs", "A-SC011-004", func(w *differentialWorld) { w.incr.ids = w.full.ids }, (*differentialWorld).registriesDiffer},
		{"lost quarantine", "A-SC011-004", func(w *differentialWorld) { w.incr.registry.Quarantine = nil }, (*differentialWorld).registriesDiffer},
		{"reused quarantine", "A-SC011-004", func(w *differentialWorld) { w.incr.ids["p4"] = 2 }, (*differentialWorld).registriesDiffer},
	} {
		t.Run(tc.name, func(t *testing.T) {
			w := *base
			incr, full := *base.incr, *base.full
			w.incr, w.full = &incr, &full
			w.queries = copyDifferential(t, base.queries)
			w.left = copyDifferential(t, base.left)
			w.right = copyDifferential(t, base.right)
			incr.ids = copyDifferential(t, base.incr.ids)
			incr.manifest = cloneDifferentialManifest(base.incr.manifest)
			incr.profiles = cloneDifferentialProfiles(base.incr.profiles)
			full.ids = copyDifferential(t, base.full.ids)
			incr.registry = copyDifferential(t, base.incr.registry)
			full.registry = copyDifferential(t, base.full.registry)
			incr.root = copyDifferential(t, base.incr.root)
			full.root = copyDifferential(t, base.full.root)
			incr.manifest = cloneDifferentialManifest(base.incr.manifest)
			full.manifest = cloneDifferentialManifest(base.full.manifest)
			tc.change(&w)
			if err := tc.check(&w); err == nil || !strings.Contains(err.Error(), tc.id) {
				t.Fatalf("%s mismatch gave %v, want named %s failure", tc.name, err, tc.id)
			}
		})
	}
}
