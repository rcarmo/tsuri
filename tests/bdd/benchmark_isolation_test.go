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

func TestBenchmarkDiagnosticCannotPassBudget(t *testing.T) {
	r := &benchReport{ProfileStatus: "diagnostic", Measured: true}
	err := judge(r, budgetFile{Schema: "tsuri-browser-budgets-v1", Status: "ratified"})
	if err == nil || !strings.HasPrefix(err.Error(), "diagnostic_only:") {
		t.Fatalf("diagnostic accepted: %v", err)
	}
}
