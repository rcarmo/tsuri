// Real-WASM adapter checks across installed browser engines; no forced collection.
import { chromium, firefox, webkit } from 'playwright';
import { resolve } from 'node:path';
const root = resolve(import.meta.dir, '..');
const shim = await Bun.file(resolve(root, 'client/dist/wasm_exec.js')).text();
const wasm = new Uint8Array(await Bun.file(resolve(root, 'client/dist/core.wasm')).arrayBuffer());
const provenance = await Bun.file(resolve(root, 'client/dist/PROVENANCE.json')).json();
const server = Bun.serve({ hostname: '127.0.0.1', port: 0, fetch(req) {
 const path = new URL(req.url).pathname;
 if (path === '/core.wasm') return new Response(wasm, {headers: {'Content-Type':'application/wasm'}});
 return new Response('<!doctype html><title>runtime check</title>', {headers:{'Content-Type':'text/html'}});
}});
let failed = false;
try {
 for (const [name, type] of Object.entries({chromium, firefox, webkit})) {
  let browser;
  try {
   browser = await type.launch({headless:true});
   const page = await browser.newPage();
   await page.goto(server.url.href);
   const result = await page.evaluate(async ({shim, url}) => {
    const source = shim + '\n(' + String(async function(url: string) {
     const check = (ok: unknown, msg: string) => { if (!ok) throw Error(msg); };
     try {
      check(self.crossOriginIsolated === false, 'unexpected isolation');
      const go = new (globalThis as any).Go();
      const module = await WebAssembly.compile(await (await fetch(url)).arrayBuffer());
      const inst = await WebAssembly.instantiate(module, go.importObject);
      await go.run(inst);
      const e = go.exports;
      check(await e.reactor_version() === 1, 'ABI');
      check(!e.reactor_collect && !e.reactor_heap_alloc && !e.reactor_gc_cycles, 'diagnostic exports in ordinary build');
      const enc = new TextEncoder(), dec = new TextDecoder();
      const baseline = [];
      for (let i=0; i<100; i++) {
       const bytes = enc.encode(JSON.stringify(['fishing', 'en']));
       const h = await e.input_alloc(bytes.length);
       check(h, 'input refused');
       new Uint8Array(e.memory.buffer, await e.input_ptr(h), bytes.length).set(bytes);
       check(await e.begin(5,h) === 1, 'begin');
       const op = await e.operation_handle();
       await e.input_release(h);
       check(await e.next(op) === 3, 'result');
       const out = await e.output_handle();
       const text = dec.decode(new Uint8Array(e.memory.buffer, await e.output_ptr(out), await e.output_len(out)));
       const value = JSON.parse(text);
       check(value, 'empty analysis');
       await e.output_release(out);
       await e.close_operation(op);
       check(await e.input_ptr(h) === 0 && await e.output_ptr(out) === 0, 'stale handles');
       if (!i) baseline.push(text); else check(text === baseline[0], 'analysis changed');
      }
      let duplicate = false;
      try { await go.run(inst); } catch (_) { duplicate = true; }
      check(duplicate, 'duplicate initialise accepted');
      const savedSusp = (WebAssembly as any).Suspending, savedProm = (WebAssembly as any).promising;
      try {
       (WebAssembly as any).Suspending = undefined;
       (WebAssembly as any).promising = undefined;
       const g2 = new (globalThis as any).Go();
       check(typeof g2.run === 'function', 'Go requires JSPI');
      } finally {
       (WebAssembly as any).Suspending = savedSusp;
       (WebAssembly as any).promising = savedProm;
      }
      postMessage({ok:true, userAgent:navigator.userAgent, isolated:self.crossOriginIsolated, operations:100, wasmBytes:e.memory.buffer.byteLength, analysis:JSON.parse(baseline[0])});
     } catch (err) { postMessage({ok:false, message:String(err)}); }
    }) + ')(' + JSON.stringify(url) + ');';
    const blob = URL.createObjectURL(new Blob([source], {type:'text/javascript'}));
    const worker = new Worker(blob);
    try {
     return await new Promise((resolve,reject) => {
      const timer = setTimeout(() => reject(Error('runtime timeout')), 60000);
      worker.onmessage = e => {clearTimeout(timer); resolve(e.data);};
      worker.onerror = e => {clearTimeout(timer); reject(Error(e.message));};
     });
    } finally {worker.terminate(); URL.revokeObjectURL(blob);}
   }, {shim, url:new URL('/core.wasm',server.url).href});
   console.log(JSON.stringify({engine:name, build:provenance.build_id, result}));
   if (!(result as any).ok) failed = true;
  } catch (error) { failed = true; console.error(name+': '+String(error)); }
  finally {await browser?.close();}
 }
} finally {server.stop(true);}
if (failed) process.exitCode = 1;
