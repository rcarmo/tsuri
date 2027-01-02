import { afterAll, beforeAll, expect, test } from "bun:test";
import { mkdtempSync, readFileSync, rmSync } from "node:fs";
import { resolve, extname, join } from "node:path";
import { spawnSync } from "node:child_process";
import { tmpdir } from "node:os";
import { PDFDocument } from "pdf-lib";
import type { Browser, Locator } from "playwright";
import { BOOK_PAGES, buildBookArtifacts } from "./build-pdf.ts";
import { launchBookChromium } from "./browser-cache.ts";
import { lightPaperSvgCss } from "./html.ts";

test("the PDF build fails when the pinned shell is not installed", () => {
	const cache = mkdtempSync(join(tmpdir(), "tsuri-empty-playwright-"));
	try {
		const build = spawnSync(process.execPath, ["run", "build:book"], {
			cwd: ROOT, env: { ...process.env, PLAYWRIGHT_BROWSERS_PATH: cache }, encoding: "utf8", timeout: 8000,
		});
		expect(build.status).not.toBe(0);
		expect(build.stderr).toContain("Pinned Chromium is unavailable");
	} finally { rmSync(cache, { force: true, recursive: true }); }
}, 10_000);

const ROOT = resolve(import.meta.dir, "../../..");
const SITE = join(ROOT, "book/site");
const INK = "rgb(23, 29, 36)";
const PAPER = "rgb(255, 255, 255)";
const types: Record<string, string> = { ".css": "text/css", ".html": "text/html", ".svg": "image/svg+xml", ".png": "image/png", ".pdf": "application/pdf", ".woff2": "font/woff2" };
let browser: Browser;
const server = Bun.serve({ hostname: "127.0.0.1", port: 0, async fetch(req) {
	const path = new URL(req.url).pathname;
	if (!path.startsWith("/tsuri/")) return new Response(null, { status: 404 });
	const file = join(SITE, path.slice("/tsuri/".length), path.endsWith("/") ? "index.html" : "");
	const body = Bun.file(file);
	if (!await body.exists()) return new Response(null, { status: 404 });
	return new Response(body, { headers: { "content-type": types[extname(file)] ?? "application/octet-stream" } });
} });
const url = new URL("/tsuri/", server.url);
beforeAll(async () => { browser = await launchBookChromium(); });
afterAll(async () => { await browser?.close(); await server.stop(true); });

const appearance = (el: Locator) => el.evaluate((el) => {
	const s = getComputedStyle(el);
	return { color: s.color, background: s.backgroundColor, outline: s.outlineStyle };
});
function contrast(a: string, b: string) {
	const luminance = (color: string) => color.match(/\d+/g)!.map(Number).slice(0, 3).map((v) => {
		const c = v / 255;
		return c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4;
	}).reduce((acc, v, i) => acc + v * [0.2126, 0.7152, 0.0722][i]!, 0);
	const levels = [luminance(a), luminance(b)].sort((a, b) => b - a);
	return (levels[0]! + 0.05) / (levels[1]! + 0.05);
}

test("published PDF has the audited page count and the evidence is verbatim", async () => {
	const pdf = await PDFDocument.load(await Bun.file(join(SITE, "book/tsuri.pdf")).arrayBuffer());
	expect(pdf.getPageCount()).toBe(BOOK_PAGES);
	expect(pdf.getTitle()).toBe("Tsuri");
	const sources = await Bun.file(join(ROOT, "book/sources.json")).json();
	for (const source of sources) {
		expect(source.origin).toBe(`rcarmo/tsuri ${source.label.slice("tsuri/".length)}`);
		expect(source.revision).toBe("tsuri 5fcf62e");
		const git = spawnSync("git", ["show", `5fcf62e:${source.label.slice("tsuri/".length)}`], { cwd: ROOT });
		if (git.status !== 0) throw new Error(git.stderr.toString());
		expect(readFileSync(join(ROOT, "book", source.path)).equals(git.stdout)).toBe(true);
		if (source.label.endsWith(".go")) expect(source.path).toEndWith(".go.txt");
	}
});

for (const colorScheme of ["light", "dark"] as const) for (const width of [320, 360, 1440]) {
	test(`assets, reading paper and navigation at ${width}px in ${colorScheme} mode`, async () => {
		const page = await browser.newPage({ viewport: { width, height: 900 }, colorScheme });
		try {
			const failed: string[] = [];
			page.on("response", (r) => { if (!r.ok()) failed.push(r.url()); });
			await page.goto(url.href);
			const paper = page.locator(".prose.reading-paper");
			expect(await appearance(paper)).toMatchObject({ background: PAPER, color: INK });
			expect((await appearance(page.locator("body"))).background).toBe(colorScheme === "dark" ? "rgb(11, 18, 32)" : PAPER);
			expect(await paper.locator('a[href*="/blob/master/docs/"]').count()).toBeGreaterThan(0);
			for (const img of ["docs/icon-256.png", "docs/images/architecture.svg"]) {
				const asset = page.locator(`img[src="${img}"]`);
				expect(await asset.evaluate(async (el: HTMLImageElement) => { await el.decode(); return el.naturalWidth; })).toBeGreaterThan(0);
				const response = await page.request.get(new URL(img, url).href);
				expect((await response.body()).equals(readFileSync(join(ROOT, img)))).toBe(true);
			}
			const art = page.locator('img[src="docs/images/architecture.svg"]');
			const pixels = () => art.evaluate((img: HTMLImageElement) => {
				const canvas = document.createElement("canvas");
				canvas.width = img.naturalWidth;
				canvas.height = img.naturalHeight;
				canvas.getContext("2d")!.drawImage(img, 0, 0);
				return canvas.toDataURL();
			});
			const before = await pixels();
			await page.emulateMedia({ colorScheme: colorScheme === "dark" ? "light" : "dark" });
			expect(await pixels()).toBe(before); // Transparent source art keeps its light palette on paper.
			await page.emulateMedia({ colorScheme });
			await page.goto(new URL("book/", url).href);
			expect(await appearance(page.locator(".book-article"))).toMatchObject({ color: INK, background: PAPER });
			const leadLink = page.locator(".book-article a.xref").first();
			const linkColor = (await appearance(leadLink)).color;
			expect(linkColor).toBe("rgb(0, 109, 138)");
			expect(contrast(linkColor, PAPER)).toBeGreaterThanOrEqual(4.5);
			expect(await page.evaluate(() => document.documentElement.scrollWidth)).toBeLessThanOrEqual(width);
			expect(await page.locator(".book-rail").isVisible()).toBe(width >= 1248);
			expect(await page.locator(".book-mobile-toc").isVisible()).toBe(width < 1248);
			expect(await page.locator(".book-article .drawing svg").count()).toBeGreaterThan(0);
			await page.keyboard.press("Tab");
			expect(await page.locator(":focus-visible").count()).toBe(1);
			expect((await appearance(page.locator(":focus-visible"))).outline).toBe("solid");
			expect(failed).toEqual([]);
			if (process.env.BOOK_SCREENSHOT_DIR) {
				await page.screenshot({ path: join(process.env.BOOK_SCREENSHOT_DIR, `book-${width}-${colorScheme}.png`) });
				await page.locator("figure.fig").first().scrollIntoViewIfNeeded();
				await page.screenshot({ path: join(process.env.BOOK_SCREENSHOT_DIR, `figure-${width}-${colorScheme}.png`) });
			}
		} finally { await page.close(); }
	}, 15_000);
}

test("changing scheme preserves the open contents, picture zoom, scroll and keyboard focus", async () => {
	const page = await browser.newPage({ viewport: { width: 360, height: 850 }, colorScheme: "light" });
	try {
		await page.goto(new URL("book/", url).href);
		const toc = page.locator(".book-mobile-toc");
		await toc.locator("summary").focus();
		await page.keyboard.press("Enter");
		await page.emulateMedia({ colorScheme: "dark" });
		expect(await toc.getAttribute("open")).not.toBeNull();
		expect(await toc.locator("summary").evaluate((el) => el === document.activeElement)).toBe(true);
		const figure = page.locator("figure.fig .drawing svg").first();
		await figure.focus();
		await page.keyboard.press("Enter");
		const dialog = page.getByRole("dialog", { name: "Enlarged diagram" });
		const scroll = dialog.locator(".book-zoom-scroll");
		const zoom = dialog.getByRole("button", { name: "Zoom in" });
		await zoom.focus();
		await page.keyboard.press("Enter");
		const before = await scroll.evaluate((el) => {
			el.scrollLeft = 100;
			return { width: el.querySelector("svg")!.style.width, x: el.scrollLeft, label: getComputedStyle(el.querySelector("text")!).fill };
		});
		expect(before.x).toBeGreaterThan(0);
		await page.emulateMedia({ colorScheme: "light" });
		expect(await dialog.isVisible()).toBe(true);
		expect((await appearance(scroll)).background).toBe(PAPER);
		expect(await zoom.evaluate((el) => el === document.activeElement)).toBe(true);
		expect(await scroll.evaluate((el) => ({ width: el.querySelector("svg")!.style.width, x: el.scrollLeft, label: getComputedStyle(el.querySelector("text")!).fill }))).toEqual(before);
		await page.keyboard.press("Escape");
		await dialog.waitFor({ state: "hidden" });
		await page.waitForFunction(() => document.activeElement?.matches("figure.fig svg"));
		expect(await toc.getAttribute("open")).not.toBeNull();
	} finally { await page.close(); }
});

test("standalone paper and technical figures stay readable with dark chrome", async () => {
	const { standaloneHtml, audit } = await buildBookArtifacts();
	expect(Math.min(...audit.layout.pages.filter((p) => p.kind === "body").map((p) => p.density))).toBeGreaterThanOrEqual(0.33);
	const page = await browser.newPage({ viewport: { width: 1280, height: 900 }, colorScheme: "dark" });
	try {
		await page.setContent(standaloneHtml);
		expect(await appearance(page.locator("html"))).toMatchObject({ background: "rgb(11, 18, 32)" });
		expect(await appearance(page.locator("body"))).toMatchObject({ background: PAPER, color: INK });
		const diagram = page.locator("figure.fig svg").first();
		const label = diagram.locator("text").first();
		const dark = await label.evaluate((el) => getComputedStyle(el).fill);
		expect(contrast(dark, PAPER)).toBeGreaterThanOrEqual(4.5);
		await page.emulateMedia({ colorScheme: "light" });
		expect(await label.evaluate((el) => getComputedStyle(el).fill)).toBe(dark);
		// Legacy inline SVG media rules are evaluated for the paper scheme without changing source SVG files.
		const raw = lightPaperSvgCss("text{fill:#111}@media (prefers-color-scheme: dark){text{fill:#eee}}");
		await page.setContent(`<svg><style>${raw}</style><text x="5" y="20">label</text></svg>`);
		await page.emulateMedia({ colorScheme: "dark" });
		expect(await page.locator("text").evaluate((el) => getComputedStyle(el).fill)).toBe("rgb(17, 17, 17)");
	} finally { await page.close(); }
}, 40_000);
