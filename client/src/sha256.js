// SHA-256 fallback for plain-HTTP pages without crypto.subtle (FIPS 180-4).
function sha256js(d){
  const P=[],K=[],h=[],f=x=>(x%1)*2**32>>>0,r=(x,s)=>(x>>>s)|(x<<(32-s));
  for(let c=2;P.length<64;c++)if(P.every(p=>c%p))P.push(c);
  P.forEach((p,i)=>{K[i]=f(Math.cbrt(p));if(i<8)h[i]=f(Math.sqrt(p));});
  const n=d.length,t=(n+72)&-64,b=new Uint8Array(t),w=new Uint32Array(64),v=new DataView(b.buffer);
  b.set(d);b[n]=128;v.setUint32(t-8,Math.floor(n/2**29));v.setUint32(t-4,n<<3);
  for(let o=0;o<t;o+=64){
    for(let i=0;i<64;i++){const x=w[i-15],y=w[i-2];w[i]=i<16?v.getUint32(o+4*i):w[i-16]+(r(x,7)^r(x,18)^(x>>>3))+w[i-7]+(r(y,17)^r(y,19)^(y>>>10));}
    let[a,b0,c,d0,e,f0,g,k]=h;
    for(let i=0;i<64;i++){const t1=k+(r(e,6)^r(e,11)^r(e,25))+((e&f0)^(~e&g))+K[i]+w[i],t2=(r(a,2)^r(a,13)^r(a,22))+((a&b0)^(a&c)^(b0&c));k=g;g=f0;f0=e;e=(d0+t1)>>>0;d0=c;c=b0;b0=a;a=(t1+t2)>>>0;}
    [a,b0,c,d0,e,f0,g,k].forEach((x,i)=>{h[i]=(h[i]+x)>>>0;});
  }
  return h.map(x=>x.toString(16).padStart(8,'0')).join('');
}
