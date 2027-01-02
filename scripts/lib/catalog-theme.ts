import { cpSync, mkdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

// Pi Roam's font tokens (Niphra and DepartureMono from @earendil-works/elanor-fonts). Colours live in book/themes.
export const CATALOG_FONTS = {
	serif: '"Niphra Serif", "Niphra Serif Fallback", Georgia, serif',
	sans: '"Niphra Sans", "Helvetica Neue", Arial, sans-serif',
	mono: '"Niphra Mono", "SFMono-Regular", ui-monospace, Menlo, Monaco, Consolas, monospace',
	pixel: '"DepartureMono", "Niphra Mono", ui-monospace, monospace',
} as const;

export const NIPHRA_ROOT = dirname(fileURLToPath(import.meta.resolve("@earendil-works/elanor-fonts/niphra-serif.css")));

/** Publish the original WOFF2 files and OFL notices from the pinned Pi Roam font package. */
export function publishCatalogFonts(assets: string): string {
	const { version } = JSON.parse(readFileSync(join(NIPHRA_ROOT, "package.json"), "utf8")) as { version: string };
	const folder = `fonts/niphra-${version}`;
	const out = join(assets, folder);
	mkdirSync(out, { recursive: true });
	cpSync(join(NIPHRA_ROOT, "files"), join(out, "files"), {
		recursive: true,
		filter: (src) =>
			src === join(NIPHRA_ROOT, "files") || /[/\\](?:Niphra[^/\\]+|DepartureMono-Regular)\.woff2$/u.test(src),
	});
	cpSync(join(NIPHRA_ROOT, "licenses"), join(out, "licenses"), {
		recursive: true,
		filter: (src) =>
			src === join(NIPHRA_ROOT, "licenses") || /[/\\](?:niphra-[^/\\]+|departure-mono)\.txt$/u.test(src),
	});
	return ["niphra-serif", "niphra-sans", "niphra-mono", "departure-mono"]
		.map((family) =>
			readFileSync(join(NIPHRA_ROOT, `${family}.css`), "utf8").replaceAll(
				"url('./files/",
				`url('./${folder}/files/`,
			),
		)
		.join("\n");
}
