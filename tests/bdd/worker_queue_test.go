//go:build bdd

package bdd

import (
	"fmt"
	"os"
)

// checkWorkerQueue uses delayed host fetches with synchronous scalar exports.
// SC-006 separately exercises real WASM; fixture timing has no performance budget.
func checkWorkerQueue(p *page) error {
	worker, err := os.ReadFile("../../client/src/worker.js")
	if err != nil {
		return err
	}
	var observed struct {
		Samples []struct {
			Elapsed     float64 `json:"elapsed"`
			Allocations int     `json:"allocations"`
			Memory      int     `json:"memory"`
		} `json:"samples"`
	}
	err = p.eval(fmt.Sprintf("(async () => { %s\n%s\nreturn await reactorCheck(\"queue\", %s); })()",
		lifecycleAssertions, reactorBrowserHarness, jsLiteral(reactorStub+string(worker))), &observed)
	if err != nil {
		return err
	}
	if len(observed.Samples) != 3 {
		return fmt.Errorf("missing reactor timing samples: %v", observed)
	}
	for i, sample := range observed.Samples {
		if sample.Elapsed < 0 || sample.Allocations != 2 || sample.Memory != (5+i)*65536 {
			return fmt.Errorf("reactor observation %d: %+v", i, sample)
		}
	}
	return nil
}

func (w *loadingWorld) serialWorker() error {
	if err := w.ready("A-SC006-006"); err != nil {
		return err
	}
	if err := checkWorkerQueue(w.page); err != nil {
		return fmt.Errorf("A-SC006-006: %w", err)
	}
	// Exercise the real WASM bridge too, including overlapping lazy reads.
	return w.page.eval(`Promise.all([
	  ...found.results.map(r => r.data()),
	  tsuri.search('fish*', {profile: 'en'})
	]).then(values => {
	  if (values.length !== 4 || values[3].results.length !== 3) throw new Error('A-SC006-006: concurrent WASM results');
	})`, nil)
}
