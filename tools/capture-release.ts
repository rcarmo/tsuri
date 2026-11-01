import {join, dirname} from 'node:path';
import {mkdirSync} from 'node:fs';
import {createHash} from 'node:crypto';
import {assertionWitnesses, type DriverManifest} from './assertion-witness';
import {releaseSuites, snapshotInputs, sameInputs, validateCapturedInputs} from './release-inputs';

const [revision, source, work, assetDir, priorArchive, replayCheckpoint, hotReplay] = Bun.argv.slice(2);
if (![source, work, assetDir, priorArchive, replayCheckpoint, hotReplay].every(p => p?.startsWith('/'))) throw Error('supply revision and absolute source, work, assets, prior archive and both replay checkpoint paths');
if (!/^[0-9a-f]{40}$/.test(revision ?? '')) throw Error('supply the full frozen revision');
const metaDir = join(work, 'runs/final-' + revision.slice(0, 12));
const output = join(metaDir, 'archive');
const support = 'tests/release-support';
const suites = releaseSuites;
const sha = (b: Uint8Array) => createHash('sha256').update(b).digest('hex');
const plain = (s: string) => s.replace(/\x1b\[[0-9;]*m/g, '');
const git = (...args: string[]) => {
  const p = Bun.spawnSync(['git', '-C', source, ...args]);
  if (p.exitCode) throw Error(p.stderr.toString());
  return p.stdout.toString().trim();
};
if (git('rev-parse', 'HEAD') !== revision || git('status', '--porcelain')) throw Error('source checkout changed');
for (const name of ['capture-release.ts', 'assertion-witness.ts', 'release-inputs.ts']) {
  if (sha(await Bun.file(join(import.meta.dir, name)).bytes()) !== sha(await Bun.file(join(source, 'tools', name)).bytes())) throw Error('capture tooling differs from frozen source: ' + name);
}
const complete = await Bun.file(join(metaDir, 'complete.json')).json();
if (complete.revision !== revision || JSON.stringify(complete.suites) !== JSON.stringify(suites)) throw Error('execution gates incomplete');
const meta: Record<string, any> = {}, logs: Record<string, string> = {}, rawLogs: Record<string, Uint8Array> = {};
for (const name of suites) {
  const m = await Bun.file(join(metaDir, name + '.json')).json();
  const bytes = await Bun.file(m.log).bytes();
  const log = new TextDecoder().decode(bytes);
  if (m.log_sha256 !== sha(bytes) || m.revision !== revision || m.exit_code !== 0 || m.running || m.status_before !== '' || m.status_after !== '' || !log.startsWith('revision=' + revision + '\nstatus-before:\n') || !log.endsWith('exit_code=0\nstatus-after:\n')) throw Error('incomplete clean-source gate ' + name);
  meta[name] = m; logs[name] = plain(log); rawLogs[name] = bytes;
}
const passedCount = (text: string, noun: string) => {
  const m = text.match(new RegExp('^(\\d+) ' + noun + ' \\((\\d+) passed\\)$', 'm'));
  if (!m || m[1] !== m[2]) throw Error('incomplete ' + noun + ' counters');
  return Number(m[1]);
};
const bddScenarios = passedCount(logs.bdd, 'scenarios');
const bddSteps = passedCount(logs.bdd, 'steps');
const browserScenarios = passedCount(logs.browser, 'scenarios');
const browserSteps = passedCount(logs.browser, 'steps');
if (bddScenarios !== 60 || bddSteps !== 332 || browserScenarios !== 7 || browserSteps !== 44) throw Error('unexpected suite inventory; review contract before changing counts');
const nativeEvents = logs.check.split('\n').filter(s => s.startsWith('{')).map(s => JSON.parse(s));
if (nativeEvents.some(e => e.Action === 'output' && /^ok\s+.*\(cached\)/.test(e.Output ?? ''))) throw Error('cached native package result needs fresh execution');
const manifest: DriverManifest = await Bun.file(join(source, 'tests/assertion-execution.json')).json();
const mapping = new Map(manifest.assertions.map(a => [a.id, a]));
const required = await Bun.file(join(source, 'specs/tsuri-release-assertions.json')).json();
const assertionMap = new Map<string, string[]>(required.scenarios.map((s: any) => [s.id, s.assertions]));
if (assertionMap.size !== 29 || [...assertionMap.values()].flat().length !== 210 || mapping.size !== 210) throw Error('unexpected assertion inventory');
const knownIDs = new Set([...assertionMap.values()].flat());
for (const id of mapping.keys()) if (!knownIDs.has(id)) throw Error('execution mapping outside contract ' + id);
const witness = {schema: 'tsuri-assertion-witness-v1', revision, assertions: await assertionWitnesses(source, [...knownIDs], manifest, {bdd: logs.bdd, check: logs.check, suites: logs})};
const tracked = git('ls-tree', '-r', '--name-only', revision).split('\n');
for (const name of ['TestMultiEngineSearch', 'TestMultiEngineFieldSearch']) if (!logs.differential.includes('--- PASS: ' + name)) throw Error('missing differential test ' + name);
for (const target of ['linux/amd64', 'linux/arm64', 'darwin/amd64', 'darwin/arm64', 'windows/amd64']) if (!logs['cross-build'].includes('Cross-compiling CLI ' + target + ' (not platform execution)')) throw Error('missing cross-build ' + target);
if (!logs.differential.includes('chromium') || !logs.differential.includes('firefox') || !logs.differential.includes('webkit')) throw Error('missing differential engines');
if ((logs.fuzz.match(/^PASS$/gm) ?? []).length !== 2 || (logs.fuzz.match(/execs: [1-9]\d*/g) ?? []).length < 2) throw Error('active fuzzing not observed');
const benchmark = await Bun.file(join(metaDir, 'browser-report.json')).json();
if (benchmark.verdict !== 'pass') throw Error('benchmark rejected candidate');
const versions = await Bun.file(join(metaDir, 'runtime-versions.json')).json();
if (!versions.go.includes('go1.27.1') || !versions.playwright_version) throw Error('missing runtime versions');
if (!logs.bdd.includes('--- PASS: TestFieldDemoBrowser')) throw Error('missing actual preview browser driver');
const candidate = await snapshotInputs(source, join(work, 'runs/release/overlay.json'), assetDir);
const inputs = await snapshotInputs(source, join(metaDir, 'inputs/overlay.json'), join(metaDir, 'inputs/assets'));
if (!sameInputs(candidate.identity.files, inputs.identity.files)) throw Error('supplied assets differ from frozen execution inputs');
validateCapturedInputs(inputs, meta, benchmark, logs.assets);
let failedBDD: {metadata: any; bytes: Uint8Array} | undefined;
if (await Bun.file(join(metaDir, 'bdd-attempt-1.json')).exists()) {
  const failed = await Bun.file(join(metaDir, 'bdd-attempt-1.json')).json();
  const bytes = await Bun.file(failed.log).bytes(), log = new TextDecoder().decode(bytes);
  if (failed.log_sha256 !== sha(bytes) || failed.revision !== revision || failed.running !== false || failed.outcome !== 'failed' || !Number.isInteger(failed.exit_code) || typeof failed.status_after !== 'string' || failed.log === meta.bdd.log || !log.startsWith('revision='+revision+'\nstatus-before:\n') || !log.endsWith('exit_code='+failed.exit_code+'\nstatus-after:\n'+failed.status_after+(failed.status_after?'\n':''))) throw Error('preserved BDD failure log does not match its metadata');
  failedBDD = {metadata:failed,bytes};
}
const provenance = inputs.provenance;
const fixtures: Record<string, string> = {};
for (const f of tracked.filter(f => !f.startsWith('tests/evidence/') && !f.startsWith('client/dist/') && (f.startsWith('testdata/') || f.startsWith('specs/') || /\.(go|js|ts|sh|json)$/.test(f) || ['Makefile', 'go.mod', 'go.sum'].includes(f)))) fixtures[f] = sha(await Bun.file(join(source, f)).bytes());
const contracts = new Map<string, {steps: number, browser: boolean}>();
let total = 0;
for (const file of tracked.filter(f => /^specs\/features\/.*\.feature$/.test(f))) {
  let tags: string[] = [], inherited: string[] = [], active: any = null;
  const finish = () => {
    if (!active) return;
    const n = active.steps * (active.outline ? active.rows : 1);
    if (!active.external) { total += n; const prior = contracts.get(active.id); contracts.set(active.id, {steps: n + (prior?.steps || 0), browser: active.browser || prior?.browser || false}); }
    active = null;
  };
  for (const line of (await Bun.file(join(source, file)).text()).split('\n')) {
    const l = line.trim();
    if (l.startsWith('@')) { tags.push(...l.split(/\s+/)); continue; }
    if (l.startsWith('Feature:')) { inherited = tags; tags = []; continue; }
    if (/^Scenario(?: Outline)?:/.test(l)) { finish(); const t = [...inherited, ...tags]; tags = []; const id = t.find(x => /^@SC-\d+$/.test(x)); if (!id) throw Error('scenario without ID'); active = {id: id.slice(1), steps: 0, outline: l.startsWith('Scenario Outline'), rows: 0, examples: false, header: false, external: t.includes('@consumer-external'), browser: t.includes('@browser')}; continue; }
    if (!active) continue;
    if (/^(Given|When|Then|And|But)\s/.test(l)) active.steps++;
    if (l.startsWith('Examples:')) { active.examples = true; active.header = false; }
    if (active.examples && l.startsWith('|')) { if (active.header) active.rows++; else active.header = true; }
  }
  finish();
}
if (total !== bddSteps) throw Error('source and observed step totals differ');
// Re-extract tracked inputs on each attempt; no historical run is relabelled.
mkdirSync(output, {recursive: true});
const tar = Bun.spawnSync(['git', '-C', source, 'archive', revision]);
if (tar.exitCode) throw Error(tar.stderr.toString());
const extract = Bun.spawnSync(['tar', '-xf', '-', '-C', output], {stdin: tar.stdout});
if (extract.exitCode) throw Error(extract.stderr.toString());
const saveSupport = async (name: string, bytes: Uint8Array | string, fixture = true) => {
  const path = join(output, support, name); mkdirSync(dirname(path), {recursive: true}); await Bun.write(path, bytes);
  if (fixture) fixtures[support + '/' + name] = sha(await Bun.file(path).bytes());
};
for (const name of suites) { await saveSupport('logs/' + name + '.txt', rawLogs[name]); await saveSupport('metadata/' + name + '.json', JSON.stringify(meta[name], null, 2) + '\n'); }
for (const [name, bytes] of Object.entries(inputs.files)) await saveSupport('release-assets/' + name, bytes);
await saveSupport('release-inputs.json', JSON.stringify(inputs.identity, null, 2) + '\n');
await saveSupport('release-overlay.json', inputs.overlay);
await saveSupport('browser-report.json', JSON.stringify(benchmark, null, 2) + '\n');
await saveSupport('runtime-versions.json', JSON.stringify(versions, null, 2) + '\n');
await saveSupport('assertion-witness.json', JSON.stringify(witness, null, 2) + '\n');
await saveSupport('source-identity.json', JSON.stringify({revision, source_checkout: source, clean_before_after: true, build_id: provenance.build_id, sources: provenance.sources, source_overlay: inputs.identity.overlay_path, ordinary_asset_source: assetDir}, null, 2) + '\n');
await saveSupport('run-release-gates.ts', await Bun.file(join(source, 'tools/run-release-gates.ts')).bytes());
await saveSupport('go-json', await Bun.file(join(metaDir, 'go-json')).bytes());
if (failedBDD) {
  await saveSupport('attempts/bdd-attempt-1.json', JSON.stringify(failedBDD.metadata, null, 2) + '\n');
  await saveSupport('attempts/bdd-attempt-1.txt', failedBDD.bytes);
  await saveSupport('attempts/run-release-gates.ts', await Bun.file(join(source, 'tools/run-release-gates.ts')).bytes());
}
const checkpoint = replayCheckpoint;
for (const file of ['mixed-query-replay.bundle', 'mixed-query-replay.patch', 'logs/mixed-red.txt', 'logs/mixed-invalid-compilation.txt']) await saveSupport('replay/' + file, await Bun.file(join(checkpoint, file)).bytes());
for (const file of ['hot-only-replay.bundle', 'hot-only-replay.patch', 'logs/hot-only-red.txt', 'logs/hot-only-green.txt']) await saveSupport('hot-replay/' + file, await Bun.file(join(hotReplay, file)).bytes());
const prior = Bun.spawnSync(['tar', '-xOf', priorArchive, './tests/release-support/regression-replays.bundle']);
if (prior.exitCode) throw Error('missing preserved historical replay objects');
await saveSupport('regression-replays.bundle', prior.stdout);
const writer = Bun.spawnSync(['tar', '-xOf', priorArchive, './tests/release-support/write-overlay.ts']);
if (writer.exitCode) throw Error('missing portable overlay writer');
await saveSupport('write-overlay.ts', writer.stdout);
await saveSupport('README.md', `# Tsuri ${revision.slice(0, 7)} execution evidence\n\nAll eight execution gates passed at clean source ${revision}. The report and 29 scenario records were generated afterwards in this separate source archive. Historical runs are retained. The independent catalogue contains 210 assertions.\n\n## Validate the archive\n\nRun make release-check from the extracted root. It validates the report, current fixture hashes, assertion inventories, required runtime identities and preserved meaningful-red history. It does not execute the test suites.\n\n## Execution inputs\n\nThe tracked tools/capture-release.ts generates this archive. tools/assertion-witness.ts checks all 210 explicit execution requirements in tests/assertion-execution.json. assertion-witness.json records the observed units and source identities; labels and function existence cannot produce outcomes.\n\nThe original commands, source status and runtime environment are in metadata/ and logs/. The complete native check emitted JSON observations for the mapped tests. The tested source is the Git archive at the stated revision; generated evidence and support files are additional outputs. Source identity and asset identity are recorded separately in source-identity.json.\n\nThe five files in release-assets/ are the exact ordinary client assets used through the validated Go overlay. They preserve the source checkout's tracked distribution and the unrelated main-checkout distribution edits. For a new test run, create the project's scratch directories with make temp-dirs, then invoke write-overlay.ts with an absolute output path under the resolver's runs/ directory. Set GOFLAGS=-overlay=<that-path> when running Make suites. The helper is preserved unchanged from the previous acceptance archive.\n\nSC-001 browser evidence includes the actual TestFieldDemoBrowser static preview. Other required browser labels use the CDP runner; browser-report.json records its actual version. runtime-versions.json records the separate Playwright executable/version.\n\n## Measurements\n\nThe ratified synthetic 10,000-page loopback profile passed unchanged budgets. Cold-first-result p95: ${benchmark.cold_first_result.p95_ms} ms. Warm p95: ${benchmark.warm.p95_ms} ms. WASM linear-memory high-water: ${benchmark.peak_memory_bytes} bytes; JS/browser heap is excluded. Full metrics and asset measurements are in browser-report.json. Cross-build verifies compilation for five targets, without platform execution.\n\n## Replay evidence and approval\n\nregression-replays.bundle preserves the historical replay objects. replay/mixed-query-replay.bundle preserves the labelled ordinary-clause mutation and requires published prerequisite 2700fa1de2d94dc493febac302664786f7198e3a. Its behavioural failure and the separate invalid compilation attempt are retained under replay/logs/. Replay notes use the approved inherited-code exception.\n\nRui authorised independent review; acceptance requires its follow-up approval. No deployment or publication occurred; the live demo stays unchanged.\n`);
const inventory = (await Bun.file(join(source, 'specs/tsuri-traceability-seed.json')).json()).scenarios.filter((s: any) => s.profile !== 'consumer-external');
const quote = (s: string) => "'" + s.replaceAll("'", "'\\''") + "'";
const commandFor = (name: string) => 'CGO_ENABLED=0 GOFLAGS=' + quote(meta[name].environment.GOFLAGS) + ' PLAYWRIGHT_BROWSERS_PATH=' + quote(meta[name].environment.PLAYWRIGHT_BROWSERS_PATH) + ' ' + meta[name].command.map(quote).join(' ');
const scenarioReceipts: any[] = [];
for (const spec of inventory) {
  const ids = assertionMap.get(spec.id)!; const c = contracts.get(spec.id); if (!c?.steps) throw Error('scenario not run ' + spec.id);
  const path = join(output, 'tests/evidence', spec.id + '.json'); const record = await Bun.file(path).json();
  const native = new Set<string>(); for (const id of ids) for (const d of mapping.get(id)?.native ?? []) for (const name of d.tests) native.add(d.package + ':' + name);
  const commands = new Set(['bdd']);
  if (native.size) commands.add('check');
  for (const id of ids) for (const suite of mapping.get(id)?.suites ?? []) commands.add(suite);
  const runtimes: any[] = [{name: 'native', version: 'go1.27.1'}];
  if (c.browser || ['SC-001', 'SC-016', 'SC-022'].includes(spec.id)) runtimes.push({name: 'browser', version: spec.id === 'SC-001' ? versions.playwright_version : benchmark.browser, client_build_id: provenance.build_id, client_sources: provenance.sources});
  record.requirements = spec.requirements; record.feature = spec.feature;
  record.runs.push({result: 'passed', revision, clean: true, command: [...commands].map(commandFor).join('\n'), exit_code: 0, environment: {os_arch: 'linux/amd64', go: 'go1.27.1', runner: 'Godog v0.16.0; named native Go tests from complete check'}, fixtures, assertions: Object.fromEntries(ids.map(id => [id, 'passed'])), steps: {passed: c.steps + native.size, failed: 0, skipped: 0, undefined: 0, pending: 0}, runtimes, note: `Observed at the exact clean release revision. Full BDD ${bddScenarios} scenarios / ${bddSteps} steps passed; ${c.steps} steps belong to ${spec.id}. The complete native check observed all ${native.size} mapped native test units for this scenario; passed counts those units plus its Godog steps. Component commands ran separately with recorded clean source identities. The full execution manifest requires reviewed source/body pins and observed BDD, named-native or suite units for every assertion. assertion-witness.json records each concrete binding. Native observations corroborate opaque subprocess steps without reconstructing their discarded output. SC-001 browser evidence includes TestFieldDemoBrowser's actual interactive static preview; other browser labels use the CDP runner. Historical runs retained. Supporting logs and metadata are hashed in fixtures. Independent release review/approval is separate.`});
  await Bun.write(path, JSON.stringify(record, null, 2) + '\n');
  scenarioReceipts.push({id: spec.id, evidence: 'tests/evidence/' + spec.id + '.json', assertions: ids});
}
const units: Record<string, number> = {check: 4, bdd: bddSteps, browser: browserSteps, differential: (logs.differential.match(/^--- PASS:/gm) ?? []).length, fuzz: 2, 'cross-build': 5, assets: 2, 'bench-browser': 1};
if (Object.values(units).some(n => n <= 0)) throw Error('empty suite units');
const receipts = suites.map(name => ({name, revision, clean: true, command: commandFor(name), environment: {os_arch: 'linux/amd64', go: 'go1.27.1', runner: name === 'check' ? 'make lint + spec-check + complete native tests (JSON observations)' : name === 'fuzz' ? 'Go active fuzzing' : name === 'cross-build' ? 'tools/cross-build.sh; compilation only' : 'Go/Godog/browser execution'}, exit_code: 0, steps: {passed: units[name], failed: 0, skipped: 0, undefined: 0, pending: 0}, verdict: 'pass'}));
if (git('rev-parse', 'HEAD') !== revision || git('status', '--porcelain')) throw Error('source changed during capture');
await Bun.write(join(output, 'tests/release-report.json'), JSON.stringify({schema: 'tsuri-release-report-v1', revision, clean: true, scenarios: scenarioReceipts, suites: receipts}, null, 2) + '\n');
console.log(JSON.stringify({revision, output, scenarios: scenarioReceipts.length, assertions: 210, fixtures: Object.keys(fixtures).length, suiteUnits: units, benchmark: {verdict: benchmark.verdict, cold_p95_ms: benchmark.cold_first_result.p95_ms, warm_p95_ms: benchmark.warm.p95_ms, peak_wasm_bytes: benchmark.peak_memory_bytes}}, null, 2));
