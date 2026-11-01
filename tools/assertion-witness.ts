import { createHash } from "node:crypto";
import { basename, isAbsolute, join, relative } from "node:path";
import { realpath } from "node:fs/promises";

export type BodyPin = { start: number; end: number; sha256: string };
export type SourcePin = { path: string; source_sha256: string; bodies: BodyPin[] };
export type BDDDriver = SourcePin & { expression: string; registration_line: number; checks?: SourcePin[] };
export type NativeDriver = SourcePin & { package: string; tests: string[] };
export type AssertionDriver = {
  id: string;
  review: string;
  bdd: BDDDriver[];
  native: NativeDriver[];
  suites: string[];
};
export type DriverManifest = { schema: string; assertions: AssertionDriver[] };
export type Observations = { bdd: string; check: string; suites: Record<string, string> };
export type Witness = { kind: "bdd" | "native" | "suite"; unit: string; source?: string; sha256?: string };
const hash = (bytes: Uint8Array) => createHash("sha256").update(bytes).digest("hex");
const plain = (text: string) => text.replace(/\x1b\[[0-9;]*m/g, "");
const digest = /^[a-f0-9]{64}$/;

// Source pins identify reviewed code. Only observed passed units produce witnesses.
export async function assertionWitnesses(
  root: string, catalogue: string[], manifest: DriverManifest, observations: Observations,
): Promise<Record<string, Witness[]>> {
  if (manifest.schema !== "tsuri-assertion-execution-v1") throw Error("unsupported execution manifest");
  const required = new Set(catalogue);
  if (!required.size || required.size !== catalogue.length) throw Error("invalid assertion catalogue");
  const base = await realpath(root);
  const sources = new Map<string, Uint8Array>();
  const pin = async (driver: SourcePin) => {
    const path = driver.path;
    if (!path || isAbsolute(path) || path.includes("\\") || path.split("/").some(x => !x || x === "." || x === "..")) throw Error("unsafe driver source");
    let bytes = sources.get(path);
    if (!bytes) {
      const resolved = await realpath(join(base, path));
      const rel = relative(base, resolved);
      if (rel === ".." || rel.startsWith("../") || isAbsolute(rel)) throw Error("driver source escapes root");
      bytes = await Bun.file(resolved).bytes();
      sources.set(path, bytes);
    }
    if (!digest.test(driver.source_sha256) || hash(bytes) !== driver.source_sha256) throw Error("stale reviewed source " + path);
    if (!Array.isArray(driver.bodies) || !driver.bodies.length) throw Error("missing reviewed body " + path);
    for (const body of driver.bodies) {
      if (!Number.isSafeInteger(body.start) || !Number.isSafeInteger(body.end) || body.start < 0 || body.end <= body.start || body.end > bytes.length || !digest.test(body.sha256) || hash(bytes.subarray(body.start, body.end)) !== body.sha256) throw Error("stale reviewed body " + path);
    }
    return new TextDecoder().decode(bytes);
  };
  const bdd = plain(observations.bdd);
  for (const noun of ["scenarios", "steps"]) {
    const count = bdd.match(new RegExp("^(\\d+) " + noun + " \\((\\d+) passed\\)$", "m"));
    if (!count || Number(count[1]) <= 0 || count[1] !== count[2]) throw Error("incomplete observed BDD " + noun);
  }
  const steps = bdd.split("\n").flatMap(line => {
    const m = line.match(/^\s*(?:Given|When|Then|And|But)\s+(.+?)\s+#\s+([^\s:]+\.go):(\d+)\s+->\s+.+$/);
    return m ? [{ text: m[1], file: m[2], line: Number(m[3]) }] : [];
  });
  const events = observations.check.split("\n").filter(line => line.startsWith("{")).map(line => JSON.parse(line));
  if (events.some(e => e.Action === "output" && /^ok\s+.*\(cached\)/.test(e.Output ?? ""))) throw Error("cached native execution");
  if (events.some(e => e.Action === "fail" && !e.Test)) throw Error("failed native package");
  const started = new Set<string>(), passed = new Set<string>();
  const rejected = events.filter(e => ["fail", "skip"].includes(e.Action) && e.Test).map(e => e.Package + ":" + e.Test);
  for (const event of events) {
    if (!event.Test) continue;
    const unit = event.Package + ":" + event.Test;
    if (event.Action === "run") started.add(unit);
    if (event.Action === "pass" && started.has(unit)) passed.add(unit);
  }
  const result: Record<string, Witness[]> = Object.create(null);
  for (const entry of manifest.assertions) {
    if (!required.has(entry.id) || Object.hasOwn(result, entry.id)) throw Error("unexpected or duplicate assertion " + entry.id);
    if (!entry.review.trim()) throw Error("missing source review " + entry.id);
    const witnesses: Witness[] = [];
    for (const driver of entry.bdd) {
      const text = await pin(driver);
      for (const check of driver.checks ?? []) await pin(check);
      if (!Number.isSafeInteger(driver.registration_line) || driver.registration_line <= 0 || !driver.expression.startsWith("^") || !driver.expression.endsWith("$")) throw Error("invalid step binding " + entry.id);
      const registration = text.split("\n")[driver.registration_line - 1] ?? "";
      if (!registration.includes(".Step(`" + driver.expression + "`,")) throw Error("missing registered step " + entry.id);
      const expression = new RegExp(driver.expression);
      const found = steps.filter(s => s.file === basename(driver.path) && s.line === driver.registration_line && expression.test(s.text));
      if (!found.length) throw Error("unexecuted BDD step " + entry.id + ":" + driver.expression);
      witnesses.push({ kind: "bdd", unit: driver.expression, source: driver.path, sha256: driver.source_sha256 });
    }
    for (const driver of entry.native) {
      const text = await pin(driver);
      if (!/^\.\/[a-zA-Z0-9_/-]+$/.test(driver.package) || driver.package.slice(2) !== driver.path.slice(0, driver.path.lastIndexOf("/")) || !driver.tests.length || new Set(driver.tests).size !== driver.tests.length) throw Error("invalid native binding " + entry.id);
      for (const test of driver.tests) {
        if (!/^Test\w+$/.test(test) || !new RegExp("^func " + test + "\\(", "m").test(text)) throw Error("missing named test " + entry.id + ":" + test);
        const unit = "gitea.local/rcarmo/tsuri/" + driver.package.slice(2) + ":" + test;
        if (!passed.has(unit) || events.some(e => e.Action === "skip" && !e.Test && e.Package === "gitea.local/rcarmo/tsuri/" + driver.package.slice(2)) || rejected.some(name => name === unit || name.startsWith(unit + "/"))) throw Error("unexecuted native test " + entry.id + ":" + test);
        witnesses.push({ kind: "native", unit, source: driver.path, sha256: driver.source_sha256 });
      }
    }
    for (const name of entry.suites) {
      if (!["check", "bdd", "browser", "differential", "fuzz", "cross-build", "assets", "bench-browser"].includes(name)) throw Error("unknown execution suite " + name);
      const log = observations.suites[name];
      if (!log || !log.endsWith("exit_code=0\nstatus-after:\n")) throw Error("absent successful suite " + entry.id + ":" + name);
      if (name === "fuzz") {
        const fuzz = plain(log);
        const sections = fuzz.split(/(?=^bash tools\/run-harness\.sh fuzz-(?:format|analysis) tests )/m);
        for (const [scope, target] of [["format", "FuzzDecodeRecord"], ["analysis", "FuzzAnalyseText"]]) {
          const matches = sections.filter(s => s.startsWith("bash tools/run-harness.sh fuzz-" + scope + " tests "));
          const section = matches[0] ?? "";
          if (matches.length !== 1 || !section.includes("-fuzz '^" + target + "$'") || !/^fuzz: .*execs: [1-9]\d*/m.test(section) || !/^PASS$/m.test(section) || !new RegExp("^ok\\s+gitea.local/rcarmo/tsuri/" + scope + "\\s+", "m").test(section)) throw Error("active fuzz witness missing: " + target);
        }
      }
      witnesses.push({ kind: "suite", unit: name, sha256: hash(new TextEncoder().encode(log)) });
    }
    if (!witnesses.length) throw Error("empty execution requirement " + entry.id);
    result[entry.id] = witnesses;
  }
  if (Object.keys(result).length !== required.size) throw Error("incomplete execution manifest");
  return result;
}
