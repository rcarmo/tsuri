import {createHash} from 'node:crypto';
import {realpath, mkdir, mkdtemp, writeFile, chmod, rename, rm} from 'node:fs/promises';
import {existsSync} from 'node:fs';
import {isAbsolute, join} from 'node:path';

export const releaseSuites = ['check', 'bdd', 'browser', 'differential', 'fuzz', 'cross-build', 'assets', 'bench-browser'];
const assetNames = ['core.wasm', 'tsuri.js', 'wasm_exec.js', 'worker.js'];
export const releaseFiles = ['PROVENANCE.json', ...assetNames];
const sha = (b: Uint8Array | string) => createHash('sha256').update(b).digest('hex');
const hex = /^[a-f0-9]{64}$/;
export type InputIdentity = {
  schema: string; source: string; asset_dir: string; overlay_path: string; overlay_sha256: string;
  files: Record<string, {sha256: string; size: number}>;
};
export type InputSnapshot = {identity: InputIdentity; files: Record<string, Uint8Array>; overlay: Uint8Array; provenance: any};
const canonical = (v: any): string => JSON.stringify(v, (_key, value) => value && typeof value === 'object' && !Array.isArray(value)
  ? Object.fromEntries(Object.keys(value).sort().map(k => [k, value[k]])) : value);
export function sameInputs(a: unknown, b: unknown): boolean { return canonical(a) === canonical(b); }
function keys(value: any, expected: string[]) {
  if (!value || typeof value !== 'object' || Array.isArray(value) || !sameInputs(Object.keys(value).sort(), [...expected].sort())) throw Error('invalid release input inventory');
}

// Retain these exact bytes for archival; later filesystem reads cannot replace them.
export async function snapshotInputs(source: string, overlayPath: string, assetDir: string): Promise<InputSnapshot> {
  if (![source, overlayPath, assetDir].every(isAbsolute)) throw Error('absolute release input paths required');
  if (await realpath(source) !== source || await realpath(assetDir) !== assetDir || await realpath(overlayPath) !== overlayPath) throw Error('canonical release input paths required');
  const overlay = await Bun.file(overlayPath).bytes();
  const replacements = JSON.parse(new TextDecoder().decode(overlay));
  keys(replacements, ['Replace']);
  keys(replacements.Replace, releaseFiles.map(n => join(source, 'client/dist', n)));
  const files: Record<string, Uint8Array> = {}, hashes: InputIdentity['files'] = {};
  for (const n of releaseFiles) {
    const path = join(assetDir, n);
    if (replacements.Replace[join(source, 'client/dist', n)] !== path || await realpath(path) !== path) throw Error('unexpected release overlay replacement: ' + n);
    const bytes = await Bun.file(path).bytes();
    if (!bytes.length || bytes.length > (16 << 20)) throw Error('invalid release asset size: ' + n);
    files[n] = bytes; hashes[n] = {sha256: sha(bytes), size: bytes.length};
  }
  const provenance = JSON.parse(new TextDecoder().decode(files['PROVENANCE.json']));
  keys(provenance, ['schema','build_id','runtime','go','tinygo','llvm','binaryen','command','optimise_command','sources','assets']);
  if (provenance.schema !== 'tsuri-client-provenance-v3' || provenance.runtime !== 'tinygo-wasip1-jspi' || provenance.go !== 'go1.27.1' || provenance.tinygo !== '0.44.0' || provenance.llvm !== '22.1.4' || provenance.binaryen !== 'wasm-opt version 131 (version_131)' || !hex.test(provenance.sources) || !['command','optimise_command'].every(key => Array.isArray(provenance[key]) && provenance[key].length && provenance[key].every((s: any) => typeof s === 'string' && s))) throw Error('invalid release provenance');
  keys(provenance.assets, assetNames);
  for (const n of assetNames) {
    keys(provenance.assets[n], ['digest','size']);
    if (provenance.assets[n].digest !== hashes[n].sha256 || provenance.assets[n].size !== hashes[n].size) throw Error('release asset differs from provenance: ' + n);
  }
  const build = sha(assetNames.map(n => n + ' ' + hashes[n].sha256 + '\n').join('')).slice(0,16);
  if (provenance.build_id !== build) throw Error('release build ID differs from assets');
  return {identity:{schema:'tsuri-release-inputs-v1',source,asset_dir:assetDir,overlay_path:overlayPath,overlay_sha256:sha(overlay),files:hashes}, files, overlay, provenance};
}

// The producer's paths stay mutable. Go reads only these private, read-only copies.
export async function freezeInputs(candidate: InputSnapshot, metaDir: string): Promise<InputSnapshot> {
  const destination = join(metaDir, 'inputs');
  if (!existsSync(destination)) {
    await mkdir(metaDir, {recursive:true});
    const staging = await mkdtemp(join(metaDir, 'inputs-prepare-'));
    try {
      await chmod(staging, 0o700);
      await mkdir(join(staging,'assets'), {mode:0o700});
      for (const [name, bytes] of Object.entries(candidate.files)) await writeFile(join(staging,'assets',name),bytes,{mode:0o444});
      const overlay = {Replace:Object.fromEntries(releaseFiles.map(n => [join(candidate.identity.source,'client/dist',n),join(destination,'assets',n)]))};
      await writeFile(join(staging,'overlay.json'),JSON.stringify(overlay,null,2)+'\n',{mode:0o444});
      await rename(staging,destination);
    } catch (error) { await rm(staging,{recursive:true,force:true}); throw error; }
  }
  const frozen = await snapshotInputs(candidate.identity.source,join(destination,'overlay.json'),join(destination,'assets'));
  if (!sameInputs(candidate.identity.files,frozen.identity.files)) throw Error('candidate assets differ from frozen execution inputs');
  return frozen;
}

export function validateGateInputs(snapshot: InputSnapshot, gate: any): void {
  if (gate?.outcome !== 'passed' || gate.revision_before !== gate.revision || gate.revision_after !== gate.revision) throw Error('gate revision outcome is not reusable');
  if (!gate || !sameInputs(gate.inputs_before, snapshot.identity) || !sameInputs(gate.inputs_after, snapshot.identity)) throw Error('gate release inputs changed or missing');
  if (gate.environment?.GOFLAGS !== '-overlay=' + snapshot.identity.overlay_path + ' -timeout=60m') throw Error('gate overlay flags differ from recorded inputs');
  if (gate.environment?.CGO_ENABLED !== '0') throw Error('gate did not record CGO_ENABLED=0');
}

export function validateCapturedInputs(snapshot: InputSnapshot, gates: Record<string, any>, benchmark: any, assetsLog: string): void {
  for (const name of releaseSuites) validateGateInputs(snapshot, gates[name]);
  if (!sameInputs(benchmark.runtime, snapshot.provenance)) throw Error('benchmark client differs from executed assets');
  // The Go test uses internal/clientsrc.Digest and client.AssembleEntry; do not duplicate them here.
  const events = assetsLog.split('\n').filter(l => l.startsWith('{')).map(l => JSON.parse(l));
  const pkg = 'gitea.local/rcarmo/tsuri/client', test = 'TestDistIsCurrent';
  let started = false, passed = false;
  for (const e of events) {
    if (e.Package !== pkg) continue;
    if (e.Action === 'output' && /\(cached\)/.test(e.Output ?? '')) throw Error('cached asset source-currentness observation');
    if (e.Test === test && e.Action === 'run') started = true;
    if (e.Test === test && e.Action === 'pass' && started) passed = true;
    if (['skip','fail'].includes(e.Action) && (!e.Test || e.Test === test || e.Test.startsWith(test+'/'))) throw Error('failed asset source-currentness observation');
  }
  if (!passed) throw Error('unexecuted asset source-currentness test');
}
