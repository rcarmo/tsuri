import {chromium,firefox,webkit} from 'playwright';
import {readFileSync} from 'node:fs';
import {createHash} from 'node:crypto';
const fixture=JSON.parse(readFileSync(process.argv[2],'utf8'));
const files=new Map<string,Buffer>(Object.entries(fixture.files).map(([p,b])=>[p,Buffer.from(b as string,'base64')]));
const server=Bun.serve({port:0,hostname:'127.0.0.1',fetch(req){const p=decodeURIComponent(new URL(req.url).pathname).slice(1);if(!p)return new Response('<!doctype html><meta charset=utf-8>',{headers:{'content-type':'text/html'}});const b=files.get(p);if(!b)return new Response('missing',{status:404});return new Response(b,{headers:{'content-type':p.endsWith('.js')?'text/javascript':p.endsWith('.wasm')?'application/wasm':'application/octet-stream','cache-control':'no-store'}})}});
const url=`http://127.0.0.1:${server.port}/`;
const report:any={diagnostic_only:true,source:'explicit diagnostic builds; no release-budget acceptance',fixture_sha256:createHash('sha256').update(readFileSync(process.argv[2])).digest('hex'),profile:fixture.profile,corpus_digest:fixture.corpus_digest,cold_repeats:2,warm_repeats:15,engines:[]};
const engines:any={chromium,firefox,webkit};
const selected=(process.env.TSURI_EXPERIMENT_ENGINES||'chromium,firefox,webkit').split(',');
const pct=(v:number[],q:number)=>{const sorted=[...v].sort((a,b)=>a-b);return sorted[Math.min(sorted.length-1,Math.floor(q*(sorted.length-1)))];};
try{
 for(const name of selected){
  const browser=await engines[name].launch({headless:true});
  try{
   const context=await browser.newContext(),page=await context.newPage();page.setDefaultTimeout(120000);
   await page.goto(url);const rows:any[]=[];
   // Rotate variant order between cold rounds to limit ordering bias.
   for(let round=0;round<2;round++)for(let i=0;i<fixture.variants.length;i++){
    const variant=fixture.variants[(i+round)%fixture.variants.length];
    const result=await page.evaluate(async({variant,queries,round})=>{
     const mod=await import(new URL(variant.head.client.path,location.href).href);
     const check=(ok:any,message:string)=>{if(!ok)throw Error(message)};
     const results:any[]=[];
     for(const q of queries){
      const start=performance.now();const c=await mod.start({headURL:new URL('head.json',location.href).href,head:variant.head,headText:JSON.stringify(variant.head),assetBase:new URL('.',new URL(variant.head.client.path,location.href)).href});
      const startup=performance.now()-start;
      try{
       const validate=(r:any)=>{check(r.total===q.total&&r.results.length===q.rows.length,q.name+' membership');r.results.forEach((row:any,j:number)=>{const want=q.rows[j];check(row.id===want.id&&Math.abs(row.score-want.score)<=1e-9*Math.max(1,Math.abs(want.score)),q.name+' score/order')})};
       const s=performance.now();const first=await c.search(q.text,q.options);const cold=performance.now()-s;validate(first);
       const warm:number[]=[];
       if(round===1){
        for(let j=0;j<3;j++)validate(await c.search(q.text,q.options));
        for(let j=0;j<15;j++){const t=performance.now();const r=await c.search(q.text,q.options);warm.push(performance.now()-t);validate(r)}
       }
       // Detail correctness stays outside the measured compact-query phase.
       for(let j=0;j<first.results.length;j++)check((await first.results[j].data()).url===q.rows[j].url,q.name+' lazy URL');
       const stats=await c.stats();check(Number.isFinite(stats.diagnosticHeap),'missing diagnostic heap');
       results.push({query:q.name,total:q.total,startup,cold,warm,stats});
      }finally{c.close()}
     }
     return {userAgent:navigator.userAgent,rows:results};
    },{variant,queries:fixture.queries,round});
    rows.push({variant:variant.name,wasm_bytes:variant.wasm_bytes,round,...result});
    console.log(JSON.stringify({engine:name,variant:variant.name,round,done:true}));
   }
   const summaries=fixture.variants.map((v:any)=>{
    const runs=rows.filter(r=>r.variant===v.name),all=runs.flatMap(r=>r.rows),startup=all.map(r=>r.startup);
    return {variant:v.name,wasm_bytes:v.wasm_bytes,startup_ms:{p50:pct(startup,.5),p95:pct(startup,.95)},queries:fixture.queries.map((q:any)=>{
     const selected=all.filter(r=>r.query===q.name),cold=selected.map(r=>r.cold),warm=selected.flatMap(r=>r.warm);
     return {name:q.name,total:q.total,cold_ms:{p50:pct(cold,.5),max:Math.max(...cold)},warm_ms:{p50:pct(warm,.5),p95:pct(warm,.95)},peak_wasm_bytes:Math.max(...selected.map(r=>r.stats.wasmMemory)),heap_bytes:Math.max(...selected.map(r=>r.stats.diagnosticHeap)),gc_cycles:Math.max(...selected.map(r=>r.stats.diagnosticGC))};
    })};
   });
   report.engines.push({engine:name,summaries,runs:rows});
   await Bun.write(process.argv[3],JSON.stringify(report,null,2)+'\n');
   await context.close();
  }finally{await browser.close()}
 }
}finally{server.stop(true)}
console.log(JSON.stringify({report:process.argv[3],engines:report.engines.map((e:any)=>e.engine),ok:true}));
