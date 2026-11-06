import {test,expect} from 'bun:test';
import {mkdtempSync,mkdirSync,readFileSync,rmSync,writeFileSync} from 'node:fs';
import {tmpdir} from 'node:os';
import {join,resolve} from 'node:path';

test('typed codec regenerates exactly from the reviewed Go schema',async()=>{
 const dir=mkdtempSync(join(tmpdir(),'record-codec-'));
 try{
  mkdirSync(join(dir,'format'));
  writeFileSync(join(dir,'format/types.go'),readFileSync('format/types.go'));
  const generated=Bun.spawn([process.execPath,resolve('tools/record-codec/gen.ts')],{cwd:dir,stdout:'pipe',stderr:'pipe'});
  expect(await generated.exited).toBe(0);
  const formatted=Bun.spawn(['gofmt','-w','format/record_codec_generated.go'],{cwd:dir,stdout:'pipe',stderr:'pipe'});
  expect(await formatted.exited).toBe(0);
  expect(readFileSync(join(dir,'format/record_codec_generated.go'),'utf8')).toBe(readFileSync('format/record_codec_generated.go','utf8'));
 }finally{rmSync(dir,{recursive:true,force:true})}
});
