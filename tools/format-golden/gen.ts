// Generates tsuri-format-v1 golden objects for SC-025 without Tsuri's Go
// encoder. CBOR is written by the small encoder below, following
// docs/spec/TSURI-005-format.md; gzip comes from Bun.
//
//   bun tools/format-golden/gen.ts testdata/fixtures/format
import { createHash } from "node:crypto";
import { mkdirSync, writeFileSync } from "node:fs";
import { join } from "node:path";

type Value = number | bigint | string | Value[] | NonMinimal;
// An unsigned integer written with a longer head than necessary.
class NonMinimal { constructor(readonly n: number) {} }

function head(major: number, n: number | bigint, out: number[]) {
  const v = BigInt(n);
  const m = major << 5;
  if (v < 24n) out.push(m | Number(v));
  else if (v < 0x100n) out.push(m | 24, Number(v));
  else if (v < 0x10000n) out.push(m | 25, Number(v >> 8n), Number(v & 0xffn));
  else if (v < 0x100000000n) { out.push(m | 26); for (let s = 24n; s >= 0n; s -= 8n) out.push(Number((v >> s) & 0xffn)); }
  else { out.push(m | 27); for (let s = 56n; s >= 0n; s -= 8n) out.push(Number((v >> s) & 0xffn)); }
}

function enc(v: Value, out: number[] = []): number[] {
  if (v instanceof NonMinimal) out.push(0x18, v.n);
  else if (typeof v === "number" || typeof v === "bigint") head(0, v, out);
  else if (typeof v === "string") { const b = new TextEncoder().encode(v); head(3, b.length, out); out.push(...b); }
  else { head(4, v.length, out); for (const x of v) enc(x, out); }
  return out;
}

const sha = (b: Uint8Array) => createHash("sha256").update(b).digest("hex");
const D = (c: string) => c.repeat(64);

// Records, as CBOR arrays and as the JSON of the decoded Go records.
const BODY = 0, HEADING = 1, ATTRIBUTE = 2, EMOJI = 2 << 2, VARIANT = 1 << 4;
type RunJ = { Weight: number; Flags: number; Surface: number; Positions: number[] };
type DocJ = { DocDelta: number; WordCount: number; Runs: RunJ[] };
type TermJ = { Key: string; Surfaces: string[]; Docs: DocJ[] };
const postings = (analyser: string, profile: string, terms: TermJ[]) => ({
  cbor: [analyser, profile, terms.map((t) => [t.Key, t.Surfaces, t.Docs.map((d) => [d.DocDelta, d.WordCount, d.Runs.map((r) => [r.Weight, r.Flags, r.Surface, r.Positions])])])] as Value,
  json: { Analyser: analyser, Profile: profile, Terms: terms },
});
const run = (Weight: number, Flags: number, Surface: number, Positions: number[]): RunJ => ({ Weight, Flags, Surface, Positions });

const ptTerms: TermJ[] = [
  { Key: "ma", Surfaces: ["mão", "mãos", "má"], Docs: [
    { DocDelta: 3, WordCount: 22, Runs: [run(24, BODY, 0, [15]), run(24, BODY, 1, [17]), run(24, BODY, 2, [21])] },
    { DocDelta: 4, WordCount: 5, Runs: [run(168, HEADING, 1, [0, 2])] },
  ] },
  { Key: "maos", Surfaces: ["maos", "mãos"], Docs: [
    { DocDelta: 3, WordCount: 22, Runs: [run(24, BODY, 0, [13]), run(24, BODY | VARIANT, 1, [17])] },
  ] },
  { Key: "🐟", Surfaces: ["🐟"], Docs: [
    { DocDelta: 7, WordCount: 5, Runs: [run(24, ATTRIBUTE | EMOJI, 0, [4])] },
  ] },
];
const pt = postings("tsuri-analysis-v1", "pt", ptTerms);

const dirEntries = [
  { Low: "a", High: "m", Kind: 1, Digest: D("1"), StoredSize: 100, DecodedSize: 200 },
  { Low: "n", High: "z", Kind: 1, Digest: D("2"), StoredSize: 50, DecodedSize: 90 },
];
const directory = { cbor: [dirEntries.map((e) => [e.Low, e.High, e.Kind, e.Digest, e.StoredSize, e.DecodedSize])] as Value, json: { Entries: dirEntries } };

// Sort value types: 0 number (canonical number text), 1 string.
type SortJ = { Field: string; Type: number; Value: string };
type DocValueJ = { DocID: number; Language: string; URL: string; WordCount: number; Fragment: string; FragStored: number; FragSize: number; Sorts: SortJ[] };
const docValues = (docs: DocValueJ[]) => ({
  cbor: [docs.map((d) => [d.DocID, d.Language, d.URL, d.WordCount, d.Fragment, d.FragStored, d.FragSize, d.Sorts.map((x) => [x.Field, x.Type, x.Value])])] as Value,
  json: { Docs: docs },
});
const doc3: DocValueJ = { DocID: 3, Language: "pt", URL: "/pt/maos.html", WordCount: 22, Fragment: D("3"), FragStored: 120, FragSize: 300,
  Sorts: [{ Field: "date", Type: 1, Value: "2024-03-01" }, { Field: "rank", Type: 0, Value: "-2.5" }] };
const doc7: DocValueJ = { DocID: 7, Language: "en", URL: "/en/fish.html", WordCount: 5, Fragment: D("7"), FragStored: 80, FragSize: 150, Sorts: [] };

type SpanJ = { Start: number; End: number };
type MetaJ = { Key: string; Value: string };
type FilterJ = { Field: string; Values: string[] };
const fishMeta: MetaJ[] = [{ Key: "image", Value: "/fish.png" }, { Key: "title", Value: "Fish" }];
const fishFilters: FilterJ[] = [{ Field: "season", Values: ["spring"] }, { Field: "tag", Values: ["fish", "water"] }];
const fragment = (spans: SpanJ[], meta: MetaJ[] = fishMeta, filters: FilterJ[] = fishFilters) => {
  const f = { DocID: 7, URL: "/en/fish.html", Title: "Fish 🐟", Text: "Gone fishing 🐟 today", Spans: spans,
    Anchors: [{ ID: "catch", Element: "h2", Text: "fishing", Start: 1, End: 3 }], Meta: meta, Filters: filters };
  return { cbor: [f.DocID, f.URL, f.Title, f.Text, f.Spans.map((s) => [s.Start, s.End]), f.Anchors.map((a) => [a.ID, a.Element, a.Text, a.Start, a.End]),
    f.Meta.map((m) => [m.Key, m.Value]), f.Filters.map((x) => [x.Field, x.Values])] as Value, json: f };
};

// Filter leaf memberships: document deltas, the first absolute.
type MembershipJ = { Field: string; Value: string; Docs: number[] };
const filterLeaf = (ms: MembershipJ[]) => ({ cbor: [ms.map((m) => [m.Field, m.Value, m.Docs])] as Value, json: { Memberships: ms } });
const memberships: MembershipJ[] = [
  { Field: "season", Value: "spring", Docs: [3, 4] },
  { Field: "tag", Value: "fish", Docs: [7] },
  { Field: "tag", Value: "fishing", Docs: [3] },
];
const spans = [{ Start: 0, End: 4 }, { Start: 5, End: 12 }, { Start: 13, End: 17 }, { Start: 18, End: 23 }];

const KINDS = { postings: 1, directory: 2, "doc-values": 3, fragment: 4, filters: 5 } as const;
type KindName = keyof typeof KINDS;
const envelope = (kind: KindName, payload: Value, major = 1): Value => ["tsuri", major, 0, KINDS[kind], payload];

type Case = {
  name: string; kind: KindName; cbor: Uint8Array; stored: Uint8Array;
  descriptor?: Partial<{ kind: number; digest: string; stored_size: number; decoded_size: number }>;
  record?: unknown; code?: string; require_analyser?: [string, string];
};

const gz = (b: Uint8Array) => new Uint8Array(Bun.gzipSync(b, { level: 9 }));
function make(name: string, kind: KindName, env: Value, opts: Partial<Case> = {}): Case {
  const cbor = new Uint8Array(enc(env));
  return { name, kind, cbor, stored: gz(cbor), ...opts };
}

// Hand-authored envelopes, written as bytes rather than through enc().
const hex = (h: string) => new Uint8Array(h.replace(/\s+/g, "").match(/../g)!.map((b) => parseInt(b, 16)));
const ENV = "85 65 7473757269 01 00";
const URL7 = "6d 2f656e2f666973682e68746d6c"; // "/en/fish.html"
function raw(name: string, kind: KindName, h: string, opts: Partial<Case> = {}): Case {
  const cbor = hex(h);
  return { name, kind, cbor, stored: gz(cbor), ...opts };
}

const valid = make("postings-pt", "postings", envelope("postings", pt.cbor), { record: pt.json });
const truncatedStored = valid.stored.slice(0, Math.floor(valid.stored.length / 2));
const v0 = postings("tsuri-analysis-v0", "pt", ptTerms);
const overflow = structuredClone(pt.cbor) as any; overflow[2][0][2][1][0] = 0x100000000n;
const nonMinimal = structuredClone(pt.cbor) as any; nonMinimal[2][2][2][0][2][0][0] = new NonMinimal(5);
const unordered = postings("tsuri-analysis-v1", "pt", [ptTerms[1], ptTerms[0]]);

const cases: Case[] = [
  valid,
  make("directory", "directory", envelope("directory", directory.cbor), { record: directory.json }),
  make("doc-values", "doc-values", envelope("doc-values", docValues([doc3, doc7]).cbor), { record: docValues([doc3, doc7]).json }),
  make("fragment", "fragment", envelope("fragment", fragment(spans).cbor), { record: fragment(spans).json }),
  make("postings-analyser-v0", "postings", envelope("postings", v0.cbor), { record: v0.json, code: "incompatible_analyser", require_analyser: ["tsuri-analysis-v1", "pt"] }),
  make("unsupported-major", "postings", envelope("postings", pt.cbor, 2), { code: "unsupported_major" }),
  { ...valid, name: "incorrect-digest", descriptor: { digest: D("0") }, code: "digest_mismatch", record: undefined },
  { ...valid, name: "truncated", stored: truncatedStored, code: "truncated", record: undefined },
  make("integer-overflow", "postings", envelope("postings", overflow), { code: "overflow" }),
  make("invalid-text-span", "fragment", envelope("fragment", fragment([...spans.slice(0, 3), { Start: 18, End: 24 }]).cbor), { code: "invalid_span" }),
  make("duplicate-document-id", "doc-values", envelope("doc-values", docValues([doc3, { ...doc7, DocID: 3 }]).cbor), { code: "duplicate" }),
  make("non-canonical-integer", "postings", envelope("postings", nonMinimal), { code: "non_canonical" }),
  make("unordered-keys", "postings", envelope("postings", unordered.cbor), { code: "order" }),
  { ...valid, name: "trailing-gzip-data", stored: new Uint8Array([...valid.stored, 0]), code: "malformed", record: undefined },
  { ...valid, name: "decoded-size-understated", descriptor: { decoded_size: valid.cbor.length - 1 }, code: "size_limit", record: undefined },
  make("kind-mismatch", "postings", envelope("directory", directory.cbor), { code: "kind_mismatch" }),
  raw("fragment-empty", "fragment", `${ENV} 04 88 07 ${URL7} 60 60 80 80 80 80`, {
    record: { DocID: 7, URL: "/en/fish.html", Title: "", Text: "", Spans: [], Anchors: [], Meta: [], Filters: [] } }),
  raw("null-doc-values", "doc-values", `${ENV} 03 81 f6`, { code: "malformed" }),
  raw("null-fragment-anchors", "fragment", `${ENV} 04 88 07 ${URL7} 60 60 80 f6 80 80`, { code: "malformed" }),
  make("filter-leaf", "filters", envelope("filters", filterLeaf(memberships).cbor), { record: filterLeaf(memberships).json }),
  // "fishing" < "fish" breaks the filter-key order of [tag, fish] and [tag, fishing].
  make("filter-unordered", "filters", envelope("filters", filterLeaf([memberships[0], memberships[2], memberships[1]]).cbor), { code: "order" }),
  make("filter-nul-field", "filters", envelope("filters", filterLeaf([{ Field: "ta\u0000g", Value: "fish", Docs: [7] }]).cbor), { code: "invalid" }),
  make("filter-no-documents", "filters", envelope("filters", filterLeaf([{ Field: "tag", Value: "fish", Docs: [] }]).cbor), { code: "invalid" }),
  make("filter-zero-delta", "filters", envelope("filters", filterLeaf([{ Field: "tag", Value: "fish", Docs: [3, 0] }]).cbor), { code: "order" }),
  make("sort-non-canonical-number", "doc-values", envelope("doc-values", docValues([{ ...doc7, Sorts: [{ Field: "rank", Type: 0, Value: "3.0" }] }]).cbor), { code: "invalid" }),
  make("sort-unordered-fields", "doc-values", envelope("doc-values", docValues([{ ...doc3, Sorts: [doc3.Sorts[1], doc3.Sorts[0]] }]).cbor), { code: "order" }),
  make("sort-unknown-type", "doc-values", envelope("doc-values", docValues([{ ...doc7, Sorts: [{ Field: "rank", Type: 2, Value: "3" }] }]).cbor), { code: "invalid" }),
  make("fragment-duplicate-meta", "fragment", envelope("fragment", fragment(spans, [fishMeta[0], fishMeta[0]]).cbor), { code: "duplicate" }),
  make("fragment-empty-filter", "fragment", envelope("fragment", fragment(spans, fishMeta, [{ Field: "tag", Values: [] }]).cbor), { code: "invalid" }),
  // ["tsuri-analysis-v1", "pt", [["ma", null, [[3, 1, [[24, 0, 0, [0]]]]]]]]
  raw("null-term-surfaces", "postings", `${ENV} 01 83 71 74737572692d616e616c797369732d7631 62 7074 81 83 62 6d61 f6 81 83 03 01 81 84 1818 00 00 81 00`, { code: "malformed" }),
  raw("empty-doc-values", "doc-values", `${ENV} 03 81 80`, { code: "invalid" }),
];

const dir = process.argv[2] ?? "testdata/fixtures/format";
mkdirSync(dir, { recursive: true });
const index = cases.map((c) => {
  const file = `${c.name}.cbor.gz`;
  writeFileSync(join(dir, file), c.stored);
  const descriptor = { kind: KINDS[c.kind], digest: sha(c.stored), stored_size: c.stored.length, decoded_size: c.cbor.length, ...c.descriptor };
  return {
    name: c.name, file, descriptor,
    ...(c.code ? { code: c.code } : {}),
    ...(c.require_analyser ? { require_analyser: c.require_analyser } : {}),
    ...(c.record ? { record: c.record, cbor_sha256: sha(c.cbor) } : {}),
  };
});
writeFileSync(join(dir, "cases.json"), JSON.stringify({ format: "tsuri-format-v1", cases: index }, null, 2) + "\n");
console.log(`${index.length} cases written to ${dir}`);
