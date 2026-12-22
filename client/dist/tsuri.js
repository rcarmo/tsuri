// Tsuri browser client entry (TSURI-012.7). The bootstrap verifies this
// file against the search head, imports it and calls start(). The build
// writes the digests of the other client assets below, so they are
// verified before they run.
const ASSETS = {"core.wasm":{"digest":"4858241c86a6b4dde4ceeb4ec4ea766aa084c0df342f8b179ee88ec5613687b7","size":892941},"wasm_exec.js":{"digest":"ff6c5cf42d1d932d3a5045bebc0807bf2e86d4dde5b1fd7db55fae5cb8b6d62f","size":3955},"worker.js":{"digest":"539c0acac7c97fb3ba485ecc92a724827b26b0d35352c18074bfb36836208483","size":15460}};
const SUPPORTED_MAJOR = 3;

const fail = (code, message) => Object.assign(new Error(message), { code });
const normalise = (error, code) => {
  if (error && typeof error.code === "string" && error.code &&
      typeof error.message === "string" && error.message) return error;
  const message = error && error.message ? String(error.message) : String(error);
  if (error && typeof error === "object" && typeof error.message === "string" && error.message) {
    try {
      Object.defineProperty(error, "code", { value: code, configurable: true });
      return error;
    } catch (_) { /* A frozen boundary error needs a wrapper. */ }
  }
  const wrapped = fail(code, message || "the search client failed");
  if (error && error.name) wrapped.name = error.name;
  wrapped.cause = error;
  return wrapped;
};
const has = (value, key) => Object.prototype.hasOwnProperty.call(value, key);
const errorShape = error => error && typeof error === "object" &&
  typeof error.code === "string" && error.code.length > 0 &&
  typeof error.message === "string" && error.message.length > 0;
const fields = (value, keys) => Object.keys(value).length === keys.length && keys.every(key => has(value, key));

async function sha256(bytes) {
  const subtle = globalThis.crypto && globalThis.crypto.subtle;
  if (subtle) {
    const d = new Uint8Array(await subtle.digest('SHA-256', bytes));
    return Array.from(d, x => x.toString(16).padStart(2, '0')).join('');
  }
  return sha256js(bytes);
}

// SHA-256 for pages without crypto.subtle (plain HTTP on a LAN). The
// constants are the fractional parts of the cube and square roots of the
// first primes, as FIPS 180-4 defines them.
function sha256js(data) {
  const P = [], K = [], h = [];
  for (let c = 2; P.length < 64; c++) if (P.every(p => c % p)) P.push(c);
  const frac = x => (x % 1) * 2 ** 32 >>> 0;
  P.forEach((p, i) => { K[i] = frac(Math.cbrt(p)); if (i < 8) h[i] = frac(Math.sqrt(p)); });
  const n = data.length, t = ((n + 72) >> 6) << 6;
  const buf = new Uint8Array(t), w = new Uint32Array(64);
  buf.set(data);
  buf[n] = 128;
  const dv = new DataView(buf.buffer);
  dv.setUint32(t - 8, Math.floor(n / 2 ** 29));
  dv.setUint32(t - 4, n << 3);
  const r = (x, s) => (x >>> s) | (x << (32 - s));
  for (let o = 0; o < t; o += 64) {
    for (let i = 0; i < 64; i++) {
      const a = w[i - 15], b = w[i - 2];
      w[i] = i < 16 ? dv.getUint32(o + 4 * i) : w[i - 16] + (r(a, 7) ^ r(a, 18) ^ (a >>> 3)) + w[i - 7] + (r(b, 17) ^ r(b, 19) ^ (b >>> 10));
    }
    let [a, b, c, d, e, f, g, k] = h;
    for (let i = 0; i < 64; i++) {
      const t1 = k + (r(e, 6) ^ r(e, 11) ^ r(e, 25)) + ((e & f) ^ (~e & g)) + K[i] + w[i];
      const t2 = (r(a, 2) ^ r(a, 13) ^ r(a, 22)) + ((a & b) ^ (a & c) ^ (b & c));
      k = g; g = f; f = e; e = (d + t1) >>> 0; d = c; c = b; b = a; a = (t1 + t2) >>> 0;
    }
    [a, b, c, d, e, f, g, k].forEach((x, i) => { h[i] = (h[i] + x) >>> 0; });
  }
  return h.map(x => x.toString(16).padStart(8, '0')).join('');
}


// read returns at most limit bytes of r's body, failing with code
// without reading further when there are more.
async function read(r, limit, code, what) {
  const over = () => fail(code, what + ' exceeds ' + limit + ' bytes');
  if (Number(r.headers.get('content-length')) > limit) throw over();
  const rd = r.body.getReader(), parts = [];
  let n = 0;
  for (;;) {
    const { done, value } = await rd.read();
    if (done) break;
    n += value.length;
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
}

async function fetchAsset(base, name) {
  const want = ASSETS[name];
  if (!want) throw fail('invalid_client', 'the client names no ' + name);
  let r;
  try {
    r = await fetch(new URL(name, base), { credentials: 'same-origin', redirect: 'error' });
  } catch (e) {
    throw fail('client_unavailable', 'cannot read ' + name + ': ' + e.message);
  }
  if (!r.ok) throw fail('client_unavailable', name + ' answered HTTP ' + r.status);
  const b = await read(r, want.size, 'client_digest', name);
  if (b.length !== want.size || await sha256(b) !== want.digest) {
    throw fail('client_digest', name + ' does not match the client build');
  }
  return b;
}

const ESCAPES = { '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' };
const escapeHTML = s => s.replace(/[&<>"']/g, c => ESCAPES[c]);

// highlightHTML returns text as HTML with each highlight, in UTF-16
// offsets, in a <mark>. Everything else is escaped text.
export function highlightHTML(text, highlights) {
  const t = String(text);
  const hs = (highlights || [])
    .map(h => ({ start: h.start | 0, end: h.end | 0 }))
    .filter(h => h.start >= 0 && h.end > h.start && h.end <= t.length)
    .sort((a, b) => a.start - b.start || a.end - b.end);
  let out = '', at = 0;
  for (const h of hs) {
    if (h.start < at) continue; // overlapping: keep the first
    out += escapeHTML(t.slice(at, h.start)) + '<mark>' + escapeHTML(t.slice(h.start, h.end)) + '</mark>';
    at = h.end;
  }
  return out + escapeHTML(t.slice(at));
}

export async function start(options) {
  try {
    return await startClient(options);
  } catch (error) {
    throw normalise(error, "client_failed");
  }
}

const PUBLIC_PATH = /^(?:manifests|objects)\/[0-9a-f]{64}\.cbor\.gz(?![\s\S])/;
async function tryPrefetch(base, ref) {
  if (!ref || typeof ref.path !== 'string' || !PUBLIC_PATH.test(ref.path) || !Number.isSafeInteger(ref.size) || ref.size < 1) return null;
  try {
    const r = await fetch(new URL(ref.path, base), { credentials: 'same-origin', redirect: 'error' });
    if (!r.ok) return null;
    const b = await read(r, ref.size, 'size_limit', ref.path);
    return [ref.path, b];
  } catch (_) { return null; }
}

async function startClient({ headURL, head, headText, assetBase, profile }) {
  if (!head || head.format_major !== SUPPORTED_MAJOR) {
    throw fail('incompatible_format', 'this client reads format ' + SUPPORTED_MAJOR + ', the index is format ' + (head && head.format_major));
  }
  const base = new URL(".", headURL).href;
  const prefetchTasks = [];
  if (head.manifest) prefetchTasks.push(tryPrefetch(base, head.manifest));
  if (Array.isArray(head.profiles) && head.profiles.length > 0) {
    const docLang = typeof document !== 'undefined' && document.documentElement && document.documentElement.lang
      ? document.documentElement.lang.split('-')[0].toLowerCase() : '';
    const targetProf = profile || docLang || (head.profiles.length === 1 ? head.profiles[0].name : '');
    const pRef = targetProf && head.profiles.find(p => p && p.name === targetProf);
    if (pRef) prefetchTasks.push(tryPrefetch(base, pRef));
  }
  const [[wasm, exec, worker], prefetchedEntries] = await Promise.all([
    Promise.all(['core.wasm', 'wasm_exec.js', 'worker.js'].map(n => fetchAsset(assetBase, n))),
    Promise.all(prefetchTasks),
  ]);
  const module = await WebAssembly.compile(wasm);
  const prefetched = {};
  const transfer = [];
  for (const item of prefetchedEntries) {
    if (item) {
      prefetched[item[0]] = item[1];
      transfer.push(item[1].buffer);
    }
  }
  const dec = new TextDecoder('utf-8', { fatal: true });
  const src = dec.decode(exec) + '\n;\n' + dec.decode(worker);
  const url = URL.createObjectURL(new Blob([src], { type: 'text/javascript' }));
  let w;
  try {
    w = new Worker(url);
  } finally {
    URL.revokeObjectURL(url);
  }
  const pending = new Map();
  let next = 0, terminal = null;
  const stop = error => {
    if (terminal) return terminal;
    terminal = error;
    try { w.terminate(); } finally {
      for (const p of pending.values()) p.reject(terminal);
      pending.clear();
    }
    return terminal;
  };
  const workerFailure = message => stop(fail("worker_failed", message || "the search worker failed"));
  const callTransfer = (op, args, xfer) => new Promise((resolve, reject) => {
    if (terminal) return reject(terminal);
    const id = ++next;
    pending.set(id, { resolve, reject });
    try {
      if (xfer && xfer.length > 0) w.postMessage({ id, op, args }, xfer);
      else w.postMessage({ id, op, args });
    } catch (error) {
      if (error && error.name === "DataCloneError") {
        pending.delete(id);
        reject(normalise(error, "clone_failed"));
      } else {
        workerFailure(error && error.message);
      }
    }
  });
  const call = (op, ...args) => callTransfer(op, args, null);
  let profiles;
  try {
    w.onmessage = ev => {
      if (terminal) return;
      const data = ev.data;
      if (data && typeof data === "object" && fields(data, ["type", "error"]) &&
          data.type === "terminal" && errorShape(data.error) && data.error.code === "worker_failed") {
        workerFailure(data.error.message);
        return;
      }
      const valid = data && typeof data === "object" && Number.isSafeInteger(data.id) && data.id > 0 &&
        ((data.ok === true && fields(data, ["id", "ok", "value"])) ||
         (data.ok === false && fields(data, ["id", "ok", "error"]) && errorShape(data.error)));
      if (!valid) {
        workerFailure("invalid search worker response");
        return;
      }
      const p = pending.get(data.id);
      if (!p) return;
      pending.delete(data.id);
      if (data.ok) p.resolve(data.value);
      else p.reject(fail(data.error.code, data.error.message));
    };
    w.onerror = ev => workerFailure(ev.message);
    w.onmessageerror = ev => workerFailure(ev.message || "cannot decode search worker response");
    const initArgs = transfer.length > 0 ? [module, base, headText, prefetched] : [module, base, headText];
    profiles = await callTransfer("init", initArgs, transfer);
  } catch (error) {
    throw stop(normalise(error, "client_failed"));
  }

  let dataQueue = [];
  let dataScheduled = false;
  const flushDataQueue = () => {
    dataScheduled = false;
    const batch = dataQueue;
    dataQueue = [];
    if (batch.length === 1) {
      call('data', batch[0].ref).then(
        raw => batch[0].resolve(JSON.parse(raw)),
        err => batch[0].reject(err),
      );
      return;
    }
    call('dataBatch', batch.map(item => item.ref)).then(
      items => {
        for (let i = 0; i < batch.length; i++) {
          const res = items[i];
          if (res && res.ok) batch[i].resolve(res.value);
          else batch[i].reject(fail(res && res.error && res.error.code || 'failed', res && res.error && res.error.message || 'data failed'));
        }
      },
      err => { for (const item of batch) item.reject(err); },
    );
  };
  const enqueueData = ref => new Promise((resolve, reject) => {
    dataQueue.push({ ref, resolve, reject });
    if (!dataScheduled) {
      dataScheduled = true;
      queueMicrotask(flushDataQueue);
    }
  });

  const client = {
    profiles: async () => profiles.slice(),
    stats: () => call('stats'),
    analyseDocument: extraction => call('analyseDocument', JSON.stringify(extraction)).then(JSON.parse),
    analyseQuery: (text, profile) => call('analyseQuery', String(text), String(profile)).then(JSON.parse),
    async search(text, options) {
      const o = options || {};
      const opts = {};
      if (Array.isArray(o.profiles) && o.profiles.length > 0) opts.profiles = o.profiles;
      else opts.profile = o.profile || (profiles.length === 1 ? profiles[0] : '');
      if (o.filters) opts.filters = o.filters;
      if (o.sort) opts.sort = o.sort;
      if (o.facets) opts.facets = true;
 if (o.page) opts.page = o.page;
      const r = JSON.parse(await call('search', String(text), JSON.stringify(opts)));
      return {
        total: r.total,
        facets: r.facets,
        results: r.results.map(h => {
          const ref = JSON.stringify(h.ref);
          let cached;
          return {
            id: h.doc, score: h.score,
            data: () => {
              if (!cached) {
                cached = enqueueData(ref);
                cached.catch(() => { cached = undefined; });
              }
              return cached;
            },
          };
        }),
      };
    },
    highlightHTML,
    close() {
      stop(fail("closed", "the client is closed"));
    },
  };
  return Object.freeze(client);
}
