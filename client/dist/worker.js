// Tsuri search worker (TSURI-012.5). Synchronous WASI Preview1 reactor driver
// with bounded parallel HTTP batching (concurrency 8) and zero JSPI dependency.
'use strict';
(() => {
  const MAX_CONCURRENCY = 24;
  let base = null;
  let memory = null;
  let core = null;
  let diagnosticHeap = null;
  let runtimeText = '';
  const fetchAbort = new AbortController();
  const stats = { requests: 0, bytes: 0 };
  const fail = (code, message) => ({ code, message });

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

  const PATH = /^(?:head\.json|(?:manifests|objects)\/[0-9a-f]{64}\.cbor\.gz)(?![\s\S])/;

  globalThis.tsuriFetch = async (path, limit) => {
    if (!PATH.test(path)) throw fail('invalid_path', 'not an index path: ' + path);
    const url = new URL(path, base);
    let r;
    try {
      r = await fetch(url, { cache: path === 'head.json' ? 'no-cache' : 'default', credentials: 'same-origin', redirect: 'error', signal: fetchAbort.signal });
    } catch (e) {
      throw fail('fetch_failed', path + ': ' + e.message);
    }
    if (r.status === 404) throw fail('not_found', path);
    if (!r.ok) throw fail('fetch_failed', path + ': HTTP status ' + r.status);
    stats.requests++;
    return read(r, limit, path);
  };

  const errorEnvelope = (error, code = "failed") => ({
    code: error && typeof error.code === "string" && error.code ? error.code : code,
    message: error && error.message ? String(error.message) : String(error) || "the search worker failed",
  });

  let terminal = null, active = null, queueHead = 0;
  const queue = [];
  const reply = (id, ok, value) => {
    try {
      postMessage(ok ? { id, ok: true, value } : { id, ok: false, error: value });
    } catch (error) {
      terminalise(error);
    }
  };
  const terminalise = error => {
    if (terminal) return;
    terminal = fail("worker_failed", errorEnvelope(error).message);
    fetchAbort.abort();
    try { postMessage({ type: "terminal", error: terminal }); } catch (_) {}
    if (active) {
      active.args = null;
      reply(active.id, false, terminal);
      active = null;
    }
    while (queueHead < queue.length) {
      const request = queue[queueHead];
      queue[queueHead++] = null;
      request.args = null;
      reply(request.id, false, terminal);
    }
    queue.length = queueHead = 0;
  };

  const reactorCore = (exports, headText, prefetched) => {
    const e = exports, encoder = new TextEncoder(), decoder = new TextDecoder('utf-8', { fatal: true });
    const hasBatch = typeof e.next_batch === 'function';
    const hasInputSpan = typeof e.input_span === 'function';
    const hasOutputSpan = typeof e.output_span === 'function';
    let bootstrap = encoder.encode(headText);
    const pre = new Map(prefetched ? Object.entries(prefetched) : []);

    const fatal = message => { terminalise(fail('worker_failed', message)); throw terminal; };
    const invoke = (name, ...args) => {
      if (terminal) throw terminal;
      try {
        const value = e[name](...args);
        if (terminal) throw terminal;
        return value;
      } catch (error) {
        terminalise(fail('worker_failed', name + ': ' + errorEnvelope(error).message + ' (WASM bytes: ' + memory.buffer.byteLength + ')' + (runtimeText ? ': ' + runtimeText : '')));
        throw terminal;
      }
    };
    const integer = n => Number.isInteger(n) && n >= 0 && n <= 0xffffffff;
    const unpackSpan = raw => {
      const s = BigInt(raw);
      return { pointer: Number(s & 0xffffffffn) >>> 0, length: Number((s >> 32n) & 0xffffffffn) >>> 0 };
    };
    const coordinates = (prefix, handle) => {
      let pointer, length;
      if (prefix === 'input' ? hasInputSpan : hasOutputSpan) {
        ({ pointer, length } = unpackSpan(invoke(prefix + '_span', handle)));
      } else {
        length = invoke(prefix + '_len', handle) >>> 0;
        pointer = invoke(prefix + '_ptr', handle) >>> 0;
      }
      if (length && (!pointer || pointer + length > memory.buffer.byteLength)) fatal('invalid reactor buffer span');
      return { pointer, length };
    };
    const withInput = (bytes, fn) => {
      if (bytes.byteLength > 0x7fffffff) fatal('reactor input exceeds wasm32 signed int');
      const handle = invoke('input_alloc', bytes.byteLength) >>> 0;
      if (!handle) fatal('reactor input refused');
      try {
        const { pointer, length } = coordinates('input', handle);
        if (length !== bytes.byteLength) fatal('reactor input length changed');
        new Uint8Array(memory.buffer, pointer, length).set(bytes);
        return fn(handle);
      } finally {
        if (!terminal) invoke('input_release', handle);
      }
    };
    const readOutput = () => {
      const handle = invoke('output_handle') >>> 0;
      if (!handle) fatal('reactor output missing');
      try {
        const { pointer, length } = coordinates('output', handle);
        try { return decoder.decode(new Uint8Array(memory.buffer, pointer, length)); }
        catch (_) { fatal('invalid reactor UTF-8'); }
      } finally {
        if (!terminal) invoke('output_release', handle);
      }
    };
    const parse = text => { try { return JSON.parse(text); } catch (_) { fatal('invalid reactor JSON'); } };
    const status = code => {
      if (code === 4) {
        const error = parse(readOutput());
        if (!error || typeof error.code !== 'string' || !error.code || typeof error.message !== 'string' || !error.message) fatal('invalid reactor error');
        throw error;
      }
      if (code === 0) fatal('reactor protocol misuse');
      return code;
    };
    const validNeed = need => need && integer(need.kind) && integer(need.tokenLow) && integer(need.tokenHigh) &&
      Number.isSafeInteger(need.limit) && need.limit >= 1 && typeof need.path === 'string' && PATH.test(need.path);

    const resolveNeed = async need => {
      if (need.path === 'head.json' && bootstrap !== null) {
        const b = bootstrap;
        bootstrap = null;
        return { bytes: b, mode: 0 };
      }
      if (pre.has(need.path)) {
        const b = pre.get(need.path);
        pre.delete(need.path);
        if (b instanceof Uint8Array && b.byteLength <= need.limit) {
          stats.requests++;
          stats.bytes += b.byteLength;
          return { bytes: b, mode: 0 };
        }
      }
      try {
        const bytes = await globalThis.tsuriFetch(need.path, need.limit);
        return { bytes, mode: 0 };
      } catch (error) {
        return { bytes: encoder.encode(JSON.stringify(errorEnvelope(error, 'fetch_failed'))), mode: 1 };
      }
    };

    const drive = async (kind, args) => {
      let op = 0;
      try {
        const start = withInput(encoder.encode(JSON.stringify(args)), input => invoke('begin', kind, input));
        op = invoke('operation_handle') >>> 0;
        if (status(start) !== 1 || !op) fatal('invalid reactor begin');
        for (;;) {
          const code = status(invoke(hasBatch ? 'next_batch' : 'next', op));
          if (code === 3) return readOutput();
          if (code !== 2) fatal('reactor finished without a result');
          const raw = parse(readOutput());
          const needs = Array.isArray(raw) ? raw : [raw];
          if (needs.length === 0 || !needs.every(validNeed)) fatal('invalid reactor need');

          if (needs.length === 1) {
            const need = needs[0];
            const { bytes, mode } = await resolveNeed(need);
            if (terminal) throw terminal;
            const supplied = withInput(bytes, input => invoke('supply', op, need.kind, need.tokenLow, need.tokenHigh, input, mode));
            if (status(supplied) !== 1) fatal('invalid reactor supply');
            continue;
          }

          // Bounded parallel fetch pool (MAX_CONCURRENCY = 8), supplying into WASM in deterministic order.
          const results = new Array(needs.length);
          let nextIdx = 0;
          const workerCount = Math.min(MAX_CONCURRENCY, needs.length);
          await Promise.all(Array.from({ length: workerCount }, async () => {
            while (!terminal) {
              const i = nextIdx++;
              if (i >= needs.length) break;
              results[i] = await resolveNeed(needs[i]);
            }
          }));
          if (terminal) throw terminal;
          for (let i = 0; i < needs.length; i++) {
            const need = needs[i], { bytes, mode } = results[i];
            const supplied = withInput(bytes, input => invoke('supply', op, need.kind, need.tokenLow, need.tokenHigh, input, mode));
            // Note: if an earlier supply failed with domain error (code === 4), status() throws that domain error cleanly!
            if (status(supplied) !== 1) fatal('invalid reactor supply');
          }
        }
      } finally {
        if (kind === 1) bootstrap = null;
        if (op && !terminal) invoke('close_operation', op);
      }
    };

    return {
      open: () => drive(1, []),
      search: (text, opts) => drive(2, [text, opts]),
      data: reference => drive(3, [reference]),
      dataBatch: async references => {
        try {
          const out = JSON.parse(await drive(8, references));
          return out.map(value => ({ ok: true, value }));
        } catch (_) {
          // Per-item fallback preserves independent error codes when one reference in a batch fails.
          const settled = [];
          for (const ref of references) {
            try { settled.push({ ok: true, value: JSON.parse(await drive(3, [ref])) }); }
            catch (err) { settled.push({ ok: false, error: errorEnvelope(err) }); }
          }
          return settled;
        }
      },
      analyseDocument: json => drive(4, [json]),
      analyseQuery: (text, profile) => drive(5, [text, profile]),
      diagnosticHeap: () => Number(invoke('reactor_heap_alloc')),
      diagnosticGC: () => invoke('reactor_gc_cycles'),
    };
  };

  const runtimeImports = new Set([
    "wasi_snapshot_preview1.sched_yield", "wasi_snapshot_preview1.proc_exit",
    "wasi_snapshot_preview1.args_get", "wasi_snapshot_preview1.args_sizes_get",
    "wasi_snapshot_preview1.clock_res_get", "wasi_snapshot_preview1.clock_time_get",
    "wasi_snapshot_preview1.environ_get", "wasi_snapshot_preview1.environ_sizes_get",
    "wasi_snapshot_preview1.fd_write", "wasi_snapshot_preview1.random_get",
    "wasi_snapshot_preview1.fd_close", "wasi_snapshot_preview1.fd_read",
    "wasi_snapshot_preview1.fd_fdstat_get", "wasi_snapshot_preview1.fd_fdstat_set_flags",
    "wasi_snapshot_preview1.fd_prestat_get", "wasi_snapshot_preview1.fd_prestat_dir_name",
  ]);

  const ops = {
    async init(module, indexBase, headText, prefetched) {
      if (base !== null) throw fail("failed", "the worker is already started");
      base = indexBase;
      try {
        for (const imp of WebAssembly.Module.imports(module)) {
          if (imp.kind !== 'function' || !runtimeImports.has(imp.module + '.' + imp.name)) {
            throw fail('worker_failed', 'unexpected reactor import: ' + imp.module + '.' + imp.name);
          }
        }
        const go = new Go();
        const originalWrite = go.importObject.wasi_snapshot_preview1.fd_write;
        go.importObject.wasi_snapshot_preview1.fd_write = (fd, iovs, count, written) => {
          if ((fd === 1 || fd === 2) && memory) {
            try {
              const view = new DataView(memory.buffer), parts = [];
              for (let i = 0; i < Math.min(count >>> 0, 16); i++) {
                const ptr = view.getUint32((iovs >>> 0) + i * 8, true);
                const len = view.getUint32((iovs >>> 0) + i * 8 + 4, true);
                parts.push(new TextDecoder().decode(new Uint8Array(memory.buffer, ptr, Math.min(len, 2048))));
              }
              runtimeText = (runtimeText + parts.join('')).slice(-2048);
            } catch (_) {}
          }
          return originalWrite(fd, iovs, count, written);
        };
        const inst = await WebAssembly.instantiate(module, go.importObject);
        if (terminal) throw terminal;
        let e = inst.exports;
        for (const name of ['_initialize','reactor_version','input_alloc','input_ptr','input_len','input_release','begin','operation_handle','next','supply','output_handle','output_ptr','output_len','output_release','close_operation','cancel_operation']) {
          if (typeof e[name] !== 'function') throw fail('worker_failed', 'missing reactor export: ' + name);
        }
        if (e._start || !(e.memory instanceof WebAssembly.Memory)) throw fail('worker_failed', 'not a reactor');
        memory = e.memory;
        await go.run(inst);
        if (terminal) throw terminal;
        e = go.exports;
        if (e.reactor_version() !== 1) throw fail('worker_failed', 'unsupported reactor ABI');
        diagnosticHeap = typeof e.reactor_heap_alloc === 'function' ? e.reactor_heap_alloc : null;
        core = reactorCore(e, headText, prefetched);
      } catch (error) {
        terminalise(error);
        throw terminal;
      }
      return JSON.parse(await core.open());
    },
    stats: async () => ({
      requests: stats.requests,
      bytes: stats.bytes,
      wasmMemory: memory ? memory.buffer.byteLength : 0,
      ...(diagnosticHeap ? { diagnosticHeap: core.diagnosticHeap(), diagnosticGC: core.diagnosticGC() } : {}),
    }),
    search: (text, opts) => core.search(text, opts),
    data: reference => core.data(reference),
    dataBatch: references => core.dataBatch(references),
    analyseDocument: json => core.analyseDocument(json),
    analyseQuery: (text, profile) => core.analyseQuery(text, profile),
  };

  const drain = async () => {
    if (active || terminal) return;
    while (queueHead < queue.length && !terminal) {
      const request = queue[queueHead];
      queue[queueHead++] = null;
      if (queueHead * 2 >= queue.length) {
        queue.splice(0, queueHead);
        queueHead = 0;
      }
      active = request;
      let ok = true, value;
      try {
        const args = request.args;
        request.args = null;
        value = await ops[request.op](...args);
      } catch (error) {
        ok = false;
        value = errorEnvelope(error);
      }
      if (terminal || active !== request) return;
      reply(request.id, ok, value);
      if (terminal) return;
      active = null;
    }
  };

  onmessage = ev => {
    const { id, op, args } = ev.data || {};
    if (!Number.isSafeInteger(id) || id <= 0) {
      terminalise(fail("worker_failed", "invalid search worker request id"));
      return;
    }
    if (terminal) return reply(id, false, terminal);
    if (!Object.prototype.hasOwnProperty.call(ops, op)) {
      return reply(id, false, fail("invalid_call", "unknown operation " + op));
    }
    if (!Array.isArray(args)) return reply(id, false, fail("invalid_call", "operation arguments must be an array"));
    queue.push({ id, op, args });
    void drain();
  };
})();
