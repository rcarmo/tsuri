// Tsuri search worker (TSURI-012.5). The entry runs it after TinyGo's
// wasm_exec.js in one blob worker. It fetches index objects below the
// index base for the core and relays the entry's calls to it.
'use strict';
(() => {
  let base = null;
  let memory = null;
  const stats = { requests: 0, bytes: 0 };
  const fail = (code, message) => ({ code, message });
  // read returns at most limit bytes of r's body without reading further.
  const read = async (r, limit, path) => {
    const over = () => fail('size_limit', path + ': more than ' + limit + ' bytes');
    if (Number(r.headers.get('content-length')) > limit) throw over();
    const rd = r.body.getReader(), parts = [];
    let n = 0;
    for (;;) {
      const { done, value } = await rd.read();
      if (done) break;
      n += value.length;
      stats.bytes += value.length;
      if (n > limit) {
        rd.cancel();
        throw over();
      }
      parts.push(value);
    }
    const b = new Uint8Array(n);
    n = 0;
    for (const p of parts) b.set(p, n), n += p.length;
    return b;
  };
  const PATH = /^(head\.json|manifests\/[0-9a-f]{64}\.json|(objects|fragments)\/[0-9a-f]{64}\.cbor\.gz)$/;

  // tsuriFetch is the core's fetcher: one GET of a public index path.
  globalThis.tsuriFetch = async (path, limit) => {
    if (!PATH.test(path)) throw fail('invalid_path', 'not an index path: ' + path);
    const url = new URL(path, base);
    let r;
    try {
      r = await fetch(url, { cache: path === 'head.json' ? 'no-cache' : 'default', credentials: 'same-origin', redirect: 'error' });
    } catch (e) {
      throw fail('fetch_failed', path + ': ' + e.message);
    }
    if (r.status === 404) throw fail('not_found', path);
    if (!r.ok) throw fail('fetch_failed', path + ': HTTP status ' + r.status);
    stats.requests++;
    return read(r, limit, path);
  };

  const settle = (id, p) => p.then(
    value => postMessage({ id, ok: true, value }),
    e => postMessage({ id, ok: false, error: { code: (e && e.code) || 'failed', message: (e && e.message) || String(e) } }));

  const ops = {
    async init(module, indexBase, headText) {
      if (base !== null) throw fail('failed', 'the worker is already started');
      base = indexBase;
      const go = new Go();
      const inst = await WebAssembly.instantiate(module, go.importObject);
      memory = inst.exports.memory;
      go.run(inst);
      if (!globalThis.tsuriCore) throw fail('worker_failed', 'the search core did not start');
      return JSON.parse(await globalThis.tsuriCore.open(headText));
    },
    // wasmMemory is the core's linear memory, which only grows: its peak.
    stats: async () => ({ requests: stats.requests, bytes: stats.bytes, wasmMemory: memory ? memory.buffer.byteLength : 0 }),
    search: (text, opts) => globalThis.tsuriCore.search(text, opts),
    data: (search, i) => globalThis.tsuriCore.data(search, i),
    release: sid => globalThis.tsuriCore.release(sid),
    analyseDocument: json => globalThis.tsuriCore.analyseDocument(json),
    analyseQuery: (text, profile) => globalThis.tsuriCore.analyseQuery(text, profile),
  };

  // The core owns one non-concurrent engine. Include every operation in
  // this queue so data/release cannot race a search suspended on a fetch.
  let queue = Promise.resolve();
  onmessage = ev => {
    const { id, op, args } = ev.data || {};
    const fn = Object.prototype.hasOwnProperty.call(ops, op) ? ops[op] : null;
    if (!fn) return postMessage({ id, ok: false, error: fail('invalid_call', 'unknown operation ' + op) });
    const p = queue.then(() => fn(...(args || [])));
    queue = p.catch(() => {});
    settle(id, p);
  };
})();
