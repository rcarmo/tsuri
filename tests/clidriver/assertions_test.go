//go:build bdd

package clidriver

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gitea.local/rcarmo/tsuri/format"
	"gitea.local/rcarmo/tsuri/state"
)

func TestEmbeddingCounterSchema(t *testing.T) {
	var output embedOutput
	if err := json.Unmarshal([]byte(`{"counters":{"DocumentsAnalysed":1,"DocumentsRead":2},"promoted":true}`), &output); err != nil {
		t.Fatal(err)
	}
	if output.Counters.DocumentsAnalysed != 1 || output.Counters.DocumentsRead != 2 {
		t.Fatalf("canonical work counters were not decoded: %+v", output)
	}
}

func TestReceiptAssertionsRejectFalsePromotion(t *testing.T) {
	validDigest := format.Digest(strings.Repeat("a", 64))
	fresh := func(t *testing.T) *cliWorld {
		t.Helper()
		w := &cliWorld{
			st:             t.TempDir(),
			stateAfterInit: map[string]string{"root.json": "before"},
			dryState:       map[string]string{"root.json": "before"},
			outAfterInit:   map[string]string{"head.json": "before", "asset": "immutable"},
			dryOut:         map[string]string{"head.json": "before", "asset": "immutable"},
			embedRun:       embedOutput{Promoted: true, Receipt: &state.Receipt{Revision: 2, Manifest: validDigest}},
		}
		if err := os.WriteFile(filepath.Join(w.st, "root.json"), []byte("after"), 0o600); err != nil {
			t.Fatal(err)
		}
		return w
	}
	t.Run("verified publication", func(t *testing.T) {
		if err := fresh(t).receiptControlsPromotion(); err != nil {
			t.Fatal(err)
		}
	})
	cases := map[string]func(*cliWorld){
		"dry promotion":         func(w *cliWorld) { w.dryRun.Promoted = true },
		"dry receipt":           func(w *cliWorld) { w.dryRun.Receipt = &state.Receipt{Revision: 1, Manifest: validDigest} },
		"dry private mutation":  func(w *cliWorld) { w.dryState["other"] = "new" },
		"dry public mutation":   func(w *cliWorld) { w.dryOut["asset"] = "changed" },
		"missing receipt":       func(w *cliWorld) { w.embedRun.Receipt = nil },
		"zero revision receipt": func(w *cliWorld) { w.embedRun.Receipt.Revision = 0 },
		"invalid manifest":      func(w *cliWorld) { w.embedRun.Receipt.Manifest = "bad" },
		"missing promotion":     func(w *cliWorld) { w.embedRun.Promoted = false },
		"missing original root": func(w *cliWorld) { delete(w.stateAfterInit, "root.json"); delete(w.dryState, "root.json") },
		"unchanged root":        func(w *cliWorld) { w.stateAfterInit["root.json"] = "after"; w.dryState["root.json"] = "after" },
	}
	for name, mutate := range cases {
		t.Run(name, func(t *testing.T) {
			w := fresh(t)
			mutate(w)
			if err := w.receiptControlsPromotion(); err == nil || !strings.HasPrefix(err.Error(), "A-SC020-003") {
				t.Fatalf("invalid promotion passed its named assertion: %v", err)
			}
		})
	}
	t.Run("missing published root", func(t *testing.T) {
		w := fresh(t)
		if err := os.Remove(filepath.Join(w.st, "root.json")); err != nil {
			t.Fatal(err)
		}
		if err := w.receiptControlsPromotion(); err == nil || !strings.HasPrefix(err.Error(), "A-SC020-003") {
			t.Fatalf("missing published root passed: %v", err)
		}
	})
}
