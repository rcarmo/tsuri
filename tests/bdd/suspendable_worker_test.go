//go:build bdd && jspi

package bdd

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"testing"
)

// TestSuspendableWorker is an explicit diagnostic suite. The selected worker is
// concatenated unchanged with a scalar reactor fixture, without a WASM build.
func TestSuspendableWorker(t *testing.T) {
	path := os.Getenv("TSURI_TEST_WORKER_PATH")
	if path == "" || !filepath.IsAbs(path) {
		t.Fatal("TSURI_TEST_WORKER_PATH must name an absolute candidate worker path")
	}
	worker, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	source := suspendablePrelude + reactorStub + suspendableStubExtension + "\n;\n" + string(worker)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		fmt.Fprint(w, "<!doctype html><title>suspendable worker diagnostics</title>")
	}))
	defer srv.Close()
	stopBrowser()
	sharedBrowser, sharedBrowserErr = nil, nil
	browserOnce = sync.Once{}
	defer func() {
		stopBrowser()
		sharedBrowser, sharedBrowserErr = nil, nil
		browserOnce = sync.Once{}
	}()
	cases := []struct{ name, body string }{}
	for _, scenario := range []string{"queue", "trap", "stale", "missing", "version", "import", "start", "init_trap", "misuse", "done"} {
		cases = append(cases, struct{ name, body string }{"reactor_" + scenario,
			"return await reactorCheck(" + jsLiteral(scenario) + ", source);"})
	}
	for _, name := range []string{"begin", "next", "input_release", "output_release", "close_operation", "reactor_heap_alloc"} {
		cases = append(cases, struct{ name, body string }{"held_" + name,
			"return await suspendableCheck('held', " + jsLiteral(name) + ", source);"})
	}
	for _, name := range []string{"input_release", "output_release", "close_operation", "reactor_heap_alloc"} {
		cases = append(cases, struct{ name, body string }{"rejected_" + name,
			"return await suspendableCheck('reject', " + jsLiteral(name) + ", source);"})
	}
	cases = append(cases, struct{ name, body string }{"init_rejection", "return await suspendableCheck('init_reject', '_initialize', source);"})
	for _, name := range []string{"begin", "next", "input_release", "output_release", "close_operation", "reactor_heap_alloc"} {
		cases = append(cases, struct{ name, body string }{"terminal_while_" + name,
			"return await suspendableCheck('terminal', " + jsLiteral(name) + ", source);"})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			p, err := openPage(srv.URL)
			if err != nil {
				t.Fatal(err)
			}
			defer p.close()
			var profile any
			script := "(async () => {\n" + lifecycleAssertions + reactorBrowserHarness + suspendableBrowserHarness +
				"\nconst source = " + jsLiteral(source) + ";\nreturn await guard((async () => {" + tc.body +
				"})(), 'whole suspendable case', 30000);\n})()"
			if err := p.eval(script, &profile); err != nil {
				t.Fatalf("suspendable/%s: %v", tc.name, err)
			}
			t.Logf("diagnostic return profile: %v", profile)
		})
	}
}

// Retain the stub's anonymous control listener so the extension can replace it.
const suspendablePrelude = `
const fixtureNativeListen = globalThis.addEventListener;
let fixtureStubControl;
globalThis.addEventListener = function(type, fn, ...options) {
  if (type === 'message') fixtureStubControl = fn;
  return fixtureNativeListen.call(this, type, fn, ...options);
};
`

// Raw instance exports remain scalar for candidate validation. Go.run exposes
// asynchronous wrappers; every function yields before touching fixture state.
const suspendableStubExtension = `
globalThis.addEventListener = fixtureNativeListen;
removeEventListener('message', fixtureStubControl);
Object.assign(counts, {liveFunctions: 0, peakFunctions: 0, entries: [], returns: [], events: [], calls: {}});
e.reactor_collect = () => 0;
e.reactor_heap_alloc = () => 73;
e.reactor_gc_cycles = () => 0;
let gate = null;
const pause = () => new Promise(resolve => setTimeout(resolve, 2));
const wrap = (name, raw) => async (...args) => {
  if (counts.liveFunctions) throw new Error('export overlap: ' + name);
  counts.liveFunctions++;
  counts.peakFunctions = Math.max(counts.peakFunctions, counts.liveFunctions);
  counts.entries.push(name); counts.events.push('enter:' + name);
  counts.calls[name] = (counts.calls[name] || 0) + 1;
  try {
    await Promise.resolve(); await pause();
    if (gate && gate.name === name) {
      const selected = gate; gate = null;
      postMessage({fixture:'held', value:{name}});
      await new Promise((resolve, reject) => { selected.resolve = resolve; selected.reject = reject; globalThis.fixtureHeld = selected; });
    }
    if (config.init_reject && name === '_initialize') throw new Error('fixture async initialise rejection');
    return raw(...args);
  } finally {
    counts.returns.push(name); counts.events.push('return:' + name); counts.liveFunctions--;
    postMessage({fixture:'export-settled', value:{name}});
  }
};
// Only focused cases consume settlement events; existing scenarios need no new
// fixture messages. Keep a local hook instead of changing their browser driver.
const fixtureNativePost = globalThis.postMessage;
globalThis.postMessage = function(data, ...rest) {
  if (data && data.fixture === 'export-settled' && !config.focused) return;
  return fixtureNativePost.call(this, data, ...rest);
};
Go.prototype.run = async function(inst) {
  counts.runs++;
  this.exports = {};
  for (const [name, value] of Object.entries(inst.exports))
    this.exports[name] = typeof value === 'function' ? wrap(name, value) : value;
  await this.exports._initialize();
};
addEventListener('message', event => {
  const data = event.data;
  if (!data || !data.fixtureControl) return;
  if (data.fixtureControl === 'arm') {
    event.stopImmediatePropagation();
    if (gate || globalThis.fixtureHeld) throw new Error('duplicate gate');
    gate = {name:data.name}; postMessage({fixture:'armed', value:data.name});
  } else if (data.fixtureControl === 'resume' || data.fixtureControl === 'reject') {
    event.stopImmediatePropagation();
    const held = globalThis.fixtureHeld; globalThis.fixtureHeld = null;
    if (!held) throw new Error('no held export');
    if (data.fixtureControl === 'reject') held.reject(new Error('fixture async rejection: ' + held.name));
    else held.resolve();
  } else fixtureStubControl(event);
});
`

const suspendableBrowserHarness = `
const suspendableCheck = async (mode, name, source) => {
  const config = {focused:true, init_reject:mode === 'init_reject'};
  const url = URL.createObjectURL(new Blob(['globalThis.fixtureConfig='+JSON.stringify(config)+';\n',source], {type:'text/javascript'}));
  const w = new Worker(url), fatal = fatalObserver();
  const checked = (p,label) => fatal.checked(p,label);
  const replies = new Map(), waiters = new Map(), fixtures = new Map(), sent = new Set(), replyOrder = [];
  let terminals = 0, settled = 0;
  const fixture = key => new Promise(resolve => { assert(!fixtures.has(key),'duplicate waiter '+key); fixtures.set(key,resolve); });
  const control = (fixtureControl, extra = {}) => w.postMessage({fixtureControl,...extra});
  const reply = id => replies.has(id) ? Promise.resolve(replies.get(id)) : new Promise(resolve => waiters.set(id,resolve));
  const send = (id,op,...args) => { sent.add(id); w.postMessage({id,op,args}); };
  const inspect = async () => { const p = fixture('inspect'); control('inspect'); return checked(p,'inspect'); };
  const barrier = async () => { const p = fixture('barrier'); control('barrier'); await checked(p,'barrier'); };
  const failed = (r,id) => { responseShape(r,id,false); code(r.error,'worker_failed'); };
  const idle = c => assert(c.liveFunctions === 0 && c.liveInput === 0 && c.liveOutput === 0 && c.liveOp === 0,'retained resources');
  const serial = c => {
    assert(c.peakFunctions === 1 && c.entries.length === c.returns.length,'export return/entry imbalance');
    assert(JSON.stringify(c.entries) === JSON.stringify(c.returns),'export return order');
    for (let i=0;i<c.events.length;i+=2) assert(c.events[i].replace('enter:','') === c.events[i+1].replace('return:',''),'interleaved exports');
  };
  w.onerror = event => fatal.fail(new Error(event.message));
  w.onmessageerror = () => fatal.fail(new Error('worker messageerror'));
  w.onmessage = ({data}) => { try {
    if (has(data,'fixture')) {
      assert(data.fixture !== 'unhandled','unhandled export rejection');
      if (data.fixture === 'export-settled') { settled++; return; }
      const resolve = fixtures.get(data.fixture); assert(resolve,'unexpected fixture '+data.fixture);
      fixtures.delete(data.fixture); resolve(data.value); return;
    }
    if (data.type === 'terminal') { terminalShape(data); assert(++terminals === 1,'duplicate terminal'); return; }
    assert(sent.has(data.id) && !replies.has(data.id),'unknown/duplicate response');
    responseShape(data,data.id,data.ok === true); replies.set(data.id,data); replyOrder.push(data.id);
    if (waiters.has(data.id)) { waiters.get(data.id)(data); waiters.delete(data.id); }
  } catch (error) { fatal.fail(error); } };
  try {
    send(1,'init',{},location.origin+'/', '{}');
    const init = await checked(reply(1),'initialisation');
    if (mode === 'init_reject') {
      failed(init,1); assert(init.error.message.includes('fixture async initialise rejection'),'wrong initialise rejection');
      send(2,'stats'); failed(await checked(reply(2),'future init failure'),2);
      const c = await inspect();
      assert(c.runs === 1 && c.initialised === 0 && c.entries.join(',') === '_initialize' && c.returns.join(',') === '_initialize','exports after failed initialise');
      assert(terminals === 1,'missing init terminal'); return {calls:c.calls};
    }
    responseShape(init,1,true); assert(JSON.stringify(init.value) === '["en"]','wrong init result');
    const initial = await inspect(); idle(initial); serial(initial);
    assert(initial.calls.reactor_version === 1 && initial.calls.begin === 1 && initial.calls.next === 2 && initial.calls.close_operation === 1,
      'worker bypassed suspendable exports during initialisation');
    const armed = fixture('armed'); control('arm',{name}); assert(await checked(armed,'arm') === name,'wrong gate');
    const held = fixture('held');
    const activeOp = name === 'reactor_heap_alloc' ? 'stats' : 'search';
    send(2,activeOp,...(activeOp === 'search' ? ['first'] : []));
    send(3,'search','queued'); send(4,'stats');
    assert((await checked(held,'held '+name)).name === name,'wrong held export');
    await barrier();
    const before = await inspect();
    assert(!replies.has(2) && !replies.has(3) && !replies.has(4),'reply while '+name+' suspended');
    assert(before.liveFunctions === 1 && before.entries.at(-1) === name,'gate did not suspend '+name);
    assert(before.entries.length === before.returns.length+1,'reentry while held');
    assert(before.calls[name] === (initial.calls[name] || 0)+1,'selected export not entered exactly once');
    const owned = {
      begin:[1,0,0], next:[0,0,1], input_release:[1,0,1],
      output_release:[0,1,1], close_operation:[0,0,1], reactor_heap_alloc:[0,0,0]
    }[name];
    assert(JSON.stringify([before.liveInput,before.liveOutput,before.liveOp]) === JSON.stringify(owned),'ownership while held '+name);
    assert(before.close === initial.close, 'operation closed before '+name+' returned');
    if ([ 'begin', 'input_release' ].includes(name))
      assert(before.inputRelease === initial.inputRelease, 'input released before '+name+' returned');
    if (name === 'output_release') assert(before.outputRelease === initial.outputRelease, 'output released before export returned');
    await barrier(); const stillHeld = await inspect();
    assert(JSON.stringify(stillHeld.entries) === JSON.stringify(before.entries) && settled === before.returns.length, 'exports advanced while held '+name);
    assert(!replies.has(2) && !replies.has(3) && !replies.has(4), 'late reply while held '+name);
    if (mode === 'terminal') {
      w.postMessage({id:0,op:'stats',args:[]});
      for (const id of [2,3,4]) failed(await checked(reply(id),'terminal pending '+id),id);
      send(5,'search','future'); failed(await checked(reply(5),'terminal future'),5);
      assert(terminals === 1,'malformed request did not terminalise');
      const terminalState = await inspect(), oldSettled = settled;
      control('resume');
      // Poll the selected export's finally, bounded independently of replies.
      await checked((async () => { while (settled === oldSettled) { await new Promise(r=>setTimeout(r,5)); fatal.check(); } })(),'held export settlement');
      await barrier(); const after = await inspect();
      assert(JSON.stringify(after.entries) === JSON.stringify(terminalState.entries),'new export after terminal resume');
      assert(after.liveFunctions === 0 && after.returns.at(-1) === name,'suspended export did not settle');
      assert(replies.size === 5 && terminals === 1,'duplicate/stale success after terminal');
      return {calls:after.calls, entries:after.entries.length};
    }
    control(mode === 'reject' ? 'reject' : 'resume');
    if (mode === 'reject') {
      for (const id of [2,3,4]) {
        const r = await checked(reply(id),'rejected export '+id); failed(r,id);
        assert(r.error.message.includes(name) && r.error.message.includes('fixture async rejection'),'wrong rejection cause '+name);
      }
      const c = await inspect();
      assert(c.entries.length === before.entries.length && c.liveFunctions === 0,'export after rejected '+name);
      send(5,'stats'); failed(await checked(reply(5),'future rejected export'),5);
      assert(terminals === 1,'rejected export not terminal');
      await barrier(); assert((await inspect()).entries.length === c.entries.length,'future reentered exports');
      return {calls:c.calls};
    }
    for (const id of [2,3,4]) responseShape(await checked(reply(id),'resumed '+id),id,true);
    assert(JSON.stringify(replyOrder) === '[1,2,3,4]','reply order after resume');
    if (activeOp === 'search') assert(JSON.parse(replies.get(2).value).text === 'first','active result');
    else assert(replies.get(2).value.diagnosticHeap === 73,'awaited diagnostic stats result');
    assert(JSON.parse(replies.get(3).value).text === 'queued','queued result');
    assert(replies.get(4).value.diagnosticHeap === 73,'queued stats result');
    const done = await inspect(); idle(done); serial(done);
    assert(done.returns[before.returns.length] === name, 'wrong held export return order '+name);
    assert(JSON.stringify(done.order) === JSON.stringify(activeOp === 'search' ? ['open','first','queued'] : ['open','queued']),'core queue order');
    // Ordinary domain errors must release ownership and permit later work.
    send(6,'search','fail'); send(7,'search','recovered');
    const domain = await checked(reply(6),'domain rejection'); responseShape(domain,6,false); code(domain.error,'test_failure');
    const recovery = await checked(reply(7),'domain recovery'); responseShape(recovery,7,true);
    assert(JSON.parse(recovery.value).text === 'recovered' && terminals === 0,'domain error poisoned worker');
    const samples = [];
    for (let i=0;i<3;i++) {
      const a = await inspect(), start = performance.now(), id = 10+i;
      send(id,'search','repeat'); responseShape(await checked(reply(id),'repeated operation'),id,true);
      const elapsed = performance.now()-start, b = await inspect(); idle(b); serial(b);
      assert(b.alloc-a.alloc === 2 && b.inputRelease-a.inputRelease === 2 && b.outputRelease-a.outputRelease === 2 && b.close-a.close === 1,'repeated handle counts');
      assert(b.calls.begin-a.calls.begin === 1 && b.calls.next-a.calls.next === 2 && b.calls.supply-a.calls.supply === 1,'repeated operation calls');
      assert(Number.isFinite(elapsed) && elapsed >= 0,'invalid repeated wall time');
      const calls = Object.fromEntries(Object.entries(b.calls).map(([key,value]) => [key,value-(a.calls[key] || 0)]));
      samples.push({elapsed,handles:b.alloc-a.alloc,exports:b.entries.length-a.entries.length,calls});
    }
    await barrier(); fatal.check();
    assert(waiters.size === 0 && fixtures.size === 0,'retained fixture waiters');
    return {samples,calls:(await inspect()).calls};
  } finally { w.terminate(); URL.revokeObjectURL(url); }
};
`
