import * as m from '$lib/paraglide/messages.js';

/**
 * The Help menu's destinations (FEAT-p01rcw) — the one place that decides what
 * the menu links to, so the hrefs are testable without rendering a menu.
 *
 * `/docs` and `/api/openapi.json` are served by the Go binary, not by this
 * SvelteKit app: a plain `<a>` would be taken for a client-side route and land
 * on the SPA fallback, so the menu renders them with `rel="external"` (a full
 * page load, same tab). The documentation site is another origin and opens in
 * a new tab. What's new is not a link: the menu opens a dialog that renders
 * the changelog the build was made from.
 */
export type HelpLinkKey = 'docs' | 'api-reference' | 'openapi';

export interface HelpLink {
	key: HelpLinkKey;
	href: string;
	/** Another site: opens in a new tab. A same-origin server page reloads the document instead. */
	newTab: boolean;
	label: () => string;
}

/**
 * The user documentation, as its pages are kept in the repository. The built
 * site (https://kilaslab.github.io/kilas-flow/) is not published yet and
 * answers 404, and a Help entry must not lead there; point this at the site
 * once FEAT-v2nenc turns publishing on.
 */
export const DOCS_URL = 'https://github.com/kilaslab/kilas-flow/tree/main/docs/src/content/docs';

/** The whole CHANGELOG.md, for the entries the What's new dialog leaves out. */
export const CHANGELOG_URL = 'https://github.com/kilaslab/kilas-flow/blob/main/CHANGELOG.md';

/**
 * Where the settings an operator makes outside the dashboard are documented
 * (FEAT-a3dwj2). Node packs and embedding are read from the server's
 * configuration at startup, and tenants are managed through the operator API,
 * so Settings points at the pages that say how instead of offering a form
 * that could not save anything.
 */
export const instanceConfigLinks: { key: string; href: string; label: () => string }[] = [
	{ key: 'node-packs', href: `${DOCS_URL}/reference/node-packs.md`, label: m.settings_instance_link_packs },
	{ key: 'embedding', href: `${DOCS_URL}/guides/embedding.md`, label: m.settings_instance_link_embedding },
	{ key: 'tenants', href: `${DOCS_URL}/operate/tenants.md`, label: m.settings_instance_link_tenants }
];

export const helpLinks: HelpLink[] = [
	{ key: 'docs', href: DOCS_URL, newTab: true, label: m.nav_help_docs },
	{ key: 'api-reference', href: '/docs', newTab: false, label: m.nav_help_api_reference },
	{ key: 'openapi', href: '/api/openapi.json', newTab: false, label: m.nav_help_openapi }
];
