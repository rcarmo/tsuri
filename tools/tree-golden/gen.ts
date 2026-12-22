// Independent TSURI-006 Major 3 CDC boundary oracle. No Go process or Tsuri imports.
// bun tools/tree-golden/gen.ts [testdata/fixtures/tree-cdc.json]
import {createHash} from "node:crypto";
import {dirname} from "node:path";
import {mkdirSync} from "node:fs";
function head(major:number,n:number):Buffer{if(n<24)return Buffer.from([major*32+n]);if(n<256)return Buffer.from([major*32+24,n]);if(n<65536){const b=Buffer.alloc(3);b[0]=major*32+25;b.writeUInt16BE(n,1);return b}const b=Buffer.alloc(5);b[0]=major*32+26;b.writeUInt32BE(n,1);return b}
const roles=[1,2,3,4,5,6];const cases=[];
for(const role of roles)for(const level of [0,1]){
 const id=![1,3].includes(role);
 const keys=Array.from({length:640},(_,i)=>id?i*65537:role===3?`tag\x00k${i.toString().padStart(4,"0")}`:`k${i.toString().padStart(4,"0")}\x00\x01`);
 const sizes=keys.map((_,i)=>18+(i*97)%1700);
 const hash=keys.map(key=>{const b=typeof key==="number"?head(0,key):Buffer.concat([head(3,Buffer.byteLength(key)),Buffer.from(key)]);return createHash("sha256").update(Buffer.concat([Buffer.from("tsuri-cdc-3"),Buffer.from([role,level]),b])).digest().readUInt32BE(0)});
 const isNode=level>0,isTermLeaf=role===1&&level===0,isPageLeaf=role===6&&level===0;
 const min=isNode?4096:isTermLeaf?6144:isPageLeaf?1024:16384;
 const target=isNode?16384:isTermLeaf?20480:isPageLeaf?4096:65536;
 const max=(isNode||isTermLeaf)?65536:isPageLeaf?16384:262144;
 const cuts=[];let s=0;for(let i=0;i<keys.length;i++){s+=sizes[i];const threshold=Number(((1n<<32n)*BigInt(Math.min(sizes[i],target-min)))/BigInt(target-min));if(i===keys.length-1||s+(sizes[i+1]??0)>max||s>=min&&hash[i]<threshold){cuts.push(i+1);s=0}}
 cases.push({role,level,keys,sizes,hashes:hash,cuts});
}
const file=process.argv[2]??"testdata/fixtures/tree-cdc.json";mkdirSync(dirname(file),{recursive:true});await Bun.write(file,JSON.stringify({schema:"tsuri-cdc-3",cases},null,2)+"\n");console.log(`${cases.length} Major 3 CDC cases written to ${file}`);
