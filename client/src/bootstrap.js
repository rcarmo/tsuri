// tsuri-bootstrap-v1 (TSURI-012.5 and TSURI-012.6). Inline this script in
// the page. TsuriBootstrap.load({head, trustedOrigin, trustedPrefix}) reads
// the search head, resolves its client entry against the head, requires the
// entry to be client/<build-id>/tsuri.js below trustedPrefix on
// trustedOrigin, checks its size and SHA-256, imports it and returns what its
// start() returns. It never reads the manifest.
(() => {
  'use strict';
  const V = 'tsuri-bootstrap-v1';
  const fail = (code, message) => Object.assign(new Error(message), { code });

  /*@SHA256JS*/

  const sha256 = async b => {
    const s = globalThis.crypto && crypto.subtle;
    return s ? Array.from(new Uint8Array(await s.digest('SHA-256', b)), x => x.toString(16).padStart(2, '0')).join('') : sha256js(b);
  };

  // get fetches url and returns at most limit bytes of its body, failing
  // with code without reading further when there are more.
  async function get(url, opts, limit, code, what) {
    let r;
    try {
      r = await fetch(url, Object.assign({ credentials: 'same-origin', redirect: 'error' }, opts));
    } catch (e) {
      throw fail(what + '_unavailable', e.message);
    }
    if (!r.ok) throw fail(what + '_unavailable', 'HTTP ' + r.status);
    const rd = r.body.getReader(), parts = [];
    let n = 0;
    for (;;) {
      const { done, value } = await rd.read();
      if (done) break;
      if ((n += value.length) > limit) {
        rd.cancel();
        throw fail(code, what + ' exceeds ' + limit + ' bytes');
      }
      parts.push(value);
    }
    const b = new Uint8Array(n);
    n = 0;
    for (const p of parts) b.set(p, n), n += p.length;
    return b;
  }

  async function load(o) {
    o = o || {};
    const origin = new URL(o.trustedOrigin || location.origin).origin;
    const prefix = o.trustedPrefix;
    if (typeof prefix !== 'string' || !/^\/([\w.~-]+\/)*$/.test(prefix) || /\/\.\.?\//.test(prefix)) {
      throw fail('untrusted_client', 'bad trustedPrefix');
    }
    const headURL = new URL(o.head || 'head.json', location.href);
    const headText = new TextDecoder('utf-8', { fatal: true }).decode(await get(headURL, { cache: 'no-cache' }, 4096, 'size_limit', 'head'));
    let head;
    try {
      head = JSON.parse(headText);
    } catch (e) {
      throw fail('invalid_head', 'head is not JSON');
    }
    const c = head && head.client;
    if (!head || head.schema !== 'tsuri-head-v1' || !c || typeof c.path !== 'string' ||
        typeof c.digest !== 'string' || !/^[0-9a-f]{64}$/.test(c.digest) || !Number.isInteger(c.size) || c.size <= 0 || c.size > 1 << 24) {
      throw fail('upgrade_bootstrap', 'head schema ' + JSON.stringify(head && head.schema) + ' needs a bootstrap newer than ' + V);
    }
    const m = /^client\/([0-9a-f]{16})\/tsuri\.js$/.exec(c.path);
    const entryURL = new URL(c.path, headURL);
    if (!m || entryURL.origin !== origin || entryURL.pathname !== prefix + m[1] + '/tsuri.js') {
      throw fail('untrusted_client', 'untrusted client ' + c.path);
    }
    const bytes = await get(entryURL, {}, c.size, 'client_digest', 'client');
    if (bytes.length !== c.size || await sha256(bytes) !== c.digest) {
      throw fail('client_digest', 'client digest mismatch');
    }
    const url = URL.createObjectURL(new Blob([bytes], { type: 'text/javascript' }));
    let mod;
    try {
      mod = await import(url);
    } finally {
      URL.revokeObjectURL(url);
    }
    if (!mod || typeof mod.start !== 'function') throw fail('invalid_client', 'client has no start()');
    return mod.start({ headURL: headURL.href, head, headText, assetBase: new URL('./', entryURL).href });
  }

  globalThis.TsuriBootstrap = Object.freeze({ version: V, load });
})();
