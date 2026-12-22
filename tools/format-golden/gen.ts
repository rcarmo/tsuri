// Independent TSURI-005 Major 3 encoder and SC-025 fixtures. No Go codec is used.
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
function concat(...items: Uint8Array[]): Uint8Array {
  const result = new Uint8Array(items.reduce((n, b) => n + b.length, 0));
  let offset = 0;
  for (const b of items) { result.set(b, offset); offset += b.length; }
  return result;
}
const sha = (b: Uint8Array) => createHash("sha256").update(b).digest("hex");
const digest = (n: number) => new Uint8Array(32).fill(n);
const hex = (n: number) => Buffer.from(digest(n)).toString("hex");
const A = "tsuri-analysis-v1";
const R = "tsuri-ranking-v1";

// Major 3 Kinds:
// 1 Manifest, 2 ProfileIndex, 3 Node, 4 TermLeaf, 5 PostingChunk,
// 6 FilterLeaf, 7 MemberChunk, 8 SortLeaf, 9 Fragment.
// Major 3 Roles:
// 1 Terms, 2 Postings, 3 Filters, 4 Members, 5 Sorts.

const desc = (kind: number, n: number): Value[] => [kind, digest(n), 100, 200];
const descJSON = (kind: number, n: number) => ({ kind, digest: hex(n), stored_size: 100, decoded_size: 200 });
const root = (role: number, entries: Value[] = []): Value[] => [role, entries.length ? 1 : 0, entries];
const entry = (lo: Value, hi: Value, kind: number, n: number, count: number): Value[] => [lo, hi, desc(kind, n), count];
const rootJSON = (role: number, entries: unknown[] = []) => ({ Role: role, Level: entries.length ? 1 : 0, Entries: entries });
const entryJSON = (lo: unknown, hi: unknown, kind: number, n: number, count: number) => ({ Low: lo, High: hi, Child: descJSON(kind, n), Count: count });

// Surface 0 == Key ("ma"); 1..3 == ["má", "mão", "mãos"]
const surfaces = ["má", "mão", "mãos"];
const postings: Value[] = [
  [3, [[24, 0, 1, [21]], [24, 0, 2, [15]], [24, 0, 3, [17]]]],
  [4, [[168, 1, 3, [0, 2]]]],
];
const postingsJSON = [
  { DocDelta: 3, Runs: [1, 2, 3].map((Surface, i) => ({ Weight: 24, Flags: 0, Surface, Positions: [[21], [15], [17]][i] })) },
  { DocDelta: 4, Runs: [{ Weight: 168, Flags: 1, Surface: 3, Positions: [0, 2] }] },
];

// TermRow wire: [PrefixShared, KeySuffix, Field(0=body), DF, Surfaces, PostingBody]
const termRow1: Value[] = [0, "ma", 0, 2, surfaces, [0, postings]];
const termRow2: Value[] = [2, "r", 0, 1, [], [0, [[3, [[24, 0, 0, [5]]]]]]];
const termLeaf: Value[] = [A, "pt", [termRow1, termRow2]];
const chunk: Value[] = [A, "pt", 0, "ma", surfaces, postings];

// SpanList wire: [SpanGaps, SpanLens] for [(0,4), (5,12), (13,17), (18,23)] -> gaps=[0,1,1,1], lens=[4,7,4,5]
const spanWire: Value[] = [[0, 1, 1, 1], [4, 7, 4, 5]];
const spansJSON = [{ Start: 0, End: 4 }, { Start: 5, End: 12 }, { Start: 13, End: 17 }, { Start: 18, End: 23 }];
const fragment: Value[] = [7, "/fish/", "Fish 🐟", "Gone fishing 🐟 today", spanWire, [["catch", "h2", "Fishing", 1, 3]], [["image", "/fish.png"]], [["tag", ["fish", "water"]]]];

const pageLeaf: Value[] = ["pt", [[3, digest(3), 100, 200], [4, digest(7), 100, 200]]];
const profileIndex: Value[] = [
  A, R, "pt", 2,
  [["body", 2, 27], ["title", 2, 2]],
  root(1, [entry("ma\x00\x01", "mar\x00\x01", 4, 4, 2)]),
  root(3),
  root(6, [entry(3, 7, 10, 10, 2)]),
  [],
  [3, 4],
  [1, 0],
  [22, 2, 5, 0],
];
const manifest: Value[] = ["fixture", 1, A, R, [], [["pt", 2, [2, digest(2), 100, 200]]]];

type Context = { Private?: boolean; Analyser?: string; Profile?: string; Field?: string; Key?: string; Value?: string };
type Fixture = { name: string; kind: number; raw: Uint8Array; stored: Uint8Array; record?: unknown; code?: string; context?: Context; override?: Record<string, unknown> };
const cases: Fixture[] = [];
function add(name: string, kind: number, payload: Value, record?: unknown, code?: string, context?: Context): Fixture {
  return envelope(name, kind, ["tsuri", 3, 0, kind, payload], record, code, context);
}
function envelope(name: string, kind: number, value: Value, record?: unknown, code?: string, context?: Context): Fixture {
  const raw = encode(value), f = { name, kind, raw, stored: new Uint8Array(Bun.gzipSync(raw, { level: 6 })), record, code, context };
  cases.push(f); return f;
}
function altered(name: string, source: Fixture, code: string, overrides: Partial<Fixture>): Fixture {
  const f = { ...source, name, record: undefined, code, ...overrides };
  cases.push(f); return f;
}

const goodFragment = add("fragment", 9, fragment, {
  DocID: 7, URL: "/fish/", Title: "Fish 🐟", Text: "Gone fishing 🐟 today",
  Spans: spansJSON,
  Anchors: [{ ID: "catch", Element: "h2", Text: "Fishing", Start: 1, End: 3 }],
  Meta: [{ Key: "image", Value: "/fish.png" }],
  Filters: [{ Field: "tag", Values: ["fish", "water"] }],
});
add("manifest", 1, manifest, {
  Lineage: "fixture", Revision: 1, Analyser: A, Ranking: R, Assets: [],
  Profiles: [{ Name: "pt", Documents: 2, Index: descJSON(2, 2) }],
});
add("profile-index", 2, profileIndex, {
  Analyser: A, Ranking: R, Name: "pt", Documents: 2,
  Fields: [{ Name: "body", Documents: 2, TotalWords: 27 }, { Name: "title", Documents: 2, TotalWords: 2 }],
  Terms: rootJSON(1, [entryJSON("ma\x00\x01", "mar\x00\x01", 4, 4, 2)]),
  Filters: rootJSON(3),
  Pages: rootJSON(6, [entryJSON(3, 7, 10, 10, 2)]),
  Sorts: [],
  DocDeltas: [3, 4],
  URLRanks: [1, 0],
  FieldWords: [22, 2, 5, 0],
});
add("page-leaf", 10, pageLeaf, {
  Profile: "pt",
  Pages: [
    { DocDelta: 3, Digest: hex(3), StoredSize: 100, DecodedSize: 200 },
    { DocDelta: 4, Digest: hex(7), StoredSize: 100, DecodedSize: 200 },
  ],
});
add("node", 3, [1, 1, [entry("ma\x00\x01", "ma\x00\x01", 4, 4, 1)]], {
  Role: 1, Level: 1, Entries: [entryJSON("ma\x00\x01", "ma\x00\x01", 4, 4, 1)],
});
const goodTerm = add("term-leaf", 4, termLeaf, {
  Analyser: A, Profile: "pt",
  Terms: [
    { Key: "ma", Field: 0, DF: 2, Surfaces: surfaces, Body: { Chunked: false, Postings: postingsJSON } },
    { Key: "mar", Field: 0, DF: 1, Surfaces: [], Body: { Chunked: false, Postings: [{ DocDelta: 3, Runs: [{ Weight: 24, Flags: 0, Surface: 0, Positions: [5] }] }] } },
  ],
});
add("posting-chunk", 5, chunk, { Analyser: A, Profile: "pt", Field: 0, Key: "ma", Surfaces: surfaces, Postings: postingsJSON });
add("filter-leaf", 6, ["pt", [["tag", "fish", 2, [0, [3, 4]]]]], {
  Profile: "pt", Memberships: [{ Field: "tag", Value: "fish", Count: 2, Body: { Chunked: false, Docs: [3, 4] } }],
});
add("member-chunk", 7, ["pt", "tag", "fish", [3, 4]], { Profile: "pt", Field: "tag", Value: "fish", Docs: [3, 4] });
add("sort-leaf", 8, ["pt", "date", 0, [[3, "-2.5"], [4, "3"]]], {
  Profile: "pt", Field: "date", Type: 0, Rows: [{ DocDelta: 3, Value: "-2.5" }, { DocDelta: 4, Value: "3" }],
});
add("term-chunked", 4, [A, "pt", [[0, "ma", 0, 2, [], [1, root(2, [entry(3, 7, 5, 5, 2)]), [3, 4], [72, 336], [0, 0]]]]], {
  Terms: [{ Body: { Chunked: true, Root: rootJSON(2, [entryJSON(3, 7, 5, 5, 2)]), SummaryDocs: [3, 4], SummaryPrimary: [72, 336], SummaryVariant: [0, 0] } }],
});
add("filter-chunked", 6, ["pt", [["tag", "fish", 2, [1, root(4, [entry(3, 7, 7, 7, 2)])]]]], {
  Memberships: [{ Body: { Chunked: true, Root: rootJSON(4, [entryJSON(3, 7, 7, 7, 2)]) } }],
});
add("fragment-empty", 9, [0, "/empty/", "", "", [[], []], [], [], []], { DocID: 0, Title: "", Text: "", Spans: [], Anchors: [], Meta: [], Filters: [] });
add("manifest-empty", 1, ["empty", 0, A, R, [], []], { Lineage: "empty", Revision: 0, Profiles: [] });
add("flags", 4, [A, "en", [[0, "fish", 1, 1, [], [0, [[1, [[0, 4, 0, [0]], [24, 26, 0, [1]]]]]]]]], {
  Terms: [{ Body: { Postings: [{ Runs: [{ Weight: 0, Flags: 4, Surface: 0, Positions: [0] }, { Weight: 24, Flags: 26, Surface: 0, Positions: [1] }] }] } }],
});

const replace = (v: Value[], i: number, value: Value): Value[] => { const out = v.slice(); out[i] = value; return out; };
for (const major of [0, 1, 2, 255, 4294967296]) envelope(`major-${major}`, 9, ["tsuri", major, 0, 9, new Raw([0xf6])], undefined, "unsupported_major");
envelope("minor", 9, ["tsuri", 3, 1, 9, fragment], undefined, "invalid");
envelope("magic", 9, ["wrong", 3, 0, 9, fragment], undefined, "malformed");
const deepPayload = new Raw([...Array(12).fill(0x81), 0]);
envelope("major-before-deep-payload", 9, ["tsuri", 9, 0, 9, deepPayload], undefined, "unsupported_major");
envelope("kind-before-deep-payload", 9, ["tsuri", 3, 0, 4, deepPayload], undefined, "kind_mismatch");
envelope("magic-before-deep-payload", 9, ["wrong", 3, 0, 9, deepPayload], undefined, "malformed");
envelope("kind-before-payload", 9, ["tsuri", 3, 0, 4, new Raw([0xf6])], undefined, "kind_mismatch");
altered("unknown-descriptor-before-length", goodFragment, "descriptor", { override: { kind: 99, stored_size: 1 } });
altered("size-before-digest", goodFragment, "size_limit", { override: { stored_size: 1, digest: "0".repeat(64) } });
altered("digest-before-gzip", goodFragment, "digest_mismatch", { stored: new Uint8Array(goodFragment.stored.length), override: { digest: sha(goodFragment.stored) } });
altered("bad-digest-text", goodFragment, "descriptor", { override: { digest: "A".repeat(64) } });
altered("decoded-limit", goodFragment, "size_limit", { override: { decoded_size: 16 * 1024 * 1024 + 1 } });
altered("stored-limit", goodFragment, "size_limit", { override: { stored_size: 8 * 1024 * 1024 + 1 } });
altered("gzip-truncated", goodFragment, "truncated", { stored: goodFragment.stored.slice(0, -4) });
altered("decoded-short", goodFragment, "truncated", { override: { decoded_size: goodFragment.raw.length + 1 } });
altered("decoded-long", goodFragment, "size_limit", { override: { decoded_size: goodFragment.raw.length - 1 } });
altered("gzip-trailing", goodFragment, "malformed", { stored: concat(goodFragment.stored, new Uint8Array([0])) });
altered("gzip-two-members", goodFragment, "malformed", { stored: concat(goodFragment.stored, goodFragment.stored) });
const crc = goodFragment.stored.slice(); crc[crc.length - 8] ^= 1; altered("gzip-crc", goodFragment, "truncated", { stored: crc });
for (const [name, bytes] of [["null", [0xf6]], ["map", [0xa0]], ["negative", [0x20]], ["float", [0xf9, 0, 0]], ["indefinite", [0x9f, 0xff]], ["tag", [0xc0, 0x80]], ["bool", [0xf4]]] as const) add(`forbidden-${name}`, 9, new Raw([...bytes]), undefined, "malformed");
add("invalid-utf8", 9, replace(fragment, 2, new Raw([0x61, 0xff])), undefined, "malformed");
add("array-limit", 9, new Raw([0x9a, 0, 0x10, 0, 1]), undefined, "size_limit");
let nested: Value = 0; for (let i = 0; i < 11; i++) nested = [nested]; add("nesting-limit", 9, nested, undefined, "size_limit");
add("payload-shape", 9, [7], undefined, "malformed");
const trailing = concat(goodFragment.raw, new Uint8Array([0])); altered("cbor-trailing", goodFragment, "malformed", { raw: trailing, stored: new Uint8Array(Bun.gzipSync(trailing)) });
add("non-minimal", 9, replace(fragment, 0, new Raw([0x18, 7])), undefined, "non_canonical");
add("non-minimal-before-validation", 9, replace(replace(fragment, 0, new Raw([0x18, 7])), 1, "//invalid"), undefined, "non_canonical");
add("integer-overflow", 9, replace(fragment, 0, 4294967296), undefined, "overflow");
for (const size of [0, 31, 33]) add(`digest-length-${size}`, 10, ["pt", [[3, new Uint8Array(size), 100, 200]]], undefined, "malformed");
add("analyser", 4, replace(termLeaf, 0, "wrong"), undefined, "incompatible_analyser");
altered("context-profile", goodTerm, "incompatible_analyser", { context: { Profile: "en" } });
add("context-surface", 5, [A, "pt", 0, "ma", ["mão"], [[3, [[24, 0, 2, [0]]]]]], undefined, "invalid");
add("context-key", 5, chunk, undefined, "invalid", { Key: "other" });
add("context-value", 7, ["pt", "tag", "fish", [3, 4]], undefined, "invalid", { Value: "water" });
add("empty-leaf", 4, [A, "pt", []], undefined, "invalid");
add("bad-term-prefix", 4, [A, "pt", [[1, "ma", 0, 1, [], [0, [[3, [[24, 0, 0, [0]]]]]]]]], undefined, "invalid");
add("unordered-terms", 4, [A, "pt", [[0, "z", 0, 1, [], [0, [[3, [[24, 0, 0, [0]]]]]]], [0, "a", 0, 1, [], [0, [[3, [[24, 0, 0, [0]]]]]]]]], undefined, "order");
add("unordered-term-fields", 4, [A, "pt", [[0, "ma", 1, 1, [], [0, [[3, [[24, 0, 0, [0]]]]]]], [2, "", 0, 1, [], [0, [[3, [[24, 0, 0, [0]]]]]]]]], undefined, "order");
add("duplicate-terms", 4, [A, "pt", [[0, "ma", 0, 1, [], [0, [[3, [[24, 0, 0, [0]]]]]]], [2, "", 0, 1, [], [0, [[3, [[24, 0, 0, [0]]]]]]]]], undefined, "duplicate");
add("duplicate-surfaces", 5, [A, "pt", 0, "ma", ["mão", "mão"], [[3, [[24, 0, 1, [0]]]]]], undefined, "duplicate");
add("key-in-surfaces", 5, [A, "pt", 0, "ma", ["ma"], [[3, [[24, 0, 1, [0]]]]]], undefined, "duplicate");
add("unordered-surfaces", 5, [A, "pt", 0, "ma", ["mão", "má"], [[3, [[24, 0, 1, [0]]]]]], undefined, "order");
add("unused-surface", 4, [A, "pt", [[0, "ma", 0, 1, ["má", "mão"], [0, [[3, [[24, 0, 1, [0]]]]]]]]], undefined, "invalid");
add("invalid-flags", 5, [A, "pt", 0, "ma", [], [[3, [[24, 32, 0, [0]]]]]], undefined, "invalid");
add("duplicate-position", 5, [A, "pt", 0, "ma", [], [[3, [[24, 0, 0, [0, 0]]]]]], undefined, "duplicate");
add("doc-id-overflow", 7, ["pt", "tag", "fish", [4294967295, 1]], undefined, "overflow");
add("duplicate-doc-id", 7, ["pt", "tag", "fish", [3, 0]], undefined, "duplicate");
add("df-mismatch", 4, [A, "pt", [[0, "ma", 0, 9, [], [0, [[3, [[24, 0, 0, [0]]]]]]]]], undefined, "invalid");
add("count-mismatch", 6, ["pt", [["tag", "fish", 9, [0, [3, 4]]]]], undefined, "invalid");
for (const [i, url] of ["//evil/path", "https://name:secret@example.com/", "ftp://example.com/", "/bad\\path", "/bad path"].entries()) add(`invalid-url-${i}`, 9, replace(fragment, 1, url), undefined, "invalid");
add("invalid-span", 9, replace(fragment, 4, [[0, 1, 2], [4, 7, 3]]), undefined, "invalid_span");
add("span-count-mismatch", 9, replace(fragment, 4, [[0, 1], [4]]), undefined, "invalid_span");
add("span-zero-len", 9, replace(fragment, 4, [[0], [0]]), undefined, "invalid_span");
add("duplicate-meta", 9, replace(fragment, 6, [["x", "a"], [["x", "b"]][0]]), undefined, "duplicate");
add("empty-filter", 9, replace(fragment, 7, [["tag", []]]), undefined, "invalid");
add("sort-number", 8, ["pt", "date", 0, [[3, "3.0"]]], undefined, "invalid");
add("node-overlap", 3, [1, 1, [entry("a\x00\x01", "m\x00\x01", 4, 1, 1), entry("k\x00\x01", "z\x00\x01", 4, 2, 1)]], undefined, "order");
add("node-level", 3, [1, 8, [entry("a\x00\x01", "z\x00\x01", 3, 1, 1)]], undefined, "invalid");
add("node-child-kind", 3, [1, 1, [entry("a\x00\x01", "z\x00\x01", 7, 1, 1)]], undefined, "invalid");
add("profile-rank-dup", 2, replace(profileIndex, 10, [0, 0]), undefined, "invalid");
add("profile-words-mismatch", 2, replace(profileIndex, 11, [20, 2, 5, 0]), undefined, "invalid");

const directory = process.argv[2] ?? "testdata/fixtures/format";
mkdirSync(directory, { recursive: true });
const seen = new Set<string>();
const index = cases.map((f) => {
  if (seen.has(f.name)) throw new Error(`duplicate fixture ${f.name}`); seen.add(f.name);
  const file = `${f.name}.cbor.gz`; writeFileSync(join(directory, file), f.stored);
  return { name: f.name, file, descriptor: { kind: f.kind, digest: sha(f.stored), stored_size: f.stored.length, decoded_size: f.raw.length, ...f.override }, ...(f.context ? { context: f.context } : {}), ...(f.record ? { record: f.record, cbor_sha256: sha(f.raw) } : {}), ...(f.code ? { code: f.code } : {}) };
});
writeFileSync(join(directory, "cases.json"), JSON.stringify({ format: "tsuri-format-3", cases: index }, null, 2) + "\n");
console.log(`${index.length} independent Major 3 fixtures written to ${directory}`);
