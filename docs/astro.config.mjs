// @ts-check
import { readdirSync, readFileSync } from 'node:fs';
import { defineConfig } from 'astro/config';
import starlight from '@astrojs/starlight';
import starlightLinksValidator from 'starlight-links-validator';
import starlightLlmsTxt from 'starlight-llms-txt';
import { satteri } from '@astrojs/markdown-satteri';
import { baseLinks } from './plugins/base-links.mjs';
import { pictures } from './plugins/pictures.mjs';
import { templateCategories } from './src/lib/template-categories.mjs';
import { dark as codeDark, light as codeLight } from './src/styles/code-themes.mjs';

// This site is deliberately a sibling of `web/`, never a part of it. `web/` is
// the SvelteKit SPA whose output is copied into `internal/web/dist` and embedded
// by `//go:embed all:dist`, so anything that lands in that tree lands in the
// binary. Documentation changes far more often than the product and would pay
// for that on every release, in bytes and in rebuilds, for no gain — the reader
// of the documentation is on the public web, not inside the binary. Nothing
// under `docs/` is referenced by the SPA build, the Makefile's `build-web`
// target, or any embed directive, and nothing here should ever be.

// A project GitHub Pages site is served from a subpath — `/<repo>/` — while a
// rootless `astro dev` serves from the root. Astro needs both `site` and `base`
// to be right or every generated asset URL is correct in one of those and broken
// in the other, which is the single most common way this deployment fails and
// the most annoying to notice, because local preview looks perfect.
//
// Both now default to the Pages URL of the repository this project publishes
// from — `kilaslab/kilas-flow`, as go.mod, the README and the CI workflow name
// it — so a bare `make docs-build` produces the same URLs the deployment serves,
// sitemap included (Starlight's built-in sitemap integration skips itself until
// `site` is set, which is why the site was sitemap-less for as long as these
// were undefined). The environment still wins: the CI job sets both from
// `actions/configure-pages`, which derives them from the repository actually
// being built, so publishing from a fork or a renamed repository needs no edit
// here. The git remote has been known to lie about the name (`k-flow` vs
// `kilas-flow`), which is why the override exists at all.
const site = process.env.DOCS_SITE || 'https://kilaslab.github.io';
const base = process.env.DOCS_BASE || '/kilas-flow';

// The sidebar is written out by hand, group by group, because the grouping is
// the information architecture and the directories were never arranged that
// way. Pages keep their URLs, so no link in the wild breaks. Only the group a
// reader is in is open; the first one, the four pages to read in order, always
// is. Labels are short on purpose: the page's own title can say more.
//
// The price of a hand-written list is that a new page can be forgotten. The
// check below turns that into a failed build: every page under
// `src/content/docs/` must be listed in the sidebar below or sit in a directory
// the sidebar autogenerates, so the navigation cannot grow an orphan. The home
// page and the 404 page are the two that are deliberately in no group.
const sidebar = [
	{
		label: 'Get started',
		items: [
			{ label: 'Introduction', slug: 'start/what-kilasflow-is' },
			{ label: 'Installation', slug: 'start/install' },
			{ label: 'Your first workflow', slug: 'start/first-workflow' },
			{ label: 'Embed quickstart', slug: 'guides/embed-quickstart' },
		],
	},
	{
		label: 'Build workflows',
		collapsed: true,
		items: [
			{ label: 'Triggers and webhooks', slug: 'concepts/webhooks' },
			{ label: 'Expressions', slug: 'concepts/expressions' },
			{ label: 'Items between steps', slug: 'concepts/items-and-lineage' },
			{ label: 'Credentials', slug: 'concepts/credentials' },
			{ label: 'Work with files', slug: 'guides/files' },
			{ label: 'Lists that come in pages', slug: 'guides/lists-in-pages' },
			{ label: 'Data tables', slug: 'guides/data-tables' },
			{ label: 'Transactions', slug: 'guides/transactions' },
			{ label: 'JavaScript code', slug: 'guides/code-javascript' },
			{ label: 'Python code', slug: 'guides/code-python' },
			{ label: 'Ask a person and wait', slug: 'guides/ask-a-person' },
			{ label: 'AI agents', slug: 'guides/ai-agents' },
			{ label: 'Vector search', slug: 'guides/vector-search' },
			{ label: 'API endpoints', slug: 'concepts/api-endpoints' },
			{ label: 'Sign up and log in', slug: 'guides/sign-up-and-log-in' },
			{ label: 'Live updates', slug: 'guides/live-updates' },
			{ label: 'Message queues', slug: 'guides/message-queues' },
			{ label: 'Chat Trigger', slug: 'concepts/chat-trigger' },
			{ label: 'Coding Agent', slug: 'guides/coding-agent' },
			{ label: 'Execute Command', slug: 'guides/execute-command' },
			{ label: 'Test and debug', slug: 'guides/test-and-debug' },
			{ label: 'Connect your AI agent', slug: 'guides/connect-an-ai-agent' },
			{ label: 'Build with a coding agent', slug: 'guides/build-with-a-coding-agent' },
			{ label: 'Import from n8n', slug: 'guides/n8n-migration' },
			{ label: 'Accessibility', slug: 'guides/accessibility' },
		],
	},
	{
		label: 'Templates',
		collapsed: true,
		items: [{ label: 'All templates', slug: 'templates' }, ...templateGroups()],
	},
	{
		label: 'Embed in your product',
		collapsed: true,
		items: [
			{ label: 'Example apps', slug: 'guides/embed-in-your-saas' },
			{ label: 'Integration playbook', slug: 'guides/saas-playbook' },
			{ label: 'The embedded editor', slug: 'guides/embedding' },
			{ label: 'Embed sessions', slug: 'guides/embed-sessions' },
			{ label: 'Chat widget', slug: 'guides/chat-widget' },
			{ label: 'Tenants and API keys', slug: 'operate/tenants' },
			{ label: 'What separates tenants', slug: 'concepts/tenancy-and-embedding' },
			{ label: 'Branding and languages', slug: 'guides/white-label' },
		],
	},
	{
		label: 'Use it from your backend',
		collapsed: true,
		items: [
			{ label: 'Start a workflow', slug: 'guides/trigger-workflows' },
			{ label: 'Tools for your AI agent', slug: 'guides/agent-tools' },
			{ label: 'Get the results', slug: 'guides/get-notified' },
			{ label: 'Notifications', slug: 'operate/notifications' },
			{ label: 'JavaScript SDK', slug: 'guides/sdk' },
			{ label: 'Idempotent requests', slug: 'guides/idempotency' },
		],
	},
	{
		label: 'Add your own nodes',
		collapsed: true,
		items: [
			{ label: 'Choose a way', slug: 'guides/build-nodes-for-your-api' },
			{ label: 'From an OpenAPI document', slug: 'guides/openapi-pack' },
			{ label: 'As a JSON pack', slug: 'guides/node-authoring' },
			{ label: 'As a WebAssembly module', slug: 'guides/wasm-module-pack' },
			{ label: 'Events from your app', slug: 'guides/app-events' },
			{ label: 'Nodes for one tenant', slug: 'guides/tenant-scoped-nodes' },
			{ label: 'Test runs', slug: 'guides/test-runs' },
			{ label: 'Community nodes', slug: 'guides/community-nodes' },
			{ label: 'JavaScript sidecar', slug: 'operate/javascript-sidecar' },
		],
	},
	{
		label: 'How it works',
		collapsed: true,
		items: [
			{ label: 'Architecture', slug: 'concepts/architecture' },
			{ label: 'How a run works', slug: 'concepts/execution-model' },
			{ label: 'The node registry', slug: 'concepts/node-registry' },
			{ label: 'Safety boundaries', slug: 'concepts/safety-boundaries' },
			{ label: 'Writing to one table at once', slug: 'concepts/datastore-concurrency' },
		],
	},
	{
		label: 'Run it in production',
		collapsed: true,
		items: [
			{ label: 'Deployment', slug: 'operate/deployment' },
			{ label: 'Deploy for a SaaS', slug: 'operate/deploy-for-saas' },
			{ label: 'Configuration', slug: 'operate/configuration' },
			{ label: 'Security', slug: 'operate/security' },
			{ label: 'Metrics', slug: 'operate/metrics' },
			{ label: 'Backups and upgrades', slug: 'operate/upgrades' },
			{ label: 'Key rotation', slug: 'operate/key-rotation' },
			{ label: 'Deleting a tenant', slug: 'operate/tenant-deletion' },
		],
	},
	{
		label: 'Performance',
		collapsed: true,
		items: [
			{ label: 'Compared with n8n', slug: 'operate/capacity' },
			{ label: 'Engine benchmark', slug: 'operate/benchmark' },
			{ label: 'Queue limits', slug: 'operate/limits' },
		],
	},
	{
		label: 'Reference',
		collapsed: true,
		items: [
			{ label: 'All nodes', slug: 'reference/node-catalogue' },
			{ label: 'n8n nodes', slug: 'reference/n8n-nodes' },
			{ label: 'Settings', slug: 'operate/configuration-reference' },
			{ label: 'Command line', slug: 'reference/cli' },
			{ label: 'SDK', slug: 'reference/sdk' },
			{ label: 'Expression grammar', slug: 'reference/expression-grammar' },
			{ label: 'Credential types', slug: 'reference/credential-types' },
			{ label: 'Node pack format', slug: 'reference/node-packs' },
			{ label: 'HTTP API', slug: 'reference/api' },
			{ label: 'HTTP API conventions', slug: 'reference/api-contract' },
			{ label: 'HTTP API operations', collapsed: true, items: [{ autogenerate: { directory: 'reference/api' } }] },
		],
	},
	{
		label: 'This project',
		collapsed: true,
		items: [
			{ label: 'Contributing', slug: 'contributing' },
			{ label: 'Acceptance tests', slug: 'operate/acceptance-capstone' },
			{ label: 'Privacy of the agent plugin', slug: 'privacy' },
		],
	},
];

assertNoOrphanPages(sidebar);

/**
 * The template pages by category. A workflow in examples/templates/ without a
 * page fails the build, and so does a page without a workflow.
 */
function templateGroups() {
	const names = (directory, extension) =>
		readdirSync(new URL(directory, import.meta.url))
			.filter((name) => name.endsWith(extension))
			.map((name) => name.slice(0, -extension.length));
	const slugs = names('./src/content/docs/templates/', '.mdx');
	const workflows = names('../examples/templates/', '.json');
	const alone = [...slugs.filter((slug) => !workflows.includes(slug)), ...workflows.filter((slug) => !slugs.includes(slug))];
	if (alone.length > 0) {
		throw new Error(`These templates have a page or a workflow, and not the other: ${alone.join(', ')}. A template is examples/templates/<slug>.json and docs/src/content/docs/templates/<slug>.mdx.`);
	}
	const pages = slugs.map((slug) => {
		const text = readFileSync(new URL(`./src/content/docs/templates/${slug}.mdx`, import.meta.url), 'utf8');
		return { slug: `templates/${slug}`, label: /^title: (.*)$/m.exec(text)?.[1] ?? slug, category: /^ {2}category: (.*)$/m.exec(text)?.[1] };
	});
	return templateCategories.map((category) => ({
		label: category,
		collapsed: true,
		items: pages
			.filter((page) => page.category === category)
			.sort((a, b) => a.label.localeCompare(b.label, 'en'))
			.map(({ slug, label }) => ({ slug, label })),
	}));
}

/**
 * Fail the build when a page is in no sidebar group.
 *
 * @param {Array<{ items?: any[] }>} groups
 */
function assertNoOrphanPages(groups) {
	const listed = new Set();
	// The list of all nodes links to the page of each.
	const generatedDirectories = ['reference/nodes/'];
	const collect = (entries) => {
		for (const entry of entries) {
			if (entry.slug) listed.add(entry.slug);
			if (entry.autogenerate) generatedDirectories.push(`${entry.autogenerate.directory}/`);
			if (entry.items) collect(entry.items);
		}
	};
	collect(groups);

	const outsideAnyGroup = new Set(['index', '404']);
	const root = new URL('./src/content/docs/', import.meta.url);
	const orphans = [];
	const walk = (directory, prefix) => {
		for (const entry of readdirSync(directory, { withFileTypes: true })) {
			if (entry.isDirectory()) {
				walk(new URL(`${entry.name}/`, directory), `${prefix}${entry.name}/`);
				continue;
			}
			const match = /^(.*)\.(md|mdx)$/.exec(entry.name);
			if (!match) continue;
			const slug = `${prefix}${match[1]}`;
			if (outsideAnyGroup.has(slug) || listed.has(slug)) continue;
			if (generatedDirectories.some((dir) => slug.startsWith(dir))) continue;
			orphans.push(slug);
		}
	};
	walk(root, '');
	if (orphans.length > 0) {
		throw new Error(
			`These pages are in no sidebar group: ${orphans.join(', ')}. Add each to the sidebar in docs/astro.config.mjs.`,
		);
	}
}

export default defineConfig({
	site,
	base,

	// Starlight prefixes the links it generates with `base`, but leaves links
	// written in a page body alone, which would 404 on a subpath deployment. This
	// plugin closes that gap so a page can link to `/start/install/` and be right
	// wherever the site is served from. See plugins/base-links.mjs for why it is
	// registered here rather than as a Starlight plugin — the link validator
	// appends its own visitor after these, and that ordering is the point.
	//
	// Astro 7 made Sätteri the default Markdown processor, so this is a Sätteri
	// hast plugin, and so are the pictures of the editor, one for each theme
	// (plugins/pictures.mjs). The older `markdown.rehypePlugins` array is a different
	// pipeline that would have to be installed separately.
	markdown: {
		processor: satteri({ mdastPlugins: pictures.mdast, hastPlugins: [baseLinks(base), ...pictures.hast] }),
	},

	integrations: [
		starlight({
			title: 'KilasFlow',
			description:
				'An embeddable open-source workflow engine for APIs, AI agents, and SaaS products.',
			social: [
				{
					icon: 'github',
					label: 'GitHub',
					href: 'https://github.com/kilaslab/kilas-flow',
				},
			],

			// Every page's "Edit this page" link opens the page's source at the
			// commit CI builds from. Starlight appends the page's file path
			// relative to this project's root (src/content/docs/…), so the base
			// names the docs/ directory in the repository and nothing deeper.
			editLink: {
				baseUrl: 'https://github.com/kilaslab/kilas-flow/edit/main/docs',
			},

			// The site's own header, title, footer and theme button. Each file says
			// what it replaces and why.
			components: {
				Head: './src/components/Head.astro',
				ThemeProvider: './src/components/ThemeProvider.astro',
				ThemeSelect: './src/components/ThemeSelect.astro',
				SiteTitle: './src/components/SiteTitle.astro',
				Header: './src/components/Header.astro',
				Hero: './src/components/Hero.astro',
				PageTitle: './src/components/PageTitle.astro',
				Footer: './src/components/Footer.astro',
			},

			// The typefaces are the editor's, served from this site: Atkinson
			// Hyperlegible Next and Mono, SIL Open Font License 1.1 (the licence
			// texts are in public/licenses/).
			customCss: [
				'@fontsource-variable/atkinson-hyperlegible-next',
				'@fontsource-variable/atkinson-hyperlegible-mono',
				'./src/styles/kilasflow.css',
			],

			// Plain code blocks: one quiet surface, a file name where it helps, and
			// no drawing of a terminal window around a command.
			expressiveCode: {
				themes: [codeDark, codeLight],
				defaultProps: {
					overridesByLang: { 'sh,bash,shell,zsh,console,text,ini': { frame: 'code' } },
				},
				styleOverrides: {
					borderRadius: '0.625rem',
					borderColor: 'var(--site-line)',
					codeFontSize: '0.875rem',
					codeLineHeight: '1.7',
					codePaddingBlock: '1rem',
					codePaddingInline: '1.25rem',
					uiFontSize: '0.8125rem',
					focusBorder: 'var(--site-focus)',
					frames: {
						shadowColor: 'transparent',
						editorBackground: 'var(--site-code)',
						editorTabBarBackground: 'var(--site-code)',
						editorTabBarBorderBottomColor: 'var(--site-line)',
						editorTabBarBorderColor: 'var(--site-line)',
						editorActiveTabBackground: 'transparent',
						editorActiveTabForeground: 'var(--site-muted)',
						editorActiveTabBorderColor: 'transparent',
						editorActiveTabIndicatorTopColor: 'transparent',
						editorActiveTabIndicatorBottomColor: 'transparent',
					},
				},
			},

			sidebar,

			plugins: [
				// Coding agents are a first-class audience of this product — the
				// binary embeds a skills bundle and serves the same verbs over an
				// MCP server — so the site publishes itself to them too. This
				// plugin serves /llms.txt (a curated table of contents), and
				// /llms-full.txt with every page's body, per llmstxt.org. The
				// integrator path leads: a host's engineer lands on the start
				// track, the playbook and the three tracks' entry pages before
				// the operator material, and an agent reading the site gets the
				// same order.
				starlightLlmsTxt({
					// A drawing and a workflow's JSON say nothing in a text of every
					// page. The page has the link to the JSON.
					// Of a picture in two themes, one alt text is enough.
					customSelectors: { all: ['.template-flow', '.template-json', '.template-copy', 'img.shot.on-dark'] },
					promote: [
						'index*',
						'start/**',
						'guides/saas-playbook',
						'guides/embedding',
						'concepts/tenancy-and-embedding',
						'guides/trigger-workflows',
						'guides/get-notified',
						'guides/build-nodes-for-your-api',
					],
					details:
						'The documentation describes the system that exists on main — features not yet shipped are marked as such rather than omitted. Counts the prose quotes (node types, operations, credential types) are generated from the product by scripts/docs-facts and cannot drift.',
					optionalLinks: [
						{
							label: 'Workflow templates as JSON',
							url: `${site}${base}/templates.json`,
							description:
								'Every template of the library with what it does, the accounts it needs, its page and the address of its workflow JSON, which `kilasflow workflow create --file` takes.',
						},
						{
							label: 'Agent skills bundle',
							url: 'https://github.com/kilaslab/kilas-flow/tree/main/skills',
							description:
								'The skills embedded in the binary; `kilasflow skills install --target claude` (or codex, agents) installs them for a coding agent. `kilasflow mcp serve` exposes the same verbs over stdio, or over HTTP with `--http`.',
						},
					],
				}),
				// A later ticket renaming or moving a page must not be able to leave a
				// link pointing at nothing. This fails `astro build`, so the CI job
				// below catches it before a reader does. It runs on build only —
				// `astro dev` does not validate — which is why the Make target that
				// CI calls is the build and not the dev server.
				starlightLinksValidator({
					// The install page tells a reader to open http://localhost:5173 and
					// http://localhost:8080. Those are instructions to type into a
					// browser, not navigation within this site, and the reader who is
					// following along wants them clickable. Every other check stays on:
					// internal links, anchors and relative links are all still validated.
					errorOnLocalLinks: false,
				}),
			],
		}),
	],
});
