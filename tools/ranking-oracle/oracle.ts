// Applies tsuri-ranking-v1 (docs/spec/TSURI-006-index.md) to hand-counted
// term frequencies and lengths, without Tsuri's analyser or index, and
// writes expected scores.
//
//   bun tools/ranking-oracle/oracle.ts testdata/fixtures/index/counts.json testdata/fixtures/index/expected.json
import { readFileSync, writeFileSync } from "node:fs";

const K1 = 1.2, B = 0.75;
const [input, output] = process.argv.slice(2);
const counts = JSON.parse(readFileSync(input, "utf8"));
const queries = counts.queries.map((q: any) => {
  const p = counts.profiles[q.profile];
  const avg = p.total_words / p.documents;
  const results = q.results.map((r: any) => {
    let score = 0;
    r.tf.forEach((tf: number, i: number) => {
      const n = q.matching[i];
      const idf = Math.log(1 + (p.documents - n + 0.5) / (n + 0.5));
      score += (idf * tf * (K1 + 1)) / (tf + K1 * (1 - B + (B * r.length) / avg));
    });
    return { url: r.url, score, positions: r.positions };
  });
  const sorted = [...results].sort((a, b) => b.score - a.score || (a.url < b.url ? -1 : a.url > b.url ? 1 : 0));
  if (sorted.some((r, i) => r.url !== results[i].url)) throw new Error(`${q.query}: listed order differs from ranking`);
  return { query: q.query, profile: q.profile, results };
});
writeFileSync(output, JSON.stringify({ ranking: "tsuri-ranking-v1", queries }, null, 2) + "\n");
console.log(`${queries.length} queries written to ${output}`);
