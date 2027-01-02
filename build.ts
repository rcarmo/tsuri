#!/usr/bin/env bun
/**
 * Generates the static book site into ./book/site (docs/ holds the Markdown documentation): a landing page rendered from README.md, the book as a web
 * page and the book PDF. The page shell, book renderer and social cards follow rcarmo/pi-roam-plugins; every colour
 * comes from the book theme in book/themes (BOOK_THEME, default "tsuri").
 */
import { createHash } from "node:crypto";
import { copyFileSync, mkdirSync, readFileSync, realpathSync, statSync, rmSync, writeFileSync } from "node:fs";
import { join, resolve, dirname, relative, sep } from "node:path";
import { marked, Renderer } from "marked";
import { CATALOG_FONTS, publishCatalogFonts } from "./scripts/lib/catalog-theme.ts";
import { OG_HEIGHT, OG_WIDTH, type SocialCard, writeSocialCards } from "./scripts/lib/social-cards.ts";
import { BOOK_PDF, buildBookArtifacts, publishBookPdf } from "./scripts/site/book/build-pdf.ts";
import { publishBookDecorations, renderBookBanner, renderBookWeb, verifySiteLinks } from "./scripts/site/book/render-web.ts";
import { FIXED_PAPER, LOGO, PLATE, PMW, THEME } from "./scripts/site/book/theme.ts";

const ROOT = resolve(import.meta.dir);
const OUT = join(ROOT, "book", "site");
const SITE_URL = "https://rcarmo.github.io/tsuri";
const REPO_URL = "https://github.com/rcarmo/tsuri";
const OG_DIR = join(OUT, "assets", "og");

const book = await buildBookArtifacts();
const meta = book.structure.meta;

rmSync(OUT, { recursive: true, force: true });
mkdirSync(join(OUT, "book"), { recursive: true });
mkdirSync(join(OUT, "assets", "icons"), { recursive: true });
mkdirSync(OG_DIR, { recursive: true });
writeFileSync(join(OUT, ".nojekyll"), "");

// The brand mark from the theme (a repo path under book/).
const brandFile = THEME.brand?.mark === "image" ? THEME.brand.image.split("/").pop() : undefined;
if (brandFile) copyFileSync(join(ROOT, "book", THEME.brand.image), join(OUT, "assets", "icons", brandFile));

const esc = (text: string) =>
	String(text ?? "")
		.replaceAll("&", "&amp;")
		.replaceAll("<", "&lt;")
		.replaceAll(">", "&gt;")
		.replaceAll('"', "&quot;");

// ---- Social cards (Open Graph and Twitter), generated as in rcarmo/pi-roam-plugins ----
const socialCards = new Map<string, SocialCard>();
function social(slug: string, card: SocialCard) {
	socialCards.set(slug, card);
	return { url: `${SITE_URL}/assets/og/${slug}.png`, alt: `${card.title} — ${card.description}` };
}

// ---- Stylesheet: fonts, theme variables, page shell and book styles ----
const dark = THEME.scene.dark as Record<string, string>;
const vars = (pairs: Record<string, string>) =>
	Object.entries(pairs)
		.map(([k, v]) => `  --${k}: ${v};`)
		.join("\n");
const lightVars = vars({
	bg: PMW.surface.bg,
	surface: PMW.surface.surface,
	card: PMW.surface.card,
	border: PMW.surface.border,
	"border-strong": PMW.surface.borderStrong,
	fg: PMW.surface.fg,
	muted: PMW.surface.muted,
	subtle: PMW.surface.subtle,
	"link-rule": PMW.surface.linkRule,
	"link-hover": PMW.surface.linkHover,
	...Object.fromEntries(Object.entries(PMW.badge).map(([k, v]) => [`badge-${k}`, v])),
	"pmw-bg": PMW.light.tileBg,
	"pmw-frame": PMW.light.frame,
	"pmw-wire": PMW.light.wire,
	...Object.fromEntries(["coral", "blue", "yellow", "cyan", "green", "violet", "claw"].map((k) => [`pmw-${k}`, (PMW.light as Record<string, string>)[k]!])),
	"pmw-coral": LOGO.light.coral,
	"pmw-blue": LOGO.light.blue,
	"pmw-yellow": LOGO.light.yellow,
	"theme-plate": PLATE.surface.bg,
	"theme-plate-fg": PLATE.surface.fg,
	"theme-plate-muted": PLATE.surface.muted,
	"theme-plate-rule": PLATE.surface.border,
	"theme-plate-coral": PLATE.hues.coral,
	"theme-plate-green": PLATE.hues.green,
	"theme-plate-blue": PLATE.hues.blue,
	"theme-plate-yellow": PLATE.hues.yellow,
	"theme-plate-code": THEME.cover.codeBg,
	"theme-plate-hover": PLATE.surface.surface,
});
const CSS = `${publishCatalogFonts(join(OUT, "assets"))}

:root {
  color-scheme: light dark;
  --font-serif: ${CATALOG_FONTS.serif};
  --font-sans: ${CATALOG_FONTS.sans};
  --font-mono: ${CATALOG_FONTS.mono};
  --font-pixel: ${CATALOG_FONTS.pixel};
  --gutter: clamp(1.25rem, 4.5vw, 3rem);
  --col-prose: 42rem;
  --col-media: 56rem;
  --col-wide: 68rem;
  --brand-accent: ${THEME.brandAccent ?? LOGO.light.blue};
  --backdrop: ${THEME.darkMode.backdrop};
${lightVars}
}

@media (prefers-color-scheme: dark) {
  :root {
${vars({
	bg: PMW.darkSurface.bg,
	surface: PMW.darkSurface.surface,
	card: PMW.darkSurface.card,
	border: PMW.darkSurface.border,
	"border-strong": PMW.darkSurface.borderStrong,
	fg: PMW.darkSurface.fg,
	muted: PMW.darkSurface.muted,
	subtle: PMW.darkSurface.subtle,
	"link-rule": PMW.darkSurface.linkRule,
	"link-hover": PMW.darkSurface.linkHover,
	...Object.fromEntries(["coral", "blue", "yellow", "cyan", "green", "violet"].map((k) => [`badge-${k}`, dark[k]!])),
	"badge-claw": dark.coral!,
	"pmw-bg": PMW.dark.tileBg,
	"pmw-frame": PMW.dark.frame,
	"pmw-wire": PMW.dark.wire,
	...Object.fromEntries(["cyan", "green", "violet", "claw"].map((k) => [`pmw-${k}`, (PMW.dark as Record<string, string>)[k]!])),
	"pmw-coral": LOGO.dark.coral,
	"pmw-blue": LOGO.dark.blue,
	"pmw-yellow": LOGO.dark.yellow,
})}
  }
}

${FIXED_PAPER ? `.reading-paper {
  color-scheme: only light;
  color: var(--fg);
  background: var(--bg);
${lightVars}
}` : ""}
${readFileSync(join(ROOT, "scripts/site/shell.css"), "utf8")}
${readFileSync(join(ROOT, "scripts/site/book/book-web.css"), "utf8")}
/* Per-Part plates, separators and tier colours, one rule per Part in book/memo.md. */
${book.structure.parts
	.map((part) => {
		const tier = ["coral", "green", "blue", "yellow"][(part.index - 1) % 4];
		return `.book-article #${part.id} {\n\t--plate-image: url("./book/part-bg-${part.index}.svg");\n\t--part-sep: url("./book/sep-part-${part.index}.svg");\n\t--plate-tier: var(--plate-${tier});\n}`;
	})
	.join("\n")}
/* The Tsuri mark keeps its black line work on a plate-coloured tile in both schemes. */
.brand-link img { background: var(--theme-plate); border: 1px solid var(--border); border-radius: 6px; padding: 2px; }
`;
const cssHash = createHash("sha256").update(CSS).digest("hex").slice(0, 10);
writeFileSync(join(OUT, "assets", "style.css"), CSS);

// ---- Page shell ----
function renderShell(opts: {
	title: string;
	description: string;
	path: string;
	ogImage: ReturnType<typeof social>;
	rootRel: string;
	activeNav: "home" | "book";
	body: string;
}): string {
	const r = opts.rootRel;
	const canonical = `${SITE_URL}/${opts.path}`;
	const mark = brandFile ? `<img src="${r}assets/icons/${brandFile}" width="30" height="30" alt="" aria-hidden="true">` : "";
	return `<!doctype html>
<html lang="en">
<head>
  <meta charset="utf-8"/>
  <meta name="viewport" content="width=device-width, initial-scale=1"/>
  <title>${esc(opts.title)}</title>
  <meta name="description" content="${esc(opts.description)}"/>
  <link rel="canonical" href="${esc(canonical)}"/>
  <meta property="og:type" content="website"/>
  <meta property="og:site_name" content="tsuri"/>
  <meta property="og:url" content="${esc(canonical)}"/>
  <meta property="og:title" content="${esc(opts.title)}"/>
  <meta property="og:description" content="${esc(opts.description)}"/>
  <meta property="og:image" content="${esc(opts.ogImage.url)}"/>
  <meta property="og:image:type" content="image/png"/>
  <meta property="og:image:width" content="${OG_WIDTH}"/>
  <meta property="og:image:height" content="${OG_HEIGHT}"/>
  <meta property="og:image:alt" content="${esc(opts.ogImage.alt)}"/>
  <meta name="twitter:card" content="summary_large_image"/>
  <meta name="twitter:title" content="${esc(opts.title)}"/>
  <meta name="twitter:description" content="${esc(opts.description)}"/>
  <meta name="twitter:image" content="${esc(opts.ogImage.url)}"/>
  <meta name="twitter:image:alt" content="${esc(opts.ogImage.alt)}"/>
  ${brandFile ? `<link rel="icon" type="image/png" href="${r}assets/icons/${brandFile}"/>` : ""}
  <link rel="stylesheet" href="${r}assets/style.css?v=${cssHash}"/>
</head>
<body>
  <header class="topbar">
    <nav class="topbar-inner" aria-label="Site navigation">
      <a class="brand-link" href="${r}">${mark}<span>Tsuri</span></a>
      <div class="nav-links">
        <a href="${r}"${opts.activeNav === "home" ? ' class="active" aria-current="page"' : ""}>Overview</a>
        <a href="${r}book/"${opts.activeNav === "book" ? ' class="active" aria-current="page"' : ""}>Book</a>
        <div class="nav-links-aux">
          <a href="${r}book/${BOOK_PDF}">PDF</a>
          <a href="${REPO_URL}">GitHub</a>
        </div>
      </div>
    </nav>
  </header>
  <main>
${opts.body}
  </main>
  <footer class="site-footer">
    <div class="site-footer-inner">
      <span>Tsuri · architecture book · <a href="${r}book/">Book</a> · <a href="${r}book/${BOOK_PDF}">PDF</a></span>
      <span><a href="${REPO_URL}">rcarmo/tsuri</a> · MIT License</span>
    </div>
  </footer>
</body>
</html>
`;
}

// ---- Landing page: README.md, with links to repository files pointing at GitHub ----
const renderer = new Renderer();
const base = new URL("https://site.invalid/");
function readmeAsset(href: string) {
	const url = new URL(href, base);
	if (url.origin !== base.origin || url.pathname === "/") return;
	const path = decodeURIComponent(url.pathname.slice(1));
	const source = realpathSync(join(ROOT, path));
	const fromRoot = relative(ROOT, source);
	if (fromRoot === ".." || fromRoot.startsWith(`..${sep}`)) throw new Error(`README path outside checkout: ${href}`);
	return { url, path, source };
}
const baseLink = renderer.link.bind(renderer);
renderer.link = (token) => {
	const file = readmeAsset(token.href);
	if (file) {
		const kind = statSync(file.source).isDirectory() ? "tree" : "blob";
		token.href = `${REPO_URL}/${kind}/master${file.url.pathname}${file.url.search}${file.url.hash}`;
	}
	return baseLink(token);
};
const baseImage = renderer.image.bind(renderer);
renderer.image = (token) => {
	const file = readmeAsset(token.href);
	if (file) {
		const target = join(OUT, file.path);
		mkdirSync(dirname(target), { recursive: true });
		copyFileSync(file.source, target);
		token.href = file.url.href.slice(base.href.length);
	}
	return baseImage(token);
};
const readme = readFileSync(join(ROOT, "README.md"), "utf8");
const readmeHtml = (marked.parse(readme, { async: false, renderer }) as string)
	.replaceAll("<table>", '<div class="table-wrap"><table>')
	.replaceAll("</table>", "</table></div>");
// The book banner follows the README's opening paragraph.
const firstPara = readmeHtml.indexOf("</p>") + 4;
const landing = `<div class="prose${FIXED_PAPER ? " reading-paper" : ""}">${readmeHtml.slice(0, firstPara)}\n${renderBookBanner(book)}\n${readmeHtml.slice(firstPara)}</div>`;
const indexDescription = "Tsuri: a static-site search engine compiled into immutable, content-addressed trees, with one synchronous Go query core for native programs and a Web Worker.";
writeFileSync(
	join(OUT, "index.html"),
	renderShell({
		title: "Tsuri",
		description: indexDescription,
		path: "",
		ogImage: social("index", {
			title: "Tsuri",
			description: indexDescription,
			kicker: "ARCHITECTURE BOOK",
			identifier: "rcarmo/tsuri",
		}),
		rootRel: "",
		activeNav: "home",
		body: landing,
	}),
);

// ---- Book page and PDF ----
const bookTitle = meta.title ?? "Tsuri";
const bookDescription = meta.subtitle ?? "";
publishBookPdf(OUT, book.pdfBytes);
publishBookDecorations(OUT, book.decorations);
const bookHtml = renderShell({
	title: `${bookTitle}: ${meta.kind ?? "book"}`,
	description: bookDescription,
	path: "book/",
	ogImage: social("book", {
		title: bookTitle,
		description: bookDescription,
		kicker: (meta.kind ?? "BOOK").toUpperCase(),
		identifier: `${book.audit.pages} pages · PDF + Web · rcarmo/tsuri`,
	}),
	rootRel: "../",
	activeNav: "book",
	body: renderBookWeb(book),
});
writeFileSync(join(OUT, "book", "index.html"), bookHtml);
verifySiteLinks(OUT, readFileSync(join(OUT, "index.html"), "utf8"), "/");
verifySiteLinks(OUT, bookHtml, "/book/");
await writeSocialCards(OG_DIR, socialCards);
console.log(`Built book/site/: index, book (${book.audit.pages} pages, ${book.citedSources.length} sources), ${socialCards.size} social cards.`);
