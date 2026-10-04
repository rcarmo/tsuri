//go:build bdd

package bdd

import (
	"fmt"
	"os"
)

// checkWorkerQueue exercises the shipped worker dispatcher with a delayed core.
// Delays make overlapping calls deterministic; SC-006 separately uses real WASM.
func checkWorkerQueue(p *page) error {
	worker, err := os.ReadFile("../../client/src/worker.js")
	if err != nil {
		return err
	}
	stub := `
let active = 0, peak = 0;
const order = [];
globalThis.tsuriCore = {
  async search(text) {
    active++; peak = Math.max(peak, active); order.push('start:' + text);
    await new Promise(resolve => setTimeout(resolve, 20));
    active--; order.push('end:' + text);
    if (text === 'fail') throw {code: 'test_failure', message: 'expected'};
    return text;
  },
  data() { throw {code: 'sync_failure', message: 'expected'}; },
  release() { return {peak, order}; }
};
`
	var result struct {
		Peak  int      `json:"peak"`
		Order []string `json:"order"`
		Codes []string `json:"codes"`
	}
	err = p.eval(fmt.Sprintf(`new Promise((resolve, reject) => {
const url = URL.createObjectURL(new Blob([%s], {type: 'text/javascript'}));
const w = new Worker(url), replies = new Map();
const timer = setTimeout(() => { w.terminate(); URL.revokeObjectURL(url); reject(new Error('worker queue timeout')); }, 5000);
w.onerror = e => { clearTimeout(timer); w.terminate(); URL.revokeObjectURL(url); reject(new Error(e.message)); };
w.onmessage = ({data}) => {
  replies.set(data.id, data);
  if (replies.size !== 5) return;
  clearTimeout(timer); w.terminate(); URL.revokeObjectURL(url);
  const last = replies.get(5);
  if (!last.ok) return reject(new Error(JSON.stringify(last)));
  resolve({...last.value, codes: [1,2,3,4,5].map(id => replies.get(id).ok ? 'ok' : replies.get(id).error.code)});
};
w.postMessage({id: 1, op: 'search', args: ['first']});
w.postMessage({id: 2, op: 'search', args: ['fail']});
w.postMessage({id: 3, op: 'data', args: []});
w.postMessage({id: 4, op: 'search', args: ['last']});
w.postMessage({id: 5, op: 'release', args: []});
})`, jsLiteral(stub+string(worker))), &result)
	if err != nil {
		return err
	}
	if result.Peak != 1 || fmt.Sprint(result.Order) != "[start:first end:first start:fail end:fail start:last end:last]" || fmt.Sprint(result.Codes) != "[ok test_failure sync_failure ok ok]" {
		return fmt.Errorf("worker queue: peak=%d order=%v codes=%v", result.Peak, result.Order, result.Codes)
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
