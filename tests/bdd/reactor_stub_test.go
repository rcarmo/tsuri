//go:build bdd

package bdd

// The fixture uses scalar exports and real growable memory. It checks worker
// ownership and dispatch, not WASM code generation or browser performance.
// Status values: 0 misuse, 1 ok, 2 need, 3 result, 4 error, 5 done.
const reactorStub = `
const config = globalThis.fixtureConfig || {};
const memory = new WebAssembly.Memory({initial: 1});
const enc = new TextEncoder(), dec = new TextDecoder();
const counts = {alloc: 0, inputRelease: 0, outputRelease: 0, close: 0, supply: 0,
  initialised: 0, runs: 0, liveInput: 0, liveOutput: 0, liveOp: 0, peak: 0, order: []};
let inputLength = 0, outputLength = 0, args, kind, step, supplied;
const output = value => {
  if (counts.liveOutput) throw new Error('output retained');
  const bytes = enc.encode(JSON.stringify(value));
  new Uint8Array(memory.buffer, 32768, bytes.length).set(bytes);
  outputLength = bytes.length; counts.liveOutput++; return 1;
};
const e = {
  memory, _initialize() { if (config.init_trap) throw new Error('fixture initialise trap'); counts.initialised++; }, reactor_version() { return config.version ? 2 : 1; },
  input_alloc(n) { if (counts.liveInput) throw new Error('input retained');
    counts.alloc++; counts.liveInput++; inputLength = n; return 1; },
  input_ptr(h) { if (h !== 1) throw new Error('input handle'); return 1024; },
  input_len() { return inputLength; },
  input_release() { if (--counts.liveInput !== 0) throw new Error('input release'); counts.inputRelease++; },
  begin(k, h) {
    if (counts.initialised !== 1 || h !== 1 || counts.liveOp) throw new Error('begin misuse');
    kind = k; args = JSON.parse(dec.decode(new Uint8Array(memory.buffer, 1024, inputLength)));
    counts.liveOp++; counts.peak = Math.max(counts.peak, counts.liveOp); step = 0; supplied = false;
    counts.order.push(k === 1 ? 'open' : k === 3 ? 'data' : args[0]); return 1;
  },
  operation_handle() { return 1; },
  next(op) {
    if (op !== 1 || !counts.liveOp) throw new Error('operation handle');
    if (config.misuse) return 0;
    if (config.done) return 5;
    if (args[0] === 'trap' && supplied) throw new WebAssembly.RuntimeError('fixture export trap');
    if (kind === 1 && step++ === 0) {
      output({kind: 1, tokenLow: 7, tokenHigh: 9, path: 'head.json', limit: 4096}); return 2;
    }
    if (kind !== 1 && !supplied && kind !== 3) {
      output({kind: 2, tokenLow: 7, tokenHigh: 9, path: 'objects/' + 'a'.repeat(64) + '.cbor.gz', limit: 4096}); return 2;
    }
    if (args[0] === 'fail' || kind === 3) {
      output({code: kind === 3 ? 'data_failure' : 'test_failure', message: 'ordinary domain failure'}); return 4;
    }
    output(kind === 1 ? ['en'] : {total: 0, results: [], text: args[0]}); return 3;
  },
  supply(op, k, low, high, h, mode) {
    if (op !== 1 || low !== 7 || high !== 9 || h !== 1 || mode !== 0 || k !== (kind === 1 ? 1 : 2))
      throw new Error('supply ABI');
    const text = dec.decode(new Uint8Array(memory.buffer, 1024, inputLength));
    if (text !== (kind === 1 ? '{}' : 'bytes')) throw new Error('copied supply bytes');
    counts.supply++; supplied = true; return 1;
  },
  output_handle() { return 1; }, output_ptr() { return 32768; }, output_len() { return outputLength; },
  output_release() { if (--counts.liveOutput !== 0) throw new Error('output release'); counts.outputRelease++; },
  close_operation() { if (--counts.liveOp !== 0) throw new Error('operation release'); counts.close++; },
  cancel_operation() { counts.liveOp = 0; }
};
if (config.missing) delete e.supply;
if (config.start) e._start = () => {};
WebAssembly.Module.imports = () => config.import ? [{module: 'env', name: 'forbidden', kind: 'function'}]
  : [{module: 'wasi_snapshot_preview1', name: 'fd_write', kind: 'function'}];
WebAssembly.instantiate = async (_, imports) => {
  if (typeof imports.wasi_snapshot_preview1.fd_write !== 'function') throw new Error('missing fixture import');
  return {exports: e};
};
globalThis.Go = class {
  constructor() { this.importObject = {wasi_snapshot_preview1: {fd_write() { return 0; }}}; }
  async run(inst) {
    counts.runs++;
    this.exports = inst.exports;
    await this.exports._initialize();
  }
};
let settleFetch;
globalThis.tsuriFetch = undefined;
const fixtureFetches = [];
globalThis.fetch = async (url, options) => {
  fixtureFetches.push({path: new URL(url).pathname.slice(1), cache: options.cache});
  if (config.hold) {
    postMessage({fixture: 'fetch-entered'});
    // Intentionally ignore abort: tests require stale settlement to be fenced.
    await new Promise(resolve => { settleFetch = resolve; });
  } else await new Promise(resolve => setTimeout(resolve, 20));
  memory.grow(1); return new Response('bytes');
};
addEventListener('unhandledrejection', () => postMessage({fixture: 'unhandled'}));
addEventListener('message', event => {
  const data = event.data;
  if (!data || !data.fixtureControl) return;
  event.stopImmediatePropagation();
  if (data.fixtureControl === 'paths') {
    (async () => {
      const paths = ['head.json', 'manifests/'+'a'.repeat(64)+'.cbor.gz', 'objects/'+'b'.repeat(64)+'.cbor.gz'];
      const forbidden = ['manifests/'+'a'.repeat(64)+'.json', 'fragments/'+'b'.repeat(64)+'.cbor.gz', paths[2]+'?x=1', paths[2]+'#x', paths[2]+'\n', paths[2]+'\r', '/'+paths[2], '../'+paths[2], paths[2].toUpperCase()];
      for (const path of paths) {
        const b = await globalThis.tsuriFetch(path, 5);
        if (new TextDecoder().decode(b) !== 'bytes') throw new Error('path bytes');
      }
      for (const path of forbidden) {
        let caught = false;
        try { await globalThis.tsuriFetch(path, 5); } catch (error) { caught = error.code === 'invalid_path'; }
        if (!caught) throw new Error('admitted path: '+JSON.stringify(path));
      }
      if (JSON.stringify(fixtureFetches) !== JSON.stringify(paths.map(path => ({path,cache:path==='head.json'?'no-cache':'default'})))) throw new Error('fetch admission/cache policy');
      let limited = false;
      try { await globalThis.tsuriFetch(paths[2],4); } catch (error) { limited = error.code === 'size_limit'; }
      if (!limited) throw new Error('path limit');
      postMessage({fixture:'paths',value:{ok:true,allowed:paths.length,rejected:forbidden.length,limited,requests:fixtureFetches}});
    })().catch(error => postMessage({fixture:'paths',value:{ok:false,message:String(error)}}));
  }
  if (data.fixtureControl === 'settle') settleFetch();
  if (data.fixtureControl === 'inspect') postMessage({fixture: 'inspect', value: {...counts, memory: memory.buffer.byteLength}});
  if (data.fixtureControl === 'barrier') setTimeout(() => postMessage({fixture: 'barrier'}), 0);
});
`

// Browser wall time and scalar allocation/release counters are observable here.
// No JS heap/CPU profiler or real-reactor allocation budget is represented.
const reactorBrowserHarness = `
const reactorCheck = async (scenario, source) => {
  const config = {[scenario]: true}; if (scenario === 'stale') config.hold = true;
  const url = URL.createObjectURL(new Blob(['globalThis.fixtureConfig = '+JSON.stringify(config)+';\n', source], {type:'text/javascript'}));
  let w, terminals = 0;
  const replies = new Map(), waiters = new Map(), fixtures = new Map(), sent = new Set();
  const fatal = fatalObserver(), checked = (p, label) => fatal.checked(p, label);
  const reply = id => replies.has(id) ? Promise.resolve(replies.get(id)) : new Promise(r => waiters.set(id, r));
  const fixture = name => new Promise(r => { assert(!fixtures.has(name), 'duplicate fixture waiter'); fixtures.set(name, r); });
  const control = name => w.postMessage({fixtureControl:name});
  const inspect = async () => { const p = fixture('inspect'); control('inspect'); return checked(p, 'inspect'); };
  const barrier = async () => { const p = fixture('barrier'); control('barrier'); await checked(p, 'barrier'); };
  const send = (id, op, ...args) => { sent.add(id); w.postMessage({id, op, args}); };
  const failed = (r, id) => { responseShape(r,id,false); code(r.error,'worker_failed'); };
  try {
    w = new Worker(url);
    w.onerror = event => fatal.fail(new Error(event.message));
    w.onmessageerror = () => fatal.fail(new Error('worker messageerror'));
    w.onmessage = ({data}) => { try {
      if (has(data,'fixture')) {
        assert(data.fixture !== 'unhandled','unhandled rejection');
        const r = fixtures.get(data.fixture); assert(r, 'unexpected fixture '+data.fixture);
        fixtures.delete(data.fixture); r(data.value); return;
      }
      if (data.type === 'terminal') { terminalShape(data); assert(++terminals === 1,'duplicate terminal'); return; }
      assert(sent.has(data.id) && !replies.has(data.id),'unknown/duplicate reply');
      responseShape(data,data.id,data.ok === true); replies.set(data.id,data);
      if (waiters.has(data.id)) { waiters.get(data.id)(data); waiters.delete(data.id); }
    } catch(error) { fatal.fail(error); } };
    const started = performance.now();
    send(1,'init',{},location.origin+'/', '{}');
    const init = await checked(reply(1),'init');
    if (['missing','version','import','start','init_trap','misuse','done'].includes(scenario)) {
      failed(init,1); send(2,'stats'); failed(await checked(reply(2),'future init failure'),2);
      assert(terminals === 1,'init terminal absent'); return;
    }
    responseShape(init,1,true); assert(JSON.stringify(init.value) === '["en"]','open result');
    const initial = await inspect();
    assert(initial.runs === 1 && initial.initialised === 1 && initial.close === 1 && initial.supply === 1,'normal run/bootstrap');
    if (scenario === 'paths') {
      const p = fixture('paths'); control('paths'); const value = await checked(p,'canonical public paths');
      assert(value.ok && value.allowed === 3 && value.rejected === 9, 'A-SC006-R104: '+JSON.stringify(value));
      return value;
    }
    if (scenario === 'queue') {
      send(2,'search','first'); send(3,'search','fail'); send(4,'data'); send(5,'search','last'); send(6,'stats');
      const r = await checked(Promise.all([2,3,4,5,6].map(reply)),'queue');
      responseShape(r[0],2,true); assert(JSON.parse(r[0].value).text === 'first','first result');
      responseShape(r[1],3,false); code(r[1].error,'test_failure');
      responseShape(r[2],4,false); code(r[2].error,'data_failure');
      responseShape(r[3],5,true); assert(JSON.parse(r[3].value).text === 'last','recovery result');
      responseShape(r[4],6,true);
      const c = await inspect();
      assert(c.peak === 1 && JSON.stringify(c.order) === '["open","first","fail","data","last"]','serial order');
      assert(c.alloc === 9 && c.inputRelease === 9 && c.outputRelease === 9 && c.close === 5 && c.supply === 4,'release counts');
      assert(c.liveInput === 0 && c.liveOutput === 0 && c.liveOp === 0,'live reactor resources');
      assert(r[4].value.requests === 3 && r[4].value.bytes === 15 && r[4].value.wasmMemory === 4*65536 && c.memory === 4*65536,'memory growth/stats');
      assert(Number.isFinite(performance.now()-started) && performance.now()-started >= 0,'wall time');
      assert(terminals === 0,'domain error poisoned reactor');
      // Setup is excluded from repeated operation timing and handle budgets.
      const samples = [];
      for (let i = 0; i < 3; i++) {
        const before = await inspect(), start = performance.now(), id = 10+i;
        send(id,'search','repeat');
        responseShape(await checked(reply(id),'repeat search'),id,true);
        const elapsed = performance.now()-start, after = await inspect();
        assert(Number.isFinite(elapsed) && elapsed >= 0,'repeat wall time');
        assert(after.alloc-before.alloc === 2 && after.inputRelease-before.inputRelease === 2
          && after.outputRelease-before.outputRelease === 2 && after.close-before.close === 1,
          'repeat handle allocation/release budget');
        assert(after.liveInput === 0 && after.liveOutput === 0 && after.liveOp === 0,'repeat live resources');
        samples.push({elapsed, allocations: after.alloc-before.alloc, memory: after.memory});
      }
      await barrier(); fatal.check(); return {samples};
    } else {
      if (scenario === 'stale') {
        const entered = fixture('fetch-entered'); send(2,'search','hold'); send(3,'search','queued');
        await checked(entered,'fetch entered'); await barrier(); assert(!replies.has(2) && !replies.has(3),'fetch did not hold queue');
        w.postMessage({id:0,op:'stats',args:[]});
      } else { send(2,'search','trap'); send(3,'search','queued'); }
      failed(await checked(reply(2),'active terminal'),2); failed(await checked(reply(3),'queued terminal'),3);
      const before = await inspect();
      send(4,'search','new'); failed(await checked(reply(4),'future terminal'),4);
      if (scenario === 'stale') { control('settle'); await barrier(); }
      const after = await inspect();
      assert(after.alloc === before.alloc && after.supply === before.supply && after.close === before.close,'stale export after terminal');
      assert(JSON.stringify(after.order) === JSON.stringify(['open', scenario === 'stale' ? 'hold' : 'trap']),'terminal core re-entry');
      assert(terminals === 1,'terminal count');
      // Terminal instances retain their last scalar state until Worker teardown.
    }
    await barrier(); assert(waiters.size === 0 && fixtures.size === 0,'fixture waiters retained'); fatal.check();
  } finally { if (w) w.terminate(); URL.revokeObjectURL(url); }
};
`
