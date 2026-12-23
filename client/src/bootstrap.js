// tsuri-bootstrap-v1 (TSURI-012.5 and TSURI-012.6).
(()=>{
  'use strict';
  const V='tsuri-bootstrap-v1',PUB=/^(?:manifests|objects)\/[0-9a-f]{64}\.cbor\.gz(?![\s\S])/,FO={credentials:'same-origin',redirect:'error'};
  const fail=(code,message)=>Object.assign(new Error(message),{code});
  /*@SHA256JS*/
  const sha256=async b=>globalThis.crypto?.subtle?Array.from(new Uint8Array(await crypto.subtle.digest('SHA-256',b)),x=>x.toString(16).padStart(2,'0')).join(''):sha256js(b);
  async function get(u,opts,lim,k,w){
    let r;try{r=await fetch(u,Object.assign({},FO,opts));}catch(e){throw fail(w+'_unavailable',e.message);}
    if(!r.ok)throw fail(w+'_unavailable','HTTP '+r.status);
    const rd=r.body.getReader(),ps=[];let n=0;
    for(;;){const{done:d,value:v}=await rd.read();if(d)break;if((n+=v.length)>lim){rd.cancel();throw fail(k,w+' > '+lim);}ps.push(v);}
    const b=new Uint8Array(n);n=0;for(const p of ps)b.set(p,n),n+=p.length;return b;
  }
  async function load(o){
    o=o||{};
    const org=new URL(o.trustedOrigin||location.origin).origin,pfx=o.trustedPrefix;
    if(typeof pfx!=='string'||!/^\/([\w.~-]+\/)*$/.test(pfx)||/\/\.\.?\//.test(pfx))throw fail('untrusted_client','bad prefix');
    const hu=new URL(o.head||'head.json',location.href),ht=new TextDecoder('utf-8',{fatal:true}).decode(await get(hu,{cache:'no-cache'},4096,'size_limit','head'));
    let hd;try{hd=JSON.parse(ht);}catch(_){throw fail('invalid_head','bad head');}
    const c=hd&&hd.client;
    if(!hd||hd.schema!=='tsuri-head-v1'||!c||typeof c.path!=='string'||typeof c.digest!=='string'||!/^[0-9a-f]{64}$/.test(c.digest)||!Number.isInteger(c.size)||c.size<=0||c.size>1<<24)
      throw fail('upgrade_bootstrap','schema '+JSON.stringify(hd&&hd.schema)+' needs bootstrap > '+V);
    const m=/^client\/([0-9a-f]{16})\/tsuri\.js$/.exec(c.path),eu=new URL(c.path,hu);
    if(!m||eu.origin!==org||eu.pathname!==pfx+m[1]+'/tsuri.js')throw fail('untrusted_client','untrusted '+c.path);
    const base=new URL('.',hu).href,ab=new URL('./',eu).href;
    let pre=null,ac=null;
    if(hd.format_major===3&&Array.isArray(hd.profiles)){
      ac=new AbortController();pre=new Map();
      const warm=u=>{const p=fetch(u,Object.assign({signal:ac.signal},FO));p.catch(()=>{});pre.set(u,p);};
      for(const n of['core.wasm','wasm_exec.js','worker.js'])warm(new URL(n,ab).href);
      if(hd.manifest&&PUB.test(hd.manifest.path))warm(new URL(hd.manifest.path,base).href);
      const tp=o.profile||globalThis.document?.documentElement?.lang?.split('-')[0].toLowerCase()||(hd.profiles.length===1?hd.profiles[0].name:'');
      const pr=tp&&hd.profiles.find(p=>p&&p.name===tp);
      if(pr&&PUB.test(pr.path))warm(new URL(pr.path,base).href);
    }
    let bs;try{bs=await get(eu,{},c.size,'client_digest','client');if(bs.length!==c.size||await sha256(bs)!==c.digest)throw fail('client_digest','digest mismatch');}catch(e){if(ac)ac.abort();throw e;}
    const u=URL.createObjectURL(new Blob([bs],{type:'text/javascript'}));
    let mod;try{mod=await import(u);}finally{URL.revokeObjectURL(u);}
    if(!mod||typeof mod.start!=='function'){if(ac)ac.abort();throw fail('invalid_client','no start()');}
    return mod.start({headURL:hu.href,head:hd,headText:ht,assetBase:ab,profile:o.profile,pre,recover:o.recover!==false});
  }
  globalThis.TsuriBootstrap=Object.freeze({version:V,load});
})();
