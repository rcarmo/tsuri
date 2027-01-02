/** LinkeDOM escapes the child combinator in SVG styles as XML text. Restore only
 * `>` in serialized style bodies, leaving all surrounding HTML and entities alone. */
export function restoreBookStyleCombinators(html: string): string {
	return html.replace(
		/(<style\b[^>]*>)([\s\S]*?)(<\/style>)/giu,
		(_tag, start: string, css: string, end: string) => `${start}${css.replace(/&(?:amp;)*gt;/gu, ">")}${end}`,
	);
}

/** Evaluate a source SVG’s scheme queries as light when it is inlined on fixed paper. */
export const lightPaperSvgCss = (css: string) =>
	css.replace(/(@media\b[^{}]*)/gi, (query) => query.replace(/\(\s*prefers-color-scheme\s*:\s*(dark|light)\s*\)/gi,
		(_, scheme: string) => scheme.toLowerCase() === "dark" ? "(width < 0px)" : "(width >= 0px)"));
