// Independent TSURI-005 encoder and SC-025 fixtures. No Go codec is used.
// bun tools/format-golden/gen.ts [testdata/fixtures/format]
import { createHash } from "node:crypto";
import { existsSync, mkdirSync, readFileSync, writeFileSync } from "node:fs";
import { join } from "node:path";

type Value = number | bigint | string | Uint8Array | Value[] | Raw;
class Raw { constructor(readonly bytes: number[]) {} }
function head(major: number, n: number | bigint): number[] {
  const value = BigInt(n), prefix = major << 5;
  if (value < 24n) return [prefix | Number(value)];
  for (const [width, ai] of [[1, 24], [2, 25], [4, 26], [8, 27]]) {
    if (value < 1n << BigInt(width * 8)) {
      const bytes = [prefix | ai];
      for (let i = width - 1; i >= 0; i--) bytes.push(Number((value >> BigInt(i * 8)) & 255n));
      return bytes;
    }
  }
  throw new Error("integer overflow in oracle");
}
function encode(v: Value): Uint8Array {
  if (v instanceof Raw) return Uint8Array.from(v.bytes);
  if (typeof v === "number" || typeof v === "bigint") return Uint8Array.from(head(0, v));
  if (typeof v === "string") { const b = new TextEncoder().encode(v); return concat(Uint8Array.from(head(3, b.length)), b); }
  if (v instanceof Uint8Array) return concat(Uint8Array.from(head(2, v.length)), v);
  return concat(Uint8Array.from(head(4, v.length)), ...v.map(encode));
}
function concat(...items: Uint8Array[]): Uint8Array { const result = new Uint8Array(items.reduce((n, b) => n + b.length, 0)); let offset = 0; for (const b of items) { result.set(b, offset); offset += b.length; } return result; }
const sha = (b: Uint8Array) => createHash("sha256").update(b).digest("hex");
const digest = (n: number) => new Uint8Array(32).fill(n);
const hex = (n: number) => Buffer.from(digest(n)).toString("hex");
const A = "tsuri-analysis-v1";
const desc = (kind: number, n: number): Value[] => [kind, digest(n), 100, 200];
const descJSON = (kind: number, n: number) => ({ kind, digest: hex(n), stored_size: 100, decoded_size: 200 });
const root = (role: number, entries: Value[] = []): Value[] => [role, entries.length ? 1 : 0, entries];
const entry = (lo: Value, hi: Value, kind: number, n: number, count: number, aggregates: number[] = []): Value[] => [lo, hi, desc(kind, n), count, aggregates];
const rootJSON = (role: number, entries: unknown[] = []) => ({ Role: role, Level: entries.length ? 1 : 0, Entries: entries });
const entryJSON = (lo: unknown, hi: unknown, kind: number, n: number, count: number, aggregates: number[] = []) => ({ Low: lo, High: hi, Child: descJSON(kind, n), Count: count, Aggregate: aggregates });
const postings: Value[] = [
  [3, 22, ["má", "mão", "mãos"], [[24, 0, 0, [21]], [24, 0, 1, [15]], [24, 0, 2, [17]]]],
  [4, 5, ["mãos"], [[168, 1, 0, [0, 2]]]],
];
const postingsJSON = [
  { DocDelta: 3, WordCount: 22, Surfaces: ["má", "mão", "mãos"], Runs: [0, 1, 2].map((Surface, i) => ({ Weight: 24, Flags: 0, Surface, Positions: [[21], [15], [17]][i] })) },
  { DocDelta: 4, WordCount: 5, Surfaces: ["mãos"], Runs: [{ Weight: 168, Flags: 1, Surface: 0, Positions: [0, 2] }] },
];
const term: Value[] = ["ma", "body", 2, [0, postings]];
const termLeaf: Value[] = [A, "pt", [term]];
const chunk: Value[] = [A, "pt", "body", "ma", postings];
const spans = [[0, 4], [5, 12], [13, 17], [18, 23]];
const fragment: Value[] = [7, "/fish/", "Fish 🐟", "Gone fishing 🐟 today", spans, [["catch", "h2", "Fishing", 1, 3]], [["image", "/fish.png"]], [["tag", ["fish", "water"]]]];
const statsRoot = root(5, [entry(3, 7, 7, 7, 2, [2, 27, 2, 2])]);
const valuesRoot = root(6, [entry(3, 7, 8, 8, 2)]);
const manifest: Value[] = ["fixture", 1, A, "tsuri-ranking-v1", [], [["pt", 2, [["body", 2, 27], ["title", 2, 2]], root(1), statsRoot, valuesRoot, root(3), [], [[3, digest(3), 100, 200], [7, digest(7), 100, 200]]]]];
const privateDoc: Value[] = [[ [3, "post/3", digest(9), "pt", "/pt/maos/", [["body", ["ma"]], ["title", []]], [["tag", ["fish"]]], [["date", 0, "-2.5"]], desc(10, 10)] ]];

type Context = { Private?: boolean; Analyser?: string; Profile?: string; Field?: string; Key?: string; Value?: string };
type Fixture = { name: string; kind: number; raw: Uint8Array; stored: Uint8Array; record?: unknown; code?: string; context?: Context; override?: Record<string, unknown> };
const cases: Fixture[] = [];
function add(name: string, kind: number, payload: Value, record?: unknown, code?: string, context?: Context): Fixture {
  return envelope(name, kind, ["tsuri", 2, 0, kind, payload], record, code, context);
}
function envelope(name: string, kind: number, value: Value, record?: unknown, code?: string, context?: Context): Fixture {
  const raw = encode(value), f = { name, kind, raw, stored: new Uint8Array(Bun.gzipSync(raw, { level: 9 })), record, code, context };
  cases.push(f); return f;
}
function altered(name: string, source: Fixture, code: string, overrides: Partial<Fixture>): Fixture { const f = { ...source, name, record: undefined, code, ...overrides }; cases.push(f); return f; }

const goodFragment = add("fragment", 10, fragment, { DocID: 7, URL: "/fish/", Title: "Fish 🐟", Text: "Gone fishing 🐟 today", Spans: spans.map(([Start, End]) => ({ Start, End })), Anchors: [{ ID: "catch", Element: "h2", Text: "Fishing", Start: 1, End: 3 }], Meta: [{ Key: "image", Value: "/fish.png" }], Filters: [{ Field: "tag", Values: ["fish", "water"] }] });
add("manifest", 1, manifest, { Lineage: "fixture", Revision: 1, Analyser: A, Ranking: "tsuri-ranking-v1", Assets: [], Profiles: [{ Name: "pt", Documents: 2, Fields: [{ Name: "body", Documents: 2, TotalWords: 27 }, { Name: "title", Documents: 2, TotalWords: 2 }], Terms: rootJSON(1), Stats: rootJSON(5, [entryJSON(3, 7, 7, 7, 2, [2, 27, 2, 2])]), Values: rootJSON(6, [entryJSON(3, 7, 8, 8, 2)]), Filters: rootJSON(3), Sorts: [], Pages: [{ ID: 3, Digest: hex(3), StoredSize: 100, DecodedSize: 200 }, { ID: 7, Digest: hex(7), StoredSize: 100, DecodedSize: 200 }] }] });
add("node", 2, [1, 1, [entry("ma", "ma", 3, 3, 1)]], { Role: 1, Level: 1, Entries: [entryJSON("ma", "ma", 3, 3, 1)] });
const goodTerm = add("term-leaf", 3, termLeaf, { Analyser: A, Profile: "pt", Terms: [{ Key: "ma", Field: "body", DF: 2, Body: { Chunked: false, Postings: postingsJSON } }] });
add("posting-chunk", 4, chunk, { Analyser: A, Profile: "pt", Field: "body", Key: "ma", Postings: postingsJSON });
add("filter-leaf", 5, ["pt", [["tag", "fish", 2, [0, [3, 4]]]]], { Profile: "pt", Memberships: [{ Field: "tag", Value: "fish", Count: 2, Body: { Chunked: false, Docs: [3, 4] } }] });
add("member-chunk", 6, ["pt", "tag", "fish", [3, 4]], { Profile: "pt", Field: "tag", Value: "fish", Docs: [3, 4] });
add("stats-leaf", 7, ["pt", [[3, [[0, 22], [1, 2]]], [4, [[0, 5], [1, 0]]]]], { Profile: "pt", Rows: [{ DocDelta: 3, Fields: [{ Field: 0, Words: 22 }, { Field: 1, Words: 2 }] }, { DocDelta: 4, Fields: [{ Field: 0, Words: 5 }, { Field: 1, Words: 0 }] }] });
add("values-leaf", 8, ["pt", [[3, "/pt/maos/", desc(10, 3)], [4, "/fish/", desc(10, 7)]]], { Profile: "pt", Rows: [{ DocDelta: 3, URL: "/pt/maos/", Fragment: descJSON(10, 3) }, { DocDelta: 4, URL: "/fish/", Fragment: descJSON(10, 7) }] });
add("sort-leaf", 9, ["pt", "date", 0, [[3, "-2.5"], [4, "3"]]], { Profile: "pt", Field: "date", Type: 0, Rows: [{ DocDelta: 3, Value: "-2.5" }, { DocDelta: 4, Value: "3" }] });
const doc = add("doc-leaf", 64, privateDoc, { Docs: [{ DocID: 3, SourceKey: "post/3", Fingerprint: hex(9), Profile: "pt", URL: "/pt/maos/", FieldKeys: [{ Field: "body", Keys: ["ma"] }, { Field: "title", Keys: [] }], Filters: [{ Field: "tag", Values: ["fish"] }], Sorts: [{ Field: "date", Type: 0, Value: "-2.5" }], Fragment: descJSON(10, 10) }] }, undefined, { Private: true });
add("key-leaf", 65, [[["post/3", 3], ["post/7", 7]]], { Rows: [{ SourceKey: "post/3", DocID: 3 }, { SourceKey: "post/7", DocID: 7 }] }, undefined, { Private: true });
add("interval-leaf", 66, [[[digest(1), [[1, 3], [5, 0]]]]], { Rows: [{ Digest: hex(1), Intervals: [{ Added: 1, Released: 3 }, { Added: 5, Released: 0 }] }] }, undefined, { Private: true });
add("term-chunked", 3, [A, "pt", [["ma", "body", 2, [1, root(2, [entry(3, 7, 4, 4, 2)])]]]], { Terms: [{ Body: { Chunked: true, Root: rootJSON(2, [entryJSON(3, 7, 4, 4, 2)]) } }] });
add("filter-chunked", 5, ["pt", [["tag", "fish", 2, [1, root(4, [entry(3, 7, 6, 6, 2)])]]]], { Memberships: [{ Body: { Chunked: true, Root: rootJSON(4, [entryJSON(3, 7, 6, 6, 2)]) } }] });
add("fragment-empty", 10, [0, "/empty/", "", "", [], [], [], []], { DocID: 0, Title: "", Text: "", Spans: [], Anchors: [], Meta: [], Filters: [] });
add("manifest-empty", 1, ["empty", 0, A, "tsuri-ranking-v1", [], []], { Lineage: "empty", Revision: 0, Profiles: [] });
add("flags", 3, [A, "en", [["fish", "title", 1, [0, [[1, 2, ["fish"], [[0, 4, 0, [0]], [24, 26, 0, [1]]]]]]]]], { Terms: [{ Body: { Postings: [{ Runs: [{ Weight: 0, Flags: 4, Surface: 0, Positions: [0] }, { Weight: 24, Flags: 26, Surface: 0, Positions: [1] }] }] } }] });

const replace = (v: Value[], i: number, value: Value): Value[] => { const out = v.slice(); out[i] = value; return out; };
for (const major of [0, 1, 3, 255, 4294967296]) envelope(`major-${major}`, 10, ["tsuri", major, 0, 10, new Raw([0xf6])], undefined, "unsupported_major");
envelope("minor", 10, ["tsuri", 2, 1, 10, fragment], undefined, "invalid");
envelope("magic", 10, ["wrong", 2, 0, 10, fragment], undefined, "malformed");
const deepPayload = new Raw([...Array(12).fill(0x81), 0]);
envelope("major-before-deep-payload", 10, ["tsuri", 9, 0, 10, deepPayload], undefined, "unsupported_major");
envelope("kind-before-deep-payload", 10, ["tsuri", 2, 0, 3, deepPayload], undefined, "kind_mismatch");
envelope("magic-before-deep-payload", 10, ["wrong", 2, 0, 10, deepPayload], undefined, "malformed");
envelope("kind-before-payload", 10, ["tsuri", 2, 0, 3, new Raw([0xf6])], undefined, "kind_mismatch");
altered("unknown-descriptor-before-length", goodFragment, "descriptor", { override: { kind: 99, stored_size: 1 } });
altered("size-before-digest", goodFragment, "size_limit", { override: { stored_size: 1, digest: "0".repeat(64) } });
altered("digest-before-gzip", goodFragment, "digest_mismatch", { stored: new Uint8Array(goodFragment.stored.length), override: { digest: sha(goodFragment.stored) } });
altered("bad-digest-text", goodFragment, "descriptor", { override: { digest: "A".repeat(64) } });
altered("private-public", doc, "descriptor", { context: { Private: false } });
altered("decoded-limit", goodFragment, "size_limit", { override: { decoded_size: 16 * 1024 * 1024 + 1 } });
altered("stored-limit", goodFragment, "size_limit", { override: { stored_size: 8 * 1024 * 1024 + 1 } });
altered("gzip-truncated", goodFragment, "truncated", { stored: goodFragment.stored.slice(0, -4) });
altered("decoded-short", goodFragment, "truncated", { override: { decoded_size: goodFragment.raw.length + 1 } });
altered("decoded-long", goodFragment, "size_limit", { override: { decoded_size: goodFragment.raw.length - 1 } });
altered("gzip-trailing", goodFragment, "malformed", { stored: concat(goodFragment.stored, new Uint8Array([0])) });
altered("gzip-two-members", goodFragment, "malformed", { stored: concat(goodFragment.stored, goodFragment.stored) });
const crc = goodFragment.stored.slice(); crc[crc.length - 8] ^= 1; altered("gzip-crc", goodFragment, "truncated", { stored: crc });
for (const [name, bytes] of [["null", [0xf6]], ["map", [0xa0]], ["negative", [0x20]], ["float", [0xf9, 0, 0]], ["indefinite", [0x9f, 0xff]], ["tag", [0xc0, 0x80]], ["bool", [0xf4]]] as const) add(`forbidden-${name}`, 10, new Raw([...bytes]), undefined, "malformed");
add("invalid-utf8", 10, replace(fragment, 2, new Raw([0x61, 0xff])), undefined, "malformed");
add("array-limit", 10, new Raw([0x9a, 0, 0x10, 0, 1]), undefined, "size_limit");
let nested: Value = 0; for (let i = 0; i < 11; i++) nested = [nested]; add("nesting-limit", 10, nested, undefined, "size_limit");
add("payload-shape", 10, [7], undefined, "malformed");
const trailing = concat(goodFragment.raw, new Uint8Array([0])); altered("cbor-trailing", goodFragment, "malformed", { raw: trailing, stored: new Uint8Array(Bun.gzipSync(trailing)) });
add("non-minimal", 10, replace(fragment, 0, new Raw([0x18, 7])), undefined, "non_canonical");
add("non-minimal-before-validation", 10, replace(replace(fragment, 0, new Raw([0x18, 7])), 1, "//invalid"), undefined, "non_canonical");
add("integer-overflow", 10, replace(fragment, 0, 4294967296), undefined, "overflow");
for (const size of [0, 31, 33]) add(`digest-length-${size}`, 8, ["pt", [[3, "/fish/", [10, new Uint8Array(size), 100, 200]]]], undefined, "malformed");
add("analyser", 3, replace(termLeaf, 0, "wrong"), undefined, "incompatible_analyser");
for (const [name, context] of [["profile", { Profile: "en" }]] as const) altered(`context-${name}`, goodTerm, "incompatible_analyser", { context });
add("context-surface", 4, [A, "pt", "body", "ma", [[3, 2, ["mão"], [[24, 0, 1, [0]]]]]], undefined, "invalid");
add("context-key", 4, chunk, undefined, "invalid", { Key: "other" });
add("context-value", 6, ["pt", "tag", "fish", [3, 4]], undefined, "invalid", { Value: "water" });
add("empty-leaf", 3, [A, "pt", []], undefined, "invalid");
add("unordered-terms", 3, [A, "pt", [replace(term, 0, "z"), term]], undefined, "order");
add("unordered-term-fields", 3, [A, "pt", [replace(term, 1, "title"), term]], undefined, "order");
add("duplicate-terms", 3, [A, "pt", [term, term]], undefined, "duplicate");
add("duplicate-surfaces", 4, [A, "pt", "body", "ma", [[3, 2, ["mão", "mão"], [[24, 0, 0, [0]]]]]], undefined, "duplicate");
add("unordered-surfaces", 4, [A, "pt", "body", "ma", [[3, 2, ["mão", "má"], [[24, 0, 0, [0]]]]]], undefined, "order");
add("unused-surface", 4, [A, "pt", "body", "ma", [[3, 2, ["má", "mão"], [[24, 0, 0, [0]]]]]], undefined, "invalid");
add("empty-surfaces", 4, [A, "pt", "body", "ma", [[3, 2, [], [[24, 0, 0, [0]]]]]], undefined, "invalid");
add("invalid-flags", 4, [A, "pt", "body", "ma", [[3, 2, ["mão"], [[24, 32, 0, [0]]]]]], undefined, "invalid");
add("position-range", 4, [A, "pt", "body", "ma", [[3, 2, ["mão"], [[24, 0, 0, [2]]]]]], undefined, "invalid_span");
add("duplicate-position", 4, [A, "pt", "body", "ma", [[3, 2, ["mão"], [[24, 0, 0, [0, 0]]]]]], undefined, "duplicate");
add("doc-id-overflow", 6, ["pt", "tag", "fish", [4294967295, 1]], undefined, "overflow");
add("duplicate-doc-id", 6, ["pt", "tag", "fish", [3, 0]], undefined, "duplicate");
add("df-mismatch", 3, [A, "pt", [replace(term, 2, 9)]], undefined, "invalid");
add("count-mismatch", 5, ["pt", [["tag", "fish", 9, [0, [3, 4]]]]], undefined, "invalid");
for (const [i, url] of ["//evil/path", "https://name:secret@example.com/", "ftp://example.com/", "/bad\\path", "/bad path"].entries()) add(`invalid-url-${i}`, 10, replace(fragment, 1, url), undefined, "invalid");
add("invalid-span", 10, replace(fragment, 4, [[0, 4], [5, 12], [14, 17]]), undefined, "invalid_span");
add("duplicate-meta", 10, replace(fragment, 6, [["x", "a"], ["x", "b"]]), undefined, "duplicate");
add("empty-filter", 10, replace(fragment, 7, [["tag", []]]), undefined, "invalid");
add("sort-number", 9, ["pt", "date", 0, [[3, "3.0"]]], undefined, "invalid");
add("node-overlap", 2, [1, 1, [entry("a", "m", 3, 1, 1), entry("k", "z", 3, 2, 1)]], undefined, "order");
add("node-level", 2, [1, 8, [entry("a", "z", 2, 1, 1)]], undefined, "invalid");
add("node-child-kind", 2, [1, 1, [entry("a", "z", 6, 1, 1)]], undefined, "invalid");
add("node-private-child", 2, [1, 1, [entry("a", "z", 64, 1, 1)]], undefined, "descriptor");
add("node-private", 2, [64, 1, [entry(3, 3, 64, 1, 1)]], undefined, "descriptor");
add("interval-overlap", 66, [[[digest(1), [[1, 5], [3, 0]]]]], undefined, "order", { Private: true });

const directory = process.argv[2] ?? "testdata/fixtures/format";
const indexPath = join(directory, "cases.json");
if (existsSync(indexPath) && JSON.parse(readFileSync(indexPath, "utf8")).format !== "tsuri-format-2") throw new Error("Destination contains another fixture suite");
mkdirSync(directory, { recursive: true });
const seen = new Set<string>();
const index = cases.map((f) => {
  if (seen.has(f.name)) throw new Error(`duplicate fixture ${f.name}`); seen.add(f.name);
  const file = `${f.name}.cbor.gz`; writeFileSync(join(directory, file), f.stored);
  return { name: f.name, file, descriptor: { kind: f.kind, digest: sha(f.stored), stored_size: f.stored.length, decoded_size: f.raw.length, ...f.override }, ...(f.context ? { context: f.context } : {}), ...(f.record ? { record: f.record, cbor_sha256: sha(f.raw) } : {}), ...(f.code ? { code: f.code } : {}) };
});
writeFileSync(indexPath, JSON.stringify({ format: "tsuri-format-2", cases: index }, null, 2) + "\n");
console.log(`${index.length} independent fixtures written to ${directory}`);
