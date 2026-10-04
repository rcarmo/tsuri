// Tsuri browser client entry (TSURI-012.7). The bootstrap verifies this
// file against the search head, imports it and calls start(). The build
// writes the digests of the other client assets below, so they are
// verified before they run.
const ASSETS = {"core.wasm":{"digest":"125b6908b2ecdd007cf44cc4eae8772441f652ecc37017502664ffd811603ef4","size":2249889},"wasm_exec.js":{"digest":"2d75ac9b1d4bfc5c53e35e42a43ec4a2aaa2e95a21cc6d1b6e21bc2a53e05cbf","size":17089},"worker.js":{"digest":"9fe84e1d04997b7333f224cbaccfd8ace56ca6514bf4af062745bd3099edba59","size":3522}};
const SUPPORTED_MAJOR = 1;

const fail = (code, message) => Object.assign(new Error(message), { code });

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

export async function start({ headURL, head, headText, assetBase }) {
  if (!head || head.format_major !== SUPPORTED_MAJOR) {
    throw fail('incompatible_format', 'this client reads format ' + SUPPORTED_MAJOR + ', the index is format ' + (head && head.format_major));
  }
  const [wasm, exec, worker] = await Promise.all(['core.wasm', 'wasm_exec.js', 'worker.js'].map(n => fetchAsset(assetBase, n)));
  const dec = new TextDecoder('utf-8', { fatal: true });
  const src = dec.decode(exec) + '\n;\n' + dec.decode(worker);
  const url = URL.createObjectURL(new Blob([src], { type: 'text/javascript' }));
  let w;
  try {
    w = new Worker(url);
  } finally {
    URL.revokeObjectURL(url);
  }
  const module = await WebAssembly.compile(wasm);
  const pending = new Map();
  let next = 0, closed = false;
  w.onmessage = ev => {
    const { id, ok, value, error } = ev.data;
    const p = pending.get(id);
    if (!p) return;
    pending.delete(id);
    if (ok) p.resolve(value);
    else p.reject(fail(error.code || 'failed', error.message || 'the search worker failed'));
  };
  w.onerror = ev => {
    for (const p of pending.values()) p.reject(fail('worker_failed', ev.message || 'the search worker failed'));
    pending.clear();
  };
  const call = (op, ...args) => new Promise((resolve, reject) => {
    if (closed) return reject(fail('closed', 'the client is closed'));
    const id = ++next;
    pending.set(id, { resolve, reject });
    w.postMessage({ id, op, args });
  });
  const base = new URL('.', headURL).href;
  const profiles = await call('init', module, base, headText);
  // Each search's result set stays in the worker until the page can no
  // longer reach any of its data() handles.
  const sets = new FinalizationRegistry(sid => {
    if (!closed) w.postMessage({ id: 0, op: 'release', args: [sid] });
  });

  const client = {
    profiles: async () => profiles.slice(),
    stats: () => call('stats'),
    analyseDocument: extraction => call('analyseDocument', JSON.stringify(extraction)).then(JSON.parse),
    analyseQuery: (text, profile) => call('analyseQuery', String(text), String(profile)).then(JSON.parse),
    async search(text, options) {
      const o = options || {};
      const opts = { profile: o.profile || (profiles.length === 1 ? profiles[0] : '') };
      if (o.filters) opts.filters = o.filters;
      if (o.sort) opts.sort = o.sort;
      if (o.facets) opts.facets = true;
      const r = JSON.parse(await call('search', String(text), JSON.stringify(opts)));
      const set = { sid: r.search, cached: new Map() };
      sets.register(set, r.search);
      return {
        total: r.total,
        facets: r.facets,
        results: r.results.map(h => ({
          id: h.doc, url: h.url, score: h.score,
          data: () => {
            if (!set.cached.has(h.id)) {
              const p = call('data', set.sid, h.id).then(JSON.parse);
              p.catch(() => set.cached.delete(h.id));
              set.cached.set(h.id, p);
            }
            return set.cached.get(h.id);
          },
        })),
      };
    },
    highlightHTML,
    close() {
      closed = true;
      w.terminate();
      for (const p of pending.values()) p.reject(fail('closed', 'the client is closed'));
      pending.clear();
    },
  };
  return Object.freeze(client);
}
