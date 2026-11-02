/**
 * Independently hash a refcorpus JSONL export using the canonical stream
 * defined in TSURI-006.18. This script does not import generator code.
 */
import { createHash } from "node:crypto";
import { createReadStream } from "node:fs";
import { createInterface } from "node:readline";

export async function corpusDigest(path: string): Promise<string> {
  const hash = createHash("sha256");
  const input = createReadStream(path);
  const lines = createInterface({ input, crlfDelay: Infinity });
  // Propagate stream failures to the async iterator as well as readline.
  input.on("error", (error) => lines.emit("error", error));
  try {
    for await (const line of lines) {
      if (!line.trim()) continue;
      const record = JSON.parse(line);
      const page = record.upsert;
      if (!page || [page.key, page.url, page.html].some((value) => typeof value !== "string")) {
        throw new Error("Expected a corpus upsert");
      }
      const language = /^<!doctype html>\n<html lang="(en|pt)">/.exec(page.html)?.[1];
      if (!language) throw new Error("Missing corpus language");
      for (const value of [page.key, page.url, language, page.html]) {
        const bytes = Buffer.from(value, "utf8");
        let length = bytes.length;
        const prefix: number[] = [];
        while (length >= 128) {
          prefix.push((length % 128) | 128);
          length = Math.floor(length / 128);
        }
        prefix.push(length);
        hash.update(Buffer.from(prefix));
        hash.update(bytes);
      }
    }
    return hash.digest("hex");
  } finally {
    lines.close();
    input.destroy();
  }
}

if (import.meta.main) {
  if (process.argv.length !== 3) throw new Error("usage: bun tools/refcorpus-digest.ts RECORDS.jsonl");
  console.log(await corpusDigest(process.argv[2]));
}
