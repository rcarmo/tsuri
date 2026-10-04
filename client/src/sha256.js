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
