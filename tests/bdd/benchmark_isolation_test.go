//go:build bdd

package bdd

import (
	"strings"
	"testing"
)

func TestBenchmarkIsolation(t *testing.T) {
	for _, tc := range []struct {
		raw             string
		isolated, valid bool
	}{{"", true, true}, {"1", false, true}, {"0", false, false}, {"true", false, false}, {" 1", false, false}} {
		got, err := benchmarkIsolation(tc.raw)
		if (err == nil) != tc.valid || got != tc.isolated {
			t.Errorf("%q: isolation=%t error=%v", tc.raw, got, err)
		}
	}
}

func TestBenchmarkQueryMode(t *testing.T) {
	for _, tc := range []struct {
		fields, limit string
		want          bool
		page          int
		valid         bool
	}{{"", "", false, 0, true}, {"1", "20", true, 20, true}, {"", "1000", false, 1000, true}, {"0", "20", false, 0, false}, {"true", "", false, 0, false}, {"1", "0", false, 0, false}, {"1", "1001", false, 0, false}, {"1", "020", false, 0, false}, {"1", " 20", false, 0, false}} {
		fields, page, err := benchmarkQueryMode(tc.fields, tc.limit)
		if (err == nil) != tc.valid || (tc.valid && (fields != tc.want || page != tc.page)) {
			t.Fatalf("mode %q/%q got%t/%d err%v", tc.fields, tc.limit, fields, page, err)
		}
	}
}

func TestBenchmarkMemoryBudget(t *testing.T) {
	const limit = 512 << 20
	for _, tc := range []struct {
		name string
		peak int64
		pass bool
	}{{"within", limit - 1, true}, {"boundary", limit, true}, {"exceeded", limit + 1, false}, {"unmeasured", 0, false}, {"invalid", -1, false}} {
		t.Run(tc.name, func(t *testing.T) {
			r := &benchReport{ProfileStatus: "agreed", Measured: true, PeakMemoryBytes: tc.peak}
			b := budgetFile{Schema: "tsuri-browser-budgets-v1", Status: "ratified", Budgets: map[string]float64{"peak_wasm_bytes": limit}}
			if err := judge(r, b); (err == nil) != tc.pass {
				t.Fatalf("peak %d, pass=%t: %v", tc.peak, tc.pass, err)
			}
		})
	}
}

func TestBenchmarkDiagnosticCannotPassBudget(t *testing.T) {
	r := &benchReport{ProfileStatus: "diagnostic", Measured: true}
	err := judge(r, budgetFile{Schema: "tsuri-browser-budgets-v1", Status: "ratified"})
	if err == nil || !strings.HasPrefix(err.Error(), "diagnostic_only:") {
		t.Fatalf("diagnostic accepted: %v", err)
	}
}
