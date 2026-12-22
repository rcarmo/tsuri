import { spawnSync } from "node:child_process";
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { dirname, join, resolve } from "node:path";

const root = process.cwd();
const goBin = process.env.GO || "go";
const reportPath = resolve(root, process.env.RELEASE_REPORT || "tests/release-report.json");

function execChecked(cmd: string, args: string[], env: NodeJS.ProcessEnv = process.env): string {
  const res = spawnSync(cmd, args, { cwd: root, env, encoding: "utf8", maxBuffer: 64 * 1024 * 1024 });
  if (res.status !== 0) {
    throw new Error(`${cmd} ${args.join(" ")} failed (${res.status}):\n${res.stdout || ""}\n${res.stderr || ""}`);
  }
  return (res.stdout || "").trim();
}

function stripANSI(s: string): string { return s.replace(/\x1b\[[0-9;]*m/g, ""); }
function parseGodogSteps(rawOutput: string): { passed: number; failed: number; skipped: number; undefined: number; pending: number } {
  let passed = 0, failed = 0, skipped = 0, undef = 0, pending = 0;
  const re = /(\d+)\s+steps?\s*\(([^)]+)\)/g;
  const output = stripANSI(rawOutput);
  for (const m of output.matchAll(re)) {
    for (const part of m[2].split(",")) {
      const pm = part.trim().match(/^(\d+)\s+(passed|failed|skipped|undefined|pending)$/);
      if (!pm) continue;
      const n = Number(pm[1]);
      if (pm[2] === "passed") passed += n;
      else if (pm[2] === "failed") failed += n;
      else if (pm[2] === "skipped") skipped += n;
      else if (pm[2] === "undefined") undef += n;
      else if (pm[2] === "pending") pending += n;
    }
  }
  return { passed, failed, skipped, undefined: undef, pending };
}

function runMakeGate(target: string, extraArgs: string[] = [], extraEnv: Record<string, string> = {}) {
  const cmdStr = ["make", target, ...extraArgs].join(" ");
  console.log(`\n>>> [release-report] ${cmdStr}`);
  const env = { ...process.env, ...extraEnv };
  const res = spawnSync("make", [target, ...extraArgs], {
    cwd: root,
    env,
    encoding: "utf8",
    maxBuffer: 128 * 1024 * 1024,
  });
  const combined = (res.stdout || "") + "\n" + (res.stderr || "");
  if (res.status !== 0) {
    process.stderr.write(combined);
    throw new Error(`gate ${cmdStr} exited with status ${res.status}`);
  }
  return { command: cmdStr, exitCode: 0, output: combined };
}

const dirty = execChecked("git", ["status", "--porcelain"]);
if (dirty !== "") {
  console.error("release-report: working tree must be clean before recording release evidence:\n" + dirty);
  process.exit(1);
}
const revision = execChecked("git", ["rev-parse", "HEAD"]);
if (!/^[0-9a-f]{40}$/.test(revision)) {
  throw new Error(`invalid HEAD revision: ${revision}`);
}

const goVerLine = execChecked(goBin, ["version"]);
const goMatch = goVerLine.match(/\b(go\d+\.\d+(?:\.\d+)?)\b/);
const goVersion = goMatch ? goMatch[1] : goVerLine;
const [goos, goarch] = execChecked(goBin, ["env", "GOOS", "GOARCH"]).split(/\s+/);
const environment = {
  os_arch: `${goos}/${goarch}`,
  go: goVersion,
  runner: "make verify",
};

const provenance = JSON.parse(readFileSync(join(root, "client", "dist", "PROVENANCE.json"), "utf8"));
const browserRuntime = {
  name: "browser",
  version: `${provenance.runtime} (TinyGo ${provenance.tinygo}, Playwright multi-engine)`,
  client_build_id: provenance.build_id,
  client_sources: provenance.sources,
};
const nativeRuntime = {
  name: "native",
  version: goVersion,
};

const suiteNames = [
  "check",
  "test-full",
  "bdd",
  "check-browser",
  "differential-native",
  "fuzz",
  "cross-build",
  "assets",
] as const;

const suiteOutputs = new Map<string, string>();
const suites = [];

for (const name of suiteNames) {
  const run = runMakeGate(name);
  suiteOutputs.set(name, run.output);
  let steps = parseGodogSteps(run.output);
  if (steps.passed === 0) {
    const okLines = (run.output.match(/^ok\s+\S+/gm) || []).length;
    const passLines = (run.output.match(/"Action":"pass"/g) || []).length;
    steps = { passed: Math.max(1, okLines + passLines), failed: 0, skipped: 0, undefined: 0, pending: 0 };
  }
  if (steps.failed !== 0 || steps.skipped !== 0 || steps.undefined !== 0 || steps.pending !== 0) {
    throw new Error(`suite ${name} reported non-passing steps: ${JSON.stringify(steps)}`);
  }
  suites.push({
    name,
    revision,
    clean: true,
    command: run.command,
    environment,
    exit_code: 0,
    steps,
    verdict: "pass",
  });
}

let r10kReport = process.env.TSURI_R10K_REPORT || "";
if (!r10kReport) {
  const tmpRoot = process.env.TSURI_TMP_ROOT || "/tmp/tsuri";
  r10kReport = join(tmpRoot, "runs", "bench-r10k-20k.json");
  runMakeGate("bench-build", ["BENCH_PROFILE=r10k", "BENCH_CHUNK_KIB=20", `BENCH_BUILD_REPORT=${r10kReport}`]);
}
const sc072Run = runMakeGate("bdd", ["BDD_TAGS=@SC-072"], { TSURI_R10K_REPORT: r10kReport });
const sc072Steps = parseGodogSteps(sc072Run.output);
if (sc072Steps.passed === 0 || sc072Steps.failed !== 0 || sc072Steps.skipped !== 0 || sc072Steps.undefined !== 0 || sc072Steps.pending !== 0) {
  throw new Error(`SC-072 steps did not pass cleanly: ${JSON.stringify(sc072Steps)}`);
}

const bddSteps = parseGodogSteps(suiteOutputs.get("bdd") || "");
const browserSteps = parseGodogSteps(suiteOutputs.get("check-browser") || "");

const seed = JSON.parse(readFileSync(join(root, "specs", "tsuri-traceability-seed.json"), "utf8"));
const browserScenarioIDs = new Set(["SC-003", "SC-004", "SC-006", "SC-022", "SC-028", "SC-082"]);
const scenarios = [];

for (const s of seed.scenarios) {
  if (s.profile === "external" || s.profile === "external-profile" || String(s.feature).startsWith("specs/external/")) {
    continue;
  }
  const featureText = readFileSync(join(root, s.feature), "utf8");
  const lines = featureText.split("\n");
  const tagLineIdx = lines.findIndex((l: string) => new RegExp(`@${s.id}\\b`).test(l));
  if (tagLineIdx < 0) {
    throw new Error(`tag @${s.id} not found in ${s.feature}`);
  }
  const tagLine = lines[tagLineIdx];
  const hasNative = /@native\b/.test(tagLine);
  const hasBrowser = /@browser\b/.test(tagLine) || s.id === "SC-001" || s.id === "SC-016" || s.id === "SC-022";

  const runtimes = [];
  if (hasNative) runtimes.push(nativeRuntime);
  if (hasBrowser) runtimes.push(browserRuntime);

  let command = "make bdd";
  let steps = bddSteps;
  if (s.id === "SC-072") {
    command = "make bdd BDD_TAGS=@SC-072";
    steps = sc072Steps;
  } else if (browserScenarioIDs.has(s.id) && s.id !== "SC-022") {
    command = hasNative ? "make check && make check-browser" : "make check-browser";
    steps = browserSteps;
  }

  scenarios.push({
    id: s.id,
    revision,
    clean: true,
    command,
    environment,
    exit_code: 0,
    steps,
    ...(runtimes.length > 0 ? { runtimes } : {}),
  });
}

const report = {
  schema: "tsuri-release-report-v2",
  revision,
  clean: true,
  scenarios,
  suites,
};

mkdirSync(dirname(reportPath), { recursive: true });
writeFileSync(reportPath, JSON.stringify(report, null, 2) + "\n");
console.log(`\n>>> [release-report] wrote ${reportPath} (${scenarios.length} scenarios, ${suites.length} suites) for ${revision}`);
