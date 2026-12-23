// Minimal synchronous WASI Preview1 shim for TinyGo -scheduler=none (no JSPI).
(() => {
  "use strict";
  const EBADF = 8, EFAULT = 21, EINVAL = 28, ENOTSUP = 58;
  const u32 = n => {
    if (!Number.isInteger(n) || n < -2147483648 || n > 4294967295) throw new RangeError("WASI i32");
    return n >>> 0;
  };
  globalThis.Go = class Go {
    constructor() {
      this._memory = null;
      this._started = false;
      const dec = { 1: new TextDecoder("utf-8"), 2: new TextDecoder("utf-8") };
      const bytes = (ptr, len) => {
        if (!this._memory) throw new Error("WASI memory unavailable");
        const p = u32(ptr);
        if (!Number.isSafeInteger(len) || len < 0) throw new RangeError("WASI length");
        const buf = this._memory.buffer;
        if (p > buf.byteLength || len > buf.byteLength - p) throw new RangeError("WASI bounds");
        return new Uint8Array(buf, p, len);
      };
      const view = (p, l) => { const b = bytes(p, l); return new DataView(b.buffer, b.byteOffset, b.byteLength); };
      const chk = fn => (...a) => { try { return fn(...a); } catch (e) { if (e instanceof RangeError) return EFAULT; throw e; } };
      this.importObject = {
        __proto__: null,
        wasi_snapshot_preview1: {
          __proto__: null,
          args_get: chk((p, b) => { bytes(p, 0); bytes(b, 0); return 0; }),
          args_sizes_get: chk((c, s) => { view(c, 4).setUint32(0, 0, true); view(s, 4).setUint32(0, 0, true); return 0; }),
          environ_get: chk((p, b) => { bytes(p, 0); bytes(b, 0); return 0; }),
          environ_sizes_get: chk((c, s) => { view(c, 4).setUint32(0, 0, true); view(s, 4).setUint32(0, 0, true); return 0; }),
          clock_res_get: chk((id, r) => id > 1 ? EINVAL : (view(r, 8).setBigUint64(0, 1000000n, true), 0)),
          clock_time_get: chk((id, _p, r) => {
            const t = id === 0 ? BigInt(Date.now()) * 1000000n : id === 1 ? BigInt(Math.floor(performance.now() * 1000000)) : null;
            return t === null ? EINVAL : (view(r, 8).setBigUint64(0, t, true), 0);
          }),
          random_get: chk((ptr, len) => {
            const p = u32(ptr), n = u32(len); bytes(p, n);
            for (let o = 0; o < n; o += 65536) crypto.getRandomValues(bytes(p + o, Math.min(65536, n - o)));
            return 0;
          }),
          fd_write: chk((fd, iovs, cnt, nw) => {
            if (fd !== 1 && fd !== 2) return fd === 0 ? ENOTSUP : EBADF;
            const p = u32(iovs), c = u32(cnt), spans = [];
            bytes(p, c * 8); bytes(nw, 4);
            let tot = 0;
            for (let i = 0; i < c; i++) {
              const v = view(p + i * 8, 8), s = v.getUint32(0, true), l = v.getUint32(4, true);
              bytes(s, l); tot += l; if (tot > 4294967295) return EINVAL;
              spans.push([s, l]);
            }
            for (const [s, l] of spans) {
              const t = dec[fd].decode(bytes(s, l), { stream: true });
              if (t) (fd === 2 ? console.error : console.log)(t);
            }
            view(nw, 4).setUint32(0, tot, true);
            return 0;
          }),
          fd_fdstat_get: chk((fd, r) => {
            if (fd > 2 || fd < 0) return EBADF;
            bytes(r, 24).fill(0); view(r, 24).setUint8(0, 2);
            return 0;
          }),
          fd_prestat_get: () => EBADF,
          fd_prestat_dir_name: () => EBADF,
          fd_close: () => EBADF,
          fd_read: () => EBADF,
          fd_fdstat_set_flags: () => EBADF,
          proc_exit: code => { throw new Error(`WASI proc_exit(${u32(code)})`); },
          sched_yield: () => 0,
        },
      };
    }
    run(inst) {
      if (this._started) throw new Error("Go reactor run is single-use");
      if (!(inst?.exports?.memory instanceof WebAssembly.Memory) || typeof inst.exports._initialize !== "function") {
        throw new TypeError("Expected reactor exports memory and _initialize");
      }
      this._started = true;
      this._memory = inst.exports.memory;
      this._instance = inst;
      this.exports = Object.freeze(Object.assign(Object.create(null), inst.exports));
      this.exports._initialize();
    }
  };
})();
