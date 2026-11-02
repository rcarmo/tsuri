// Independent TSURI-006 CDC boundary oracle. No Go process or Tsuri imports.
// bun tools/tree-golden/gen.ts [testdata/fixtures/tree-cdc.json]
import {createHash} from "node:crypto";
import {dirname} from "node:path";
import {mkdirSync} from "node:fs";
function head(major:number,n:number):Buffer{if(n<24)return Buffer.from([major*32+n]);if(n<256)return Buffer.from([major*32+24,n]);if(n<65536){const b=Buffer.alloc(3);b[0]=major*32+25;b.writeUInt16BE(n,1);return b}const b=Buffer.alloc(5);b[0]=major*32+26;b.writeUInt32BE(n,1);return b}
const roles=[1,2,3,4,5,6,7,64,65,66];const cases=[];
for(const role of roles)for(const level of [0,1]){
 const id=![1,3,65,66].includes(role);const keys=Array.from({length:160},(_,i)=>id?i*65537:role===66?i.toString(16).padStart(64,"0"):`${role===3?"tag\x00":""}k${i.toString().padStart(4,"0")}`);
 const sizes=keys.map((_,i)=>18+(i*97)%1700); // Independent canonical-item byte sizes.
 const hash=keys.map(key=>{const b=typeof key==="number"?head(0,key):role===66?Buffer.concat([head(2,32),Buffer.from(key,"hex")]):Buffer.concat([head(3,Buffer.byteLength(key)),Buffer.from(key)]);return createHash("sha256").update(Buffer.concat([Buffer.from("tsuri-cdc-2"),Buffer.from([role,level]),b])).digest().readUInt32BE(0)});
 const chunk=level>0||role===2||role===4;const min=chunk?4096:2048,target=chunk?16384:8192,max=chunk?65536:32768;
 const cuts=[];let s=0;for(let i=0;i<keys.length;i++){s+=sizes[i];const threshold=Number(((1n<<32n)*BigInt(Math.min(sizes[i],target-min)))/BigInt(target-min));if(i===keys.length-1||s+(sizes[i+1]??0)>max||s>=min&&hash[i]<threshold){cuts.push(i+1);s=0}}
 cases.push({role,level,keys,sizes,hashes:hash,cuts});
}
const file=process.argv[2]??"testdata/fixtures/tree-cdc.json";mkdirSync(dirname(file),{recursive:true});await Bun.write(file,JSON.stringify({schema:"tsuri-cdc-2",cases},null,2)+"\n");console.log(`${cases.length} CDC cases written to ${file}`);
