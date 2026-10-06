// WASI Preview1 adapter for the Go 1.27.1 reactor. Clock waits use JSPI
// suspension in Workers without requiring cross-origin isolation.
(() => {
  "use strict";
  const EBADF = 8, EFAULT = 21, EINVAL = 28, ENOTSUP = 58;
  const u32 = (n) => {
    if (!Number.isInteger(n) || n < -2147483648 || n > 4294967295) {
      throw new RangeError("WASI i32 outside range");
    }
    return n >>> 0;
  };
  const std = (fd) => fd === 0 || fd === 1 || fd === 2;
  const deny = (fd) => std(fd) ? ENOTSUP : EBADF;

  globalThis.Go = class Go {
    constructor() {
      if (typeof WebAssembly.Suspending !== 'function' || typeof WebAssembly.promising !== 'function') {
        throw new Error('This reactor requires WebAssembly JSPI in its Worker');
      }
      this._memory = null;
      this._started = false;
      this.waitCount = 0;
      const decoders = { 1: new TextDecoder("utf-8"), 2: new TextDecoder("utf-8") };
      // Acquire fresh views per access; never retain a view across host calls.
      const bytes = (ptr, length) => {
        if (!this._memory) throw new Error("WASI memory unavailable before run");
        const p = u32(ptr);
        if (!Number.isSafeInteger(length) || length < 0) throw new RangeError("WASI length");
        const buffer = this._memory.buffer;
        if (p > buffer.byteLength || length > buffer.byteLength - p) {
          throw new RangeError("WASI memory bounds");
        }
        return new Uint8Array(buffer, p, length);
      };
      const view = (ptr, length) => {
        const b = bytes(ptr, length);
        return new DataView(b.buffer, b.byteOffset, b.byteLength);
      };
      const checked = (fn) => (...args) => {
        try { return fn(...args); }
        catch (error) {
          if (error instanceof RangeError) return EFAULT;
          throw error;
        }
      };
      const emptySizes = checked((count, size) => {
        bytes(count, 4); bytes(size, 4);
        view(count, 4).setUint32(0, 0, true);
        view(size, 4).setUint32(0, 0, true);
        return 0;
      });
      const emptyGet = checked((pointers, buffer) => {
        bytes(pointers, 0); bytes(buffer, 0);
        return 0;
      });
      const clock = (id) => {
        if (id === 0) return BigInt(Date.now()) * 1000000n;
        if (id === 1) return BigInt(Math.floor(performance.now() * 1000000));
        return null;
      };
      const checkedAsync = (fn) => async (...args) => {
        try { return await fn(...args); }
        catch (error) {
          if (error instanceof RangeError) return EFAULT;
          throw error;
        }
      };
      const pollClock = checkedAsync(async (input, output, count, nevents) => {
        const n = u32(count), base = u32(input), out = u32(output);
        if (!n) return EINVAL;
        bytes(base, n * 48); bytes(out, n * 32); bytes(nevents, 4);
        // Preview1 subscription: userdata:u64, tag:u8, aligned clock payload.
        // Only clocks are implemented; never invent readiness for file handles.
        const subscriptions = [];
        for (let i = 0; i < n; i++) {
          const s = view(base + i * 48, 48), type = s.getUint8(8);
          if (type !== 0) return ENOTSUP;
          const id = s.getUint32(16, true), flags = s.getUint16(40, true);
          const now = clock(id);
          if (now === null || flags > 1) return EINVAL;
          const timeout = s.getBigUint64(24, true);
          subscriptions.push({ userdata: s.getBigUint64(0, true), id, deadline: flags === 1 ? timeout : now + timeout });
        }
        for (;;) {
          let ready = 0, remaining = null;
          for (const s of subscriptions) {
            const left = s.deadline - clock(s.id);
            if (left <= 0n) {
              bytes(out + ready * 32, 32).fill(0);
              const event = view(out + ready * 32, 32);
              event.setBigUint64(0, s.userdata, true); // errno=0, type=clock=0
              ready++;
            } else if (remaining === null || left < remaining) remaining = left;
          }
          if (ready) { view(nevents, 4).setUint32(0, ready, true); return 0; }
          // Re-read the clocks after each host timer; clamping may delay an event
          // but cannot make it ready early. No memory view survives this await.
          this.waitCount++;
          await new Promise(resolve => setTimeout(resolve, Math.min(Math.ceil(Number(remaining) / 1000000), 2147483647)));

        }
      });
      this.pollClock = pollClock; // Raw import contract tests.
      this.importObject = {
        __proto__: null,
        wasi_snapshot_preview1: {
          __proto__: null,
          args_get: emptyGet,
          args_sizes_get: emptySizes,
          environ_get: emptyGet,
          environ_sizes_get: emptySizes,
          clock_res_get: checked((id, result) => {
            if (id !== 0 && id !== 1) return EINVAL;
            // Conservative 1 ms resolution; browser timer precision varies.
            view(result, 8).setBigUint64(0, 1000000n, true);
            return 0;
          }),
          clock_time_get: checked((id, precision, result) => {
            const time = clock(id);
            if (time === null) return EINVAL;
            view(result, 8).setBigUint64(0, time, true);
            return 0;
          }),
          random_get: checked((ptr, length) => {
            const p = u32(ptr), n = u32(length);
            bytes(p, n);
            for (let offset = 0; offset < n; offset += 65536) {
              crypto.getRandomValues(bytes(p + offset, Math.min(65536, n - offset)));
            }
            return 0;
          }),
          fd_write: checked((fd, iovs, iovsLen, nwritten) => {
            if (fd !== 1 && fd !== 2) return deny(fd);
            const p = u32(iovs), count = u32(iovsLen);
            bytes(p, count * 8); bytes(nwritten, 4);
            // Validate every payload before logging any output.
            const spans = [];
            let total = 0;
            for (let i = 0; i < count; i++) {
              const entry = view(p + i * 8, 8);
              const start = entry.getUint32(0, true), length = entry.getUint32(4, true);
              bytes(start, length);
              total += length;
              if (total > 4294967295) return EINVAL;
              spans.push([start, length]);
            }
            for (const [start, length] of spans) {
              const text = decoders[fd].decode(bytes(start, length), { stream: true });
              if (text) {
                if (fd === 2) console.error(text);
                else console.log(text);
              }
            }
            view(nwritten, 4).setUint32(0, total, true);
            return 0;
          }),
          fd_fdstat_get: checked((fd, result) => {
            if (!std(fd)) return EBADF;
            bytes(result, 24).fill(0);
            const stat = view(result, 24);
            stat.setUint8(0, 2); // character device
            stat.setUint16(2, 0, true); // no nonblocking support
            stat.setBigUint64(8, fd === 0 ? 0n : 64n, true); // FD_WRITE only
            stat.setBigUint64(16, 0n, true); // no inheritable rights
            return 0;
          }),
          proc_exit: (code) => { throw new Error(`WASI proc_exit(${u32(code)})`); },
          poll_oneoff: new WebAssembly.Suspending(pollClock),
          sched_yield: () => ENOTSUP,
          fd_close: (fd) => deny(fd),
          fd_filestat_set_size: (fd, size) => deny(fd),
          fd_pread: (fd, iovs, count, offset, nread) => deny(fd),
          fd_pwrite: (fd, iovs, count, offset, nwritten) => deny(fd),
          fd_read: (fd, iovs, count, nread) => deny(fd),
          fd_readdir: (fd, buffer, length, cookie, nwritten) => deny(fd),
          fd_seek: (fd, offset, whence, newoffset) => deny(fd),
          fd_fdstat_set_rights: (fd, base, inheriting) => deny(fd),
          fd_filestat_get: (fd, result) => deny(fd),
          fd_sync: (fd) => deny(fd),
          fd_fdstat_set_flags: (fd, flags) => deny(fd),
          fd_prestat_get: (fd, result) => EBADF,
          fd_prestat_dir_name: (fd, path, length) => EBADF,
          path_create_directory: (fd, path, length) => deny(fd),
          path_filestat_get: (fd, flags, path, length, result) => deny(fd),
          path_filestat_set_times: (fd, flags, path, length, atim, mtim, fstflags) => deny(fd),
          path_link: (oldfd, flags, oldpath, oldlen, newfd, newpath, newlen) => deny(oldfd),
          path_readlink: (fd, path, length, buffer, capacity, nwritten) => deny(fd),
          path_remove_directory: (fd, path, length) => deny(fd),
          path_rename: (oldfd, oldpath, oldlen, newfd, newpath, newlen) => deny(oldfd),
          path_symlink: (oldpath, oldlen, fd, newpath, newlen) => deny(fd),
          path_unlink_file: (fd, path, length) => deny(fd),
          path_open: (fd, flags, path, length, oflags, base, inheriting, fdflags, result) => deny(fd),
          sock_accept: (fd, flags, result) => deny(fd),
          sock_shutdown: (fd, flags) => deny(fd),
        },
      };
    }

    async run(inst) {
      if (this._started) throw new Error("Go reactor run is single-use");
      if (!(inst?.exports?.memory instanceof WebAssembly.Memory) ||
          typeof inst.exports._initialize !== "function") {
        throw new TypeError("Expected reactor exports memory and _initialize");
      }
      this._started = true;
      this._memory = inst.exports.memory;
      // Retain the instance for subsequent scalar ABI calls and Go heap lifetime.
      this._instance = inst;
      const exports = Object.create(null);
      for (const [name, value] of Object.entries(inst.exports)) {
        exports[name] = typeof value === 'function' ? WebAssembly.promising(value) : value;
      }
      this.exports = Object.freeze(exports);
      await this.exports._initialize();
    }
  };
})();
