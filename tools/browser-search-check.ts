// Ordinary client search/fault parity against native-generated expected results.
import { chromium, firefox, webkit } from 'playwright';
const fixture=await Bun.file(Bun.argv[2]).json();
let mode='none';
const files=new Map<string,Uint8Array>(Object.entries(fixture.files).map(([p,b])=>[p,Buffer.from(b as string,'base64')]));
const server=Bun.serve({hostname:'127.0.0.1',port:0,fetch(req){
 const p=new URL(req.url).pathname.slice(1);
 if(p==='control'){mode=new URL(req.url).searchParams.get('mode')||'none';return new Response('ok');}
 if(!p)return new Response('<!doctype html><title>multi-engine search</title>',{headers:{'Content-Type':'text/html'}});
 let b=files.get(p);
 if(!b || (p===fixture.fault && mode==='missing'))return new Response('missing',{status:404,headers:{'Cache-Control':'no-store'}});
 if(p===fixture.fault && mode==='corrupt'){b=Uint8Array.from(b);b[b.length-1]^=1;}
 return new Response(b,{headers:{'Cache-Control':'no-store','Content-Type':p.endsWith('.js')?'text/javascript':p.endsWith('.wasm')?'application/wasm':'application/octet-stream'}});
}});
const engines={chromium,firefox,webkit};
// Default release coverage remains all engines; diagnostics may isolate one
// process to keep browser verification inside a constrained workspace.
const selected=(process.env.TSURI_EXPERIMENT_ENGINES??'chromium,firefox,webkit').split(',').map(s=>s.trim());
if(!selected.length||new Set(selected).size!==selected.length||selected.some(s=>!Object.hasOwn(engines,s)))throw Error('invalid TSURI_EXPERIMENT_ENGINES');
let failed=false;
try {
 for(const engine of selected) {
  const type=engines[engine as keyof typeof engines];
  let browser;
  try {
   browser=await type.launch({headless:true,...(engine==='chromium'&&process.env.TSURI_CHROME?{executablePath:process.env.TSURI_CHROME}:{})});const page=await browser.newPage();await page.goto(server.url.href);
   const result=fixture.reviewed ? await page.evaluate(async(sessions)=>{
    const check=(ok:unknown,msg:string)=>{if(!ok)throw Error(msg)};
    const canonical=(v:any):any=>Array.isArray(v)?v.map(canonical):v&&typeof v==='object'?Object.fromEntries(Object.keys(v).sort().map(k=>[k,canonical(v[k])])):v;
    const equal=(a:any,b:any,msg:string)=>check(JSON.stringify(canonical(a))===JSON.stringify(canonical(b)),msg);
    for(const session of sessions){
     const entry=new URL(session.head.client.path,location.href),mod=await import(entry.href);
     let unsupported:any;
     try{await mod.start({headURL:new URL('head.json',location.href).href,head:{...session.head,format_major:99},assetBase:new URL('.',entry).href})}catch(e){unsupported=e}
     check(unsupported?.code==='incompatible_format','unsupported format');
     const c=await mod.start({headURL:new URL('head.json',location.href).href,head:session.head,headText:JSON.stringify(session.head),assetBase:new URL('.',entry).href});
     try{
      if(session.kind==='analysis'){
       equal(await c.analyseDocument(session.extraction),session.expected,session.profile+' reviewed document');
       for(const q of session.queries)equal(await c.analyseQuery(q.query,session.profile),q.expected,session.profile+' reviewed query '+q.query);
      }else{
       const e=session.expected,r=await c.search(e.query,{profile:e.profile,prefix:'explicit',page:null});check(r.total===1&&r.results.length===1,'highlight membership');
       const d=await r.results[0].data();check(d.url===e.url,'highlight URL');
       const show=(actual:any,want:any)=>{
        equal(actual.excerpt,want.text,'reviewed excerpt');equal(actual.highlights,want.highlights,'reviewed UTF-16 ranges');
        equal(actual.highlights.map((h:any)=>actual.excerpt.slice(h.start,h.end)),want.marked,'UTF-16 slices');
        const el=document.createElement('div');el.innerHTML=c.highlightHTML(actual.excerpt,actual.highlights);document.body.appendChild(el);
        check(el.textContent===actual.excerpt,'rendered text');
        const tags=Array.from(el.querySelectorAll('*'));check(tags.length===want.highlights.length&&tags.every(t=>t.tagName==='MARK'&&t.attributes.length===0),'safe single marks');
       };
       show(d,e.excerpt);check(d.subResults.length===e.sub_results.length,'sub-result count');
       d.subResults.forEach((s:any,i:number)=>{const want=e.sub_results[i];check(s.title===want.title&&s.url===want.url,'section identity');show(s,want)});
       await new Promise(r=>setTimeout(r,200));check((window as any)[e.injection_probe]===undefined,'executed excerpt markup');
      }
     }finally{c.close()}
    }
    return {userAgent:navigator.userAgent,checks:'unknown/EN/PT reviewed analysis and query vectors, handwritten Unicode excerpts/anchors/UTF-16 spans, safe markup, unsupported format'};
   },fixture.reviewed) : await page.evaluate(async({head,expected,fields})=>{
    const check=(ok:unknown,msg:string)=>{if(!ok)throw Error(msg)};
    const entry=new URL(head.client.path,location.href);
    const mod=await import(entry.href);
    const start=()=>mod.start({headURL:new URL('head.json',location.href).href,head,headText:JSON.stringify(head),assetBase:new URL('.',entry).href});
    const control=async(mode:string)=>{await fetch('/control?mode='+mode)};
    const compare=async(c:any,q:string)=>{
     const r=await c.search(q,{profile:'en',prefix:'explicit',page:null}),want=expected[q];
     check(r.total===want.length&&r.results.length===want.length,q+' total');
     for(let i=0;i<want.length;i++){
      const h=r.results[i];check(h.id===want[i].id&&Math.abs(h.score-want[i].score)<1e-10,q+' id/score');
      check(!('url'in h),q+' eager URL');const d=await h.data();check(d.url===want[i].data.url&&d.title===want[i].data.title,q+' lazy data');
      if(fields){check(JSON.stringify(d.fields)===JSON.stringify(want[i].data.fields),q+' field excerpts/highlights');check(d.fields.every((f:any)=>!c.highlightHTML(f.excerpt,f.highlights).includes('<tag>')),q+' unsafe field markup')}
     }
     return r;
    };
    check(!self.crossOriginIsolated,'unexpected isolation');
    const c=await start();
    try {
     const [a,b]=await Promise.all([compare(c,'heron'),compare(c,'hero*')]);
     check(a.total===5&&b.total===5,'concurrent total');await compare(c,'"heron heron"');
     const before=await c.stats();await compare(c,'heron');const after=await c.stats();check(after.requests===before.requests,'warm fetch');
     const page=await c.search('heron',{profile:'en',prefix:'explicit',page:{offset:1,limit:2}});check(page.total===5&&page.results.length===2,'page total');check(page.results[0].id===expected.heron[1].id,'page order');
     const filter=await c.search('',{profile:'en',filters:[{field:'tag',all:['marsh']}],sort:{field:'rank',descending:true},facets:true,page:{limit:2}});
     check(filter.total===6&&filter.results.length===2,'filter page');
     check(filter.results[0].id===5&&filter.results[1].id===4,'sort');
     check((await filter.results[0].data()).url==='/f.html','filter lazy URL');
     check(c.highlightHTML('<tag>',[{start:0,end:5}])==='<mark>&lt;tag&gt;</mark>','highlight escaping');
    }finally{c.close();}
    for(const mode of ['missing','corrupt']){
     await control(mode);const c=await start();
     try {
      for(const q of ['heron','hero*','"heron heron"']){
       let error:any;try{await c.search(q,{profile:'en'})}catch(e){error=e}
       check(error&&error.code===(mode==='missing'?'fetch':'digest_mismatch'),mode+' '+q+' failure: '+JSON.stringify(error));
      }
      await control('none');await compare(c,'heron');
     }finally{c.close();await control('none')}
    }
    return {userAgent:navigator.userAgent,isolated:self.crossOriginIsolated,checks:'native scores/IDs/lazy URLs, concurrent/warm/page/filter/sort/highlight, late missing/corrupt recovery'};
   },{head:fixture.head,expected:fixture.expected,fields:!!fixture.fields});
   console.log(JSON.stringify({engine,build:fixture.build,ok:true,result}));
  }catch(error){failed=true;console.error(engine+': '+String(error));}
  finally{await browser?.close();mode='none';}
 }
}finally{server.stop(true)}
if(failed)process.exitCode=1;
