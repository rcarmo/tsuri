import { afterEach, expect, test } from "bun:test";
import { createHash } from "node:crypto";
import { mkdtemp, rm, symlink } from "node:fs/promises";
import { join } from "node:path";
import { assertionWitnesses, type DriverManifest, type Observations, type SourcePin } from "./assertion-witness";

const scratch = process.env.TSURI_SCRATCH_DIR;
if (!scratch) throw Error("run with make assertion-driver-test");
const dirs: string[] = [];
afterEach(async () => { for (const dir of dirs.splice(0)) await rm(dir, { recursive: true, force: true }); });
const sha = (bytes: string) => createHash("sha256").update(bytes).digest("hex");
const id = "A-SC001-001";
const expression = "^the checked value is correct$";
const source = ["package bdd", "// A-SC001-001 also appears in an unused helper.", "func checked() error { return nil }", "func unused() error { return nil }", "func register() {", " ctx.Step(`" + expression + "`, w.checked)", "}", ""].join("\n");
function pin(path: string, text: string): SourcePin {
  const start = text.indexOf("{ return nil }");
  const end = start + "{ return nil }".length;
  return { path, source_sha256: sha(text), bodies: [{ start, end, sha256: sha(text.slice(start, end)) }] };
}
async function fixture() {
  const root = await mkdtemp(join(scratch!, "assertions-")); dirs.push(root);
  await Bun.write(join(root, "tests/bdd/steps_test.go"), source);
  const native = "package search\nfunc TestNamed(t *testing.T) { return nil }\n";
  await Bun.write(join(root, "search/matcher_test.go"), native);
  const manifest: DriverManifest = { schema: "tsuri-assertion-execution-v1", assertions: [{ id, review: "Synthetic source/body and observation fixture.", bdd: [{ ...pin("tests/bdd/steps_test.go", source), expression, registration_line: 6 }], native: [], suites: [] }] };
  const observations: Observations = { bdd: " Then the checked value is correct # steps_test.go:6 -> bdd.checked\n1 scenarios (1 passed)\n1 steps (1 passed)\n", check: "", suites: {} };
  const check = () => assertionWitnesses(root, [id], manifest, observations);
  const useNative = () => {
    manifest.assertions[0].bdd = [];
    manifest.assertions[0].native = [{ ...pin("search/matcher_test.go", native), package: "./search", tests: ["TestNamed"] }];
    observations.check = ["run", "pass"].map(Action => JSON.stringify({ Action, Package: "gitea.local/rcarmo/tsuri/search", Test: "TestNamed" })).join("\n");
  };
  return { root, manifest, observations, check, useNative };
}

test("extraction witnesses pin their moved callbacks and reviewed fixtures", async () => {
  const manifest: DriverManifest = await Bun.file("tests/assertion-execution.json").json();
  for (const [id, callback] of [["A-SC023-001", "equalsExpected"], ["A-SC023-002", "excludesHiddenText"]]) {
    const driver = manifest.assertions.find(row => row.id === id)!.bdd[0];
    const registration = (await Bun.file(driver.path).text()).split("\n")[driver.registration_line - 1];
    expect(registration).toContain(`.Step(\`${driver.expression}\`, w.${callback})`);
    const checks = driver.checks ?? [];
    const source = checks.find(pin => pin.path === "tests/bdd/extraction_world_test.go");
    expect(source).toBeDefined();
    const bytes = await Bun.file(source!.path).bytes();
    expect(source!.bodies.some(body => Buffer.from(bytes.subarray(body.start, body.end)).toString().startsWith(`func (w *extractionWorld) ${callback}(`))).toBe(true);
    for (const path of ["testdata/fixtures/extraction/inline-ignore.html", "testdata/fixtures/extraction/inline-ignore.expected.json"]) {
      expect(checks.some(pin => pin.path === path)).toBe(true);
    }
  }
});
test("codec capacity witness pins the compact callback and independent fixtures", async () => {
  const manifest: DriverManifest = await Bun.file("tests/assertion-execution.json").json();
  const entry = manifest.assertions.find(row => row.id === "A-SC025-007")!;
  const driver = entry.bdd.find(row => row.expression === "^encoded objects retain no unused backing buffer capacity$");
  expect(driver).toBeDefined();
  const bytes = await Bun.file(driver!.path).bytes();
  expect(driver!.bodies.some(body => Buffer.from(bytes.subarray(body.start, body.end)).toString().startsWith("func (w *world) compactEncoding("))).toBe(true);
  expect(driver!.checks?.filter(pin => pin.path.endsWith(".cbor.gz")).length).toBe(95);
  expect(entry.native.some(pin => pin.tests.includes("TestSC025EncodedBackingAllocation"))).toBe(true);
});
test("single-clause allocation witness pins the current ranking test", async () => {
  const manifest: DriverManifest = await Bun.file("tests/assertion-execution.json").json();
  const entry = manifest.assertions.find(row => row.id === "A-SC029-042")!;
  const driver = entry.native.find(row => row.tests.includes("TestFieldRankSingleClauseBorrowsScratchCost"));
  expect(driver?.path).toBe("search/ranking_storage_test.go");
  const bytes = await Bun.file(driver!.path).bytes();
  for (const name of ["measureRankingStorage", "checkRankingStorage", "TestFieldRankSingleClauseBorrowsScratchCost"]) {
    expect(driver!.bodies.some(body => Buffer.from(bytes.subarray(body.start, body.end)).toString().startsWith(`func ${name}(`))).toBe(true);
  }
});
test("fuzz witnesses require inherited JSON output regression coverage", async () => {
  const manifest: DriverManifest = await Bun.file("tests/assertion-execution.json").json();
  const entry = manifest.assertions.find(row => row.id === "A-SC029-060")!;
  expect(entry.native.some(driver => driver.path === "tests/querydriver/field_gates_test.go" && driver.tests.includes("TestFieldFuzzCommandsDisableInheritedJSON"))).toBe(true);
  expect(entry.native.some(driver => driver.tests.includes("TestFieldFuzzGateExecution"))).toBe(true);
});
test("field witnesses use current single-layout native tests", async () => {
  const manifest: DriverManifest = await Bun.file("tests/assertion-execution.json").json();
  const required: Record<string, string[]> = {
    "022": ["TestQueryRepeatedClauseLocations"],
    "023": ["TestQueryEligibility", "TestQueryPages", "TestSelectionFacets"],
    "024": ["TestQueryResultOwnership", "TestQueryCachedCancellationAndReplacement", "TestObjectFailureAtomicity"],
    "025": ["TestDataResolution", "TestQueryTitleOnlyAndProfile", "TestFieldReferenceValidationAndRetry"],
    "026": ["TestDataReferences", "TestDataExpiry", "TestFieldReferenceValidationAndRetry"],
    "027": ["TestDataFieldDisplays", "TestFieldDisplayReviewedVectors"],
    "028": ["TestQueryPages", "TestQueryResultOwnership"],
    "029": ["TestQueryPageMaterialisationCost"],
    "031": ["TestVerifyClosure", "TestVerifyChunkedClosure"],
    "032": ["TestVerifyCrossCollection", "TestVerifyChunkedClosure"],
    "033": ["TestVerifyAssetsAndEmptyGeneration", "TestComposeProfilesZeroAndAbsentFields", "TestVerifySparsePunctuationMetadata"],
    "034": ["TestObjectAdmission", "TestDataReferences", "TestDataFieldDisplays"],
    "036": ["TestNativeRecovery", "TestFieldPublicationDamagedRecovery"],
    "037": ["TestChunkedPublicationRetainedClosure"],
    "039": ["TestFieldPublicationRollbackReader", "TestPublicationRollbackRevokesVerifiedReceipt"],
    "043": ["TestFieldUpdateFixtures", "TestFieldUpdateReviewedMismatches"],
    "045": ["TestFieldUpdateFixtures", "TestFieldUpdateReviewedMismatches"],
  };
  for (const [suffix, names] of Object.entries(required)) {
    const entry = manifest.assertions.find(row => row.id === `A-SC029-${suffix}`)!;
    for (const name of names) expect(entry.native.some(driver => driver.tests.includes(name))).toBe(true);
    for (const driver of entry.native) expect(await Bun.file(driver.path).exists()).toBe(true);
  }
});
test("requires an observed registered step, not an assertion label", async () => {
  const f = await fixture();
  expect((await f.check())[id][0].kind).toBe("bdd");
  f.observations.bdd = f.observations.bdd.replace("the checked value is correct # steps_test.go:6", "an unrelated step # steps_test.go:8");
  await expect(f.check()).rejects.toThrow("unexecuted BDD step");
});
test("rejects missing steps despite passed aggregate counters", async () => {
  const f = await fixture(); f.observations.bdd = "1 scenarios (1 passed)\n1 steps (1 passed)\n";
  await expect(f.check()).rejects.toThrow("unexecuted BDD step");
});
test("rejects skipped and zero-match BDD selections", async () => {
  const f = await fixture();
  for (const counters of ["1 scenarios (1 passed)\n1 steps (1 skipped)", "0 scenarios (0 passed)\n0 steps (0 passed)"]) {
    f.observations.bdd = counters; await expect(f.check()).rejects.toThrow("incomplete observed BDD");
  }
});
test("rejects stale source and body digests", async () => {
  const f = await fixture(); const driver = f.manifest.assertions[0].bdd[0];
  driver.source_sha256 = "0".repeat(64); await expect(f.check()).rejects.toThrow("stale reviewed source");
  driver.source_sha256 = sha(source); driver.bodies[0].sha256 = "0".repeat(64);
  await expect(f.check()).rejects.toThrow("stale reviewed body");
});
test("validates separately pinned cross-file callback bodies", async () => {
  const f = await fixture(); const driver = f.manifest.assertions[0].bdd[0];
  driver.checks = [pin("tests/bdd/steps_test.go", source)];
  expect((await f.check())[id][0].kind).toBe("bdd");
  driver.checks[0].source_sha256 = "0".repeat(64);
  await expect(f.check()).rejects.toThrow("stale reviewed source");
});
test("rejects absent body pins and wrong registration lines", async () => {
  const f = await fixture(); const driver = f.manifest.assertions[0].bdd[0];
  driver.registration_line = 5; await expect(f.check()).rejects.toThrow("missing registered step");
  driver.registration_line = 6; driver.bodies = []; await expect(f.check()).rejects.toThrow("missing reviewed body");
});
test("requires named native pass events, not package or zero-match success", async () => {
  const f = await fixture(); f.useNative(); expect((await f.check())[id][0].kind).toBe("native");
  f.observations.check = JSON.stringify({ Action: "pass", Package: "gitea.local/rcarmo/tsuri/search" });
  await expect(f.check()).rejects.toThrow("unexecuted native test");
});
test("requires native run before pass and rejects skipped child checks", async () => {
  const f = await fixture(); f.useNative(); const valid = f.observations.check;
  f.observations.check = JSON.stringify({ Action: "pass", Package: "gitea.local/rcarmo/tsuri/search", Test: "TestNamed" });
  await expect(f.check()).rejects.toThrow("unexecuted native test");
  f.observations.check = valid + "\n" + JSON.stringify({ Action: "skip", Package: "gitea.local/rcarmo/tsuri/search", Test: "TestNamed/required" });
  await expect(f.check()).rejects.toThrow("unexecuted native test");
});
test("rejects skipped, failed and cached native tests", async () => {
  const f = await fixture(); f.useNative(); const valid = f.observations.check;
  for (const Action of ["skip", "fail"]) {
    f.observations.check = valid + "\n" + JSON.stringify({ Action, Package: "gitea.local/rcarmo/tsuri/search", Test: "TestNamed" });
    await expect(f.check()).rejects.toThrow("unexecuted native test");
  }
  f.observations.check = valid + "\n" + JSON.stringify({ Action: "output", Output: "ok  gitea.local/rcarmo/tsuri/search (cached)\n" });
  await expect(f.check()).rejects.toThrow("cached native execution");
});
test("rejects package failure after named passes, even in another package", async () => {
  const f = await fixture(); f.useNative(); const valid = f.observations.check;
  for (const Package of ["gitea.local/rcarmo/tsuri/search", "gitea.local/rcarmo/tsuri/other"]) {
    f.observations.check = valid + "\n" + JSON.stringify({ Action: "fail", Package });
    await expect(f.check()).rejects.toThrow("failed native package");
  }
});
test("rejects a skipped required package but permits empty unrelated packages", async () => {
  const f = await fixture(); f.useNative(); const valid = f.observations.check;
  f.observations.check = valid + "\n" + JSON.stringify({ Action: "skip", Package: "gitea.local/rcarmo/tsuri/other" });
  expect((await f.check())[id][0].kind).toBe("native");
  f.observations.check = valid + "\n" + JSON.stringify({ Action: "skip", Package: "gitea.local/rcarmo/tsuri/search" });
  await expect(f.check()).rejects.toThrow("unexecuted native test");
});
test("rejects wrong package and missing named test declaration", async () => {
  const f = await fixture(); f.useNative();
  f.manifest.assertions[0].native[0].tests = ["TestAbsent"];
  await expect(f.check()).rejects.toThrow("missing named test");
  f.manifest.assertions[0].native[0].package = "./other";
  await expect(f.check()).rejects.toThrow("invalid native binding");
});
test("requires all declared suites and active fuzzing beyond seeds", async () => {
  const f = await fixture(); f.manifest.assertions[0].suites = ["fuzz"];
  await expect(f.check()).rejects.toThrow("absent successful suite");
  f.observations.suites.fuzz = "PASS\nPASS\nexit_code=0\nstatus-after:\n";
  await expect(f.check()).rejects.toThrow("active fuzz witness missing");
  f.observations.suites.fuzz = "bash tools/run-harness.sh fuzz-format tests go test ./format -fuzz '^FuzzDecodeRecord$'\nfuzz: elapsed: 3s, execs: 12\nPASS\nok gitea.local/rcarmo/tsuri/format 3s\nbash tools/run-harness.sh fuzz-analysis tests go test ./analysis -fuzz '^FuzzAnalyseText$'\nfuzz: elapsed: 3s, execs: 34\nPASS\nok gitea.local/rcarmo/tsuri/analysis 3s\nexit_code=0\nstatus-after:\n";
  expect((await f.check())[id].length).toBe(2);
});
test("requires active fuzz observations for both named targets", async () => {
  const f = await fixture(); f.manifest.assertions[0].suites = ["fuzz"];
  f.observations.suites.fuzz = "bash tools/run-harness.sh fuzz-format tests go test ./format -fuzz '^FuzzDecodeRecord$'\nfuzz: elapsed: 3s, execs: 12\nfuzz: elapsed: 6s, execs: 34\nPASS\nok gitea.local/rcarmo/tsuri/format 6s\nbash tools/run-harness.sh fuzz-analysis tests go test ./analysis -fuzz '^FuzzAnalyseText$'\nPASS\nok gitea.local/rcarmo/tsuri/analysis 0s\nexit_code=0\nstatus-after:\n";
  await expect(f.check()).rejects.toThrow("active fuzz witness missing");
});
test("rejects undeclared suite names even with a success trailer", async () => {
  const f = await fixture(); f.manifest.assertions[0].suites = ["invented"];
  f.observations.suites.invented = "exit_code=0\nstatus-after:\n";
  await expect(f.check()).rejects.toThrow("unknown execution suite");
});
test("rejects incomplete, duplicate, extra and empty mappings", async () => {
  const f = await fixture(); const entry = f.manifest.assertions[0];
  f.manifest.assertions = []; await expect(f.check()).rejects.toThrow("incomplete execution manifest");
  f.manifest.assertions = [entry, entry]; await expect(f.check()).rejects.toThrow("unexpected or duplicate assertion");
  f.manifest.assertions = [{ ...entry, id: "A-SC001-002" }]; await expect(f.check()).rejects.toThrow("unexpected or duplicate assertion");
  f.manifest.assertions = [{ ...entry, bdd: [], native: [], suites: [] }]; await expect(f.check()).rejects.toThrow("empty execution requirement");
});
test("rejects unsafe and escaping source paths", async () => {
  const f = await fixture(); const driver = f.manifest.assertions[0].bdd[0];
  for (const path of ["../steps_test.go", "/steps_test.go", "tests/../steps_test.go"]) {
    driver.path = path; await expect(f.check()).rejects.toThrow("unsafe driver source");
  }
  const outside = await mkdtemp(join(scratch!, "outside-")); dirs.push(outside);
  await Bun.write(join(outside, "steps_test.go"), source); await symlink(outside, join(f.root, "escape"));
  driver.path = "escape/steps_test.go"; await expect(f.check()).rejects.toThrow("driver source escapes root");
});
