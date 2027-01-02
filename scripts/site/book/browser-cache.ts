import { chromium } from "playwright";
import { createRequire } from "node:module";
import { dirname, join } from "node:path";

/** Playwright selects the pinned headless shell from its own browser registry. */
export async function launchBookChromium() {
	const require = createRequire(import.meta.url);
	const fromPlaywright = createRequire(require.resolve("playwright/package.json"));
	const manifest = join(dirname(fromPlaywright.resolve("playwright-core/package.json")), "browsers.json");
	const { browsers } = await Bun.file(manifest).json();
	const expected = browsers.find((browser: { name: string }) => browser.name === "chromium-headless-shell");
	const browser = await chromium.launch({ headless: true, timeout: 30000 }).catch((cause) => {
		throw new Error("Pinned Chromium is unavailable. Run bun x playwright install --only-shell chromium, using the same PLAYWRIGHT_BROWSERS_PATH as the build.", { cause });
	});
	if (browser.version() !== expected?.browserVersion) {
		const actual = browser.version();
		await browser.close();
		throw new Error(`Expected pinned Chromium ${expected?.browserVersion}, got ${actual}`);
	}
	return browser;
}
