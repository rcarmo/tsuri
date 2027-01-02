import { FIXED_PAPER } from "./theme.ts";
import { existsSync, mkdirSync, readFileSync, statSync, writeFileSync } from "node:fs";
import { join } from "node:path";
import { parseHTML } from "linkedom";
import { sourceLabel } from "./build-book.ts";
import { BOOK_PDF, type BookArtifacts } from "./build-pdf.ts";
import { restoreBookStyleCombinators } from "./html.ts";

const esc = (s: string) =>
	s.replaceAll("&", "&amp;").replaceAll("<", "&lt;").replaceAll(">", "&gt;").replaceAll('"', "&quot;");
const mosaicPips = '<span class="mosaic-pips" aria-hidden="true"><i></i><i></i><i></i></span>';
const downloadIcon =
	'<svg width="14" height="14" viewBox="0 0 16 16" fill="none" stroke="currentColor" stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="M8 2v8m-3-3 3 3 3-3M2.5 11v2.5h11V11"/></svg>';
const pdfLink = (href: string, label: string, meta?: string) =>
	`<a class="book-pdf-btn" href="${href}" download="${BOOK_PDF}">${downloadIcon} ${label}${meta ? ` <span class="book-pdf-meta">${meta}</span>` : ""}</a>`;

export function renderBookBanner(book: BookArtifacts) {
	const { structure, audit, publicationLabel } = book;
	return `<aside class="book-banner col-media" aria-label="${esc(structure.meta.title ?? "Book")}">
		<div>${mosaicPips} <a class="book-banner-title" href="book/">${esc(structure.meta.title ?? "")}</a>
		<p>${esc(structure.meta.subtitle ?? "")}. ${esc(structure.meta.kind ?? "")}, ${audit.pages} pages, ${book.citedSources.length} cited sources. ${esc(publicationLabel)}.</p></div>
		<div class="book-bar-actions"><a class="book-banner-read" href="book/">Read online →</a>
		${pdfLink(`book/${BOOK_PDF}`, "Download PDF", `${audit.pages} pp`)}</div>
	</aside>`;
}

function linkedArticle(book: BookArtifacts) {
	const { document } = parseHTML(book.standaloneHtml);
	const body = document.body;
	for (const el of body.querySelectorAll(
		":scope > .diagram-hint, :scope > #book-zoom, :scope > script, :scope > style",
	))
		el.remove();
	const textBefore = body.textContent;
	const sourceTargets = new Map(book.citedSources.map((source) => [sourceLabel(source), `#source-${source.id}`]));
	if (sourceTargets.size !== book.citedSources.length) throw new Error("Duplicate book source label");
	const rows = body.querySelectorAll("#book-sources tbody tr");
	if (rows.length !== sourceTargets.size) throw new Error("Book source table and evidence ledger disagree");
	for (const row of rows) {
		const label = row.querySelector("td:first-child")?.textContent ?? "";
		const href = sourceTargets.get(label);
		if (!href) throw new Error(`Unknown book source row: ${label}`);
		row.id = href.slice(1);
	}

	function citationLink(text: string) {
		const label = /^(.+?):\d/u.exec(text)?.[1];
		const href = label && sourceTargets.get(label);
		if (!href) throw new Error(`Unknown book citation: ${text}`);
		const link = document.createElement("a");
		link.className = "cite-link";
		link.setAttribute("href", href);
		return link;
	}
	for (const span of body.querySelectorAll("cite.source-cite > span")) {
		const link = citationLink(span.textContent ?? "");
		span.before(link);
		link.append(span);
	}
	for (const footer of body.querySelectorAll(".sec p.sources")) {
		for (const node of [...footer.childNodes]) {
			if (node.nodeType !== 3 || !node.textContent?.trim()) continue;
			for (const token of node.textContent.split(/(; )/u)) {
				if (!token.trim() || token === "; ") {
					node.before(document.createTextNode(token));
					continue;
				}
				const text = token.trimStart();
				node.before(document.createTextNode(token.slice(0, token.length - text.length)));
				const link = citationLink(text);
				link.textContent = text;
				node.before(link);
			}
			node.remove();
		}
	}

	for (const table of body.querySelectorAll("table")) {
		const wrap = document.createElement("div");
		wrap.className = "table-wrap";
		table.before(wrap);
		wrap.append(table);
	}
	// Apply colour to just the DepartureMono glyph, not the badge's tile.
	for (const badge of body.querySelectorAll(".toc-part .toc-num")) {
		const glyph = document.createElement("span");
		glyph.className = "toc-num-glyph";
		glyph.append(...badge.childNodes);
		badge.append(glyph);
	}
	if (body.textContent !== textBefore) throw new Error("Web linking changed the book text");
	return restoreBookStyleCombinators(body.innerHTML);
}

export function renderBookWeb(book: BookArtifacts) {
	const { structure, audit, pdfBytes, citedSources, publicationLabel } = book;
	const { kind } = structure.meta;
	const published = esc(publicationLabel);
	const size = `${(pdfBytes.byteLength / 1_000_000).toFixed(1)} MB`;
	const pageCount = audit.pages;
	const sources = citedSources.length;
	const figures = structure.figures.length;
	const navLink = (id: string, title: string) => `<a href="#${esc(id)}">${esc(title)}</a>`;
	const nav = `<ul class="book-nav-list">
		<li>${navLink("book-summary", "Summary")}</li><li>${navLink("memo-front", "Scope")}</li>
		<li>${navLink("book-contents", "Contents")}</li>
		${structure.parts.map((part) => `<li>${navLink(part.id, `${part.index}. ${part.title}`)}<ul>${part.sections.map((section, i) => `<li>${navLink(section.id, `${part.index}.${i + 1} ${section.title}`)}</li>`).join("")}</ul></li>`).join("")}
		<li>${navLink("book-sources", "Sources and versions")}</li><li>${navLink("book-figures", "Figures")}</li>
	</ul>`;
	return `<div class="book-bar col-wide" role="region" aria-label="Book publication and download">
		<div class="book-bar-meta">${mosaicPips}<span>${esc(kind ?? "")} · ${published} · ${pageCount} pages · ${sources} verified sources</span></div>
		<div class="book-bar-actions">
			<a class="book-bar-jump" href="#book-contents">Contents</a>
			<a class="book-bar-jump" href="#book-figures">Figures (${figures})</a>
			<a class="book-bar-jump" href="#book-sources">Sources (${sources})</a>
			${pdfLink(BOOK_PDF, "Download PDF", `${pageCount} pp · ${size}`)}
		</div>
	</div>
	<details class="book-mobile-toc col-prose"><summary>Jump to section</summary>
		<nav aria-label="Table of contents">${nav}</nav>
	</details>
	<div class="book-layout">
		<aside class="book-rail" aria-label="Table of contents">
			<nav class="book-rail-nav" aria-label="On this page"><div class="book-rail-head">On this page</div>${nav}
				<div class="book-rail-foot">${pdfLink(BOOK_PDF, "Download PDF", published)}</div>
			</nav>
		</aside>
		<article class="book-article${FIXED_PAPER ? " reading-paper" : ""}" id="book-top">${linkedArticle(book)}</article>
	</div>
	<aside class="book-end col-prose" aria-label="Download and back to top">
		${pdfLink(BOOK_PDF, "Download PDF", `${published} (${pageCount} pages · ${size})`)}
		<a class="guide-link" href="#book-top">Back to top ↑</a>
	</aside>
	<p class="book-diagram-hint col-prose" id="book-diagram-hint">Select a diagram to enlarge it. Use + or − to resize it, or Escape to close it.</p>
	<dialog id="book-zoom"${FIXED_PAPER ? ' class="reading-paper"' : ""} aria-label="Enlarged diagram">
		<div class="book-zoom-bar"><button type="button" data-zoom="close" autofocus>Close</button><button type="button" data-zoom="in" aria-label="Zoom in">+</button><button type="button" data-zoom="out" aria-label="Zoom out">−</button></div>
		<div class="book-zoom-scroll" tabindex="0" role="region" aria-label="Scrollable enlarged diagram"></div>
	</dialog>
	<script>(${bookInteractions.toString()})();</script>`;
}

function bookInteractions() {
	const mobile = document.querySelector<HTMLDetailsElement>(".book-mobile-toc");
	mobile?.addEventListener("click", (event) => {
		const link = (event.target as Element).closest<HTMLAnchorElement>('a[href^="#"]');
		if (!link || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) return;
		const target = document.getElementById(decodeURIComponent(link.hash.slice(1)));
		mobile.open = false;
		if (target) {
			target.tabIndex = -1;
			target.focus({ preventScroll: true });
		}
	});
	const rail = Array.from(document.querySelectorAll<HTMLAnchorElement>('.book-rail-nav a[href^="#"]'));
	if ("IntersectionObserver" in window && rail.length) {
		const targets = rail.map((link) => document.getElementById(decodeURIComponent(link.hash.slice(1))));
		let active = -1;
		const update = () => {
			const index = targets.findLastIndex(
				(target) => target && target.getBoundingClientRect().top <= innerHeight * 0.25 + 1,
			);
			if (active === index) return;
			rail[active]?.removeAttribute("data-active");
			rail[active]?.removeAttribute("aria-current");
			active = index;
			rail[active]?.setAttribute("data-active", "true");
			rail[active]?.setAttribute("aria-current", "location");
		};
		const observer = new IntersectionObserver(update, { rootMargin: "0px 0px -75% 0px" });
		for (const target of targets) if (target) observer.observe(target);
	}

	const dialog = document.querySelector<HTMLDialogElement>("#book-zoom");
	const scroll = dialog?.querySelector<HTMLDivElement>(".book-zoom-scroll");
	if (!dialog || !scroll || typeof dialog.showModal !== "function") return;
	let trigger: SVGElement | undefined;
	function open(svg: SVGElement) {
		if (dialog?.open || !dialog || !scroll) return;
		trigger = svg;
		const clone = svg.cloneNode(true) as SVGElement;
		const elements = [clone, ...clone.querySelectorAll("*")];
		const ids = new Map<string, string>();
		for (const el of elements) {
			if (el.id) {
				ids.set(el.id, `zoom-${el.id}`);
				el.id = `zoom-${el.id}`;
			}
		}
		for (const el of elements) {
			for (const attr of Array.from(el.attributes)) {
				let value = attr.value.replace(/url\(\s*(['"]?)#([^)'"\s]+)\1\s*\)/gu, (all, _quote, id: string) =>
					ids.has(id) ? `url(#${ids.get(id)})` : all,
				);
				if (
					(attr.name === "href" || attr.name === "xlink:href") &&
					value.startsWith("#") &&
					ids.has(value.slice(1))
				)
					value = `#${ids.get(value.slice(1))}`;
				if (attr.name.startsWith("aria-"))
					value = value
						.split(/\s+/u)
						.map((id) => ids.get(id) ?? id)
						.join(" ");
				if (value !== attr.value) attr.value = value;
			}
		}
		clone.removeAttribute("tabindex");
		clone.removeAttribute("aria-label");
		clone.removeAttribute("aria-describedby");
		clone.setAttribute("role", "img");
		const titleId = clone.querySelector("title")?.id;
		const descId = clone.querySelector("desc")?.id;
		if (titleId) clone.setAttribute("aria-labelledby", titleId);
		if (descId) clone.setAttribute("aria-describedby", descId);
		clone.style.width = `${Math.max(960, innerWidth - 100)}px`;
		scroll.replaceChildren(clone);
		scroll.scrollTop = 0;
		scroll.scrollLeft = 0;
		dialog.showModal();
	}
	for (const svg of document.querySelectorAll<SVGElement>(".book-article figure.fig .drawing svg")) {
		svg.setAttribute("tabindex", "0");
		svg.setAttribute("role", "button");
		svg.removeAttribute("aria-labelledby");
		svg.setAttribute("aria-label", `Enlarge ${svg.querySelector("title")?.textContent ?? "diagram"}`);
		const descId = svg.querySelector("desc")?.id;
		svg.setAttribute("aria-describedby", descId ? `${descId} book-diagram-hint` : "book-diagram-hint");
		svg.addEventListener("click", () => open(svg));
		svg.addEventListener("keydown", (event) => {
			if (event.key !== "Enter" && event.key !== " ") return;
			event.preventDefault();
			if (!event.repeat) open(svg);
		});
	}
	dialog.addEventListener("close", () => {
		scroll.replaceChildren();
		trigger?.focus();
		trigger = undefined;
	});
	for (const button of dialog.querySelectorAll<HTMLButtonElement>("button[data-zoom]")) {
		button.addEventListener("click", () => {
			if (button.dataset.zoom === "close") return dialog.close();
			const svg = scroll.querySelector("svg");
			if (svg)
				svg.style.width = `${Math.min(4000, Math.max(320, parseFloat(svg.style.width) * (button.dataset.zoom === "in" ? 1.25 : 0.8)))}px`;
		});
	}
}

export function publishBookDecorations(out: string, decorations: BookArtifacts["decorations"]) {
	const dir = join(out, "assets", "book");
	mkdirSync(dir, { recursive: true });
	for (const [name, svg] of decorations) writeFileSync(join(dir, name), svg);
}

/** Validate all local links in the final shell, including links to other generated HTML pages. */
export function verifySiteLinks(out: string, html: string, page: "/" | "/book/") {
	function idsFor(text: string) {
		const values = [...parseHTML(text).document.querySelectorAll("[id]")].map((el) => el.id);
		return new Set(values);
	}
	const { document } = parseHTML(html);
	const ids = idsFor(html);
	if (ids.size !== document.querySelectorAll("[id]").length) throw new Error(`Duplicate id on ${page}`);
	const base = new URL(page, "https://site.invalid");
	const fragments = new Map([[page, ids]]);
	for (const link of document.querySelectorAll('a[href], img[src], link[rel="icon"][href], link[rel="stylesheet"][href]')) {
		const href = (link.getAttribute("src") ?? link.getAttribute("href"))!;
		const url = new URL(href, base);
		if (url.origin !== base.origin) continue;
		const path = join(out, decodeURIComponent(url.pathname), url.pathname.endsWith("/") ? "index.html" : "");
		const hash = decodeURIComponent(url.hash.slice(1));
		if (!existsSync(path) || !statSync(path).isFile()) throw new Error(`Missing site resource: ${href}`);
		if (!hash) continue;
		let targetIds = fragments.get(url.pathname);
		if (!targetIds) {
			targetIds = idsFor(readFileSync(path, "utf8"));
			fragments.set(url.pathname, targetIds);
		}
		if (!targetIds.has(hash)) throw new Error(`Missing site fragment: ${href}`);
	}
}
