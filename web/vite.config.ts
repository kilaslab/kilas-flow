import { readFileSync } from 'node:fs';

import { paraglideVitePlugin } from '@inlang/paraglide-js';
import adapter from '@sveltejs/adapter-static';
import { sveltekit } from '@sveltejs/kit/vite';
import { vitePreprocess } from '@sveltejs/vite-plugin-svelte';
import tailwindcss from '@tailwindcss/vite';
import { configDefaults, defineConfig } from 'vitest/config';

// Vite's native config loader needs the extension. `allowImportingTsExtensions`
// would allow it, but orval reads that flag and writes `.ts` suffixes into
// every generated API client import, so the one import is excused instead.
// @ts-expect-error TS5097: a `.ts` import path
import { parseLatestRelease } from './src/lib/dashboard/changelog.ts';

// Production serves the API and the SPA from one origin. The dev proxy
// reproduces that, so application code can always use relative URLs and never
// needs to know which port the backend is on.
//
// Keep these prefixes in step with internal/api/server.go.
//
// /resume is the one that got missed, and its absence is invisible until it
// matters: the approval page POSTs to /resume/<token> to resume a waiting
// execution, and without the rule Vite answers the POST itself with the SPA
// document, so the page reports a successful request that resumed nothing.
// /form-waiting is the same kind of route: the later pages of a hosted form,
// which the SPA must never answer in the backend's place. So is /chat-widget,
// the script a hosted chat page loads: answered by the SPA, it is an HTML
// document the browser refuses to run as a module.
const backend = process.env.KILASFLOW_BACKEND_URL ?? 'http://127.0.0.1:8080';

// strictPort keeps the dev URL predictable: silently sliding to the next free
// port makes it ambiguous which server the browser is talking to. Set
// KILASFLOW_WEB_PORT when 5173 is taken by another project.
const port = Number(process.env.KILASFLOW_WEB_PORT ?? 5173);

const proxied = ['/api', '/webhook', '/endpoints', '/docs', '/resume', '/form-waiting', '/oauth', '/chat-widget', '/mcp', '/.well-known'];

// The /design/states harness (the VR-03 state matrix) ships only in dev and in
// builds made with KILASFLOW_DESIGN_HARNESS=1 (the e2e global setup). The flag
// is a build-time literal, so in a release build the route's load function is
// `if (false) { import(...) }` and Rollup drops the harness chunk entirely.
const designHarness = process.env.KILASFLOW_DESIGN_HARNESS === '1';

// The Help menu's "What's new" is the repository's CHANGELOG.md, read here so
// the entries are the ones this build was made from and web/ keeps no copy. A
// build without the file fails on this line instead of shipping an empty
// dialog; the Dockerfile copies the file beside web/ for that reason.
const changelog = parseLatestRelease(readFileSync(new URL('../CHANGELOG.md', import.meta.url), 'utf8'));

// Tests of what runs in a browser only, such as `$effect`: the others get Svelte's
// server build, where an effect does nothing.
const clientTests = 'src/**/*.client.test.ts';

export default defineConfig({
	define: {
		__KF_DESIGN_HARNESS__: JSON.stringify(designHarness),
		__KF_CHANGELOG__: JSON.stringify(changelog)
	},

	// The strategy is deliberately reduced to the base locale: `#lib/i18n`
	// owns the runtime locale by overriding the generated getLocale, so
	// paraglide's own detection must not be able to read navigator, a cookie,
	// a URL pattern or localStorage. With no urlPatterns the generated runtime
	// needs no URLPattern polyfill either.
	//
	// outdir is untracked on purpose — the generated runtime writes its own
	// `.gitignore` containing `*` — so `i18n:compile` runs before check and
	// test, and a fresh clone can resolve `#lib/paraglide/*`.
	plugins: [
		tailwindcss(),
		// SvelteKit 3 takes its configuration here; svelte.config.js is no
		// longer read. The editor is a single-page app served by the Go binary.
		// `fallback` emits an index.html that the Go SPA handler returns for any
		// unmatched route, so client-side routes survive a refresh or a deep
		// link.
		sveltekit({
			preprocess: vitePreprocess(),
			adapter: adapter({
				pages: 'build',
				assets: 'build',
				fallback: 'index.html',
				precompress: false,
				strict: false
			})
		}),
		paraglideVitePlugin({
			project: './project.inlang',
			outdir: './src/lib/paraglide',
			strategy: ['baseLocale'],
			emitTsDeclarations: true
		})
	],

	// Small modules that many pages share used to become a file each: the
	// workflow list asked for 85 of them, and a browser on HTTP/1.1 fetches six
	// at a time, so on a slow phone connection the round trips cost more than
	// the bytes. These groups are the files nearly every page needs; what only
	// a few pages share stays with them (minShareCount counts the pages). A
	// group also takes what its modules import, so the more specific groups
	// come first.
	environments: {
		client: {
			build: {
				rolldownOptions: {
					output: {
						codeSplitting: {
							groups: [
								// What starts the app, on its own: SvelteKit hands over the base and
								// the version here and only then loads the rest, which reads both as
								// it is evaluated. In one file with it the version was undefined, so
								// every error page took itself for an old build and reloaded for ever.
								{ name: 'boot', priority: 10, test: /@sveltejs[\\/]kit[\\/]src[\\/]runtime[\\/]client[\\/]payload\.js|vite[\\/]preload-helper/ },
								{ name: 'core', priority: 5, minShareCount: 2, test: /node_modules[\\/](svelte|@sveltejs[\\/]kit|devalue|esm-env|clsx|@tanstack|svelte-sonner)[\\/]|[\\/]lib[\\/](paraglide[\\/](runtime|registry)|i18n[\\/]locale|workflow-editor[\\/]workflow-input)/ },
								{ name: 'words', priority: 4, minShareCount: 4, test: /node_modules[\\/]@lucide[\\/]|virtual:paraglide|[\\/]workflow-editor[\\/]run-words/ },
								{ name: 'styles', priority: 4, minShareCount: 6, test: /node_modules[\\/](tailwind-merge|tailwind-variants)[\\/]|[\\/]components[\\/]ui[\\/]button[\\/]/ },
								{ name: 'overlay', priority: 3, minShareCount: 6, test: /node_modules[\\/](svelte-toolbelt|runed|tabbable|@floating-ui)[\\/]|[\\/]bits-ui[\\/]dist[\\/](internal|bits[\\/](utilities|dialog|menu|dropdown-menu))[\\/]|[\\/]components[\\/]ui[\\/](dialog|sheet|dropdown-menu)[\\/]/ },
								{ name: 'document', priority: 2, minShareCount: 6, test: /[\\/]lib[\\/](workflow-editor[\\/](document|node-visual|ports|brand-marks)|i18n[\\/]node-copy)/ },
								{ name: 'ui', priority: 1, minShareCount: 6, test: /[\\/]components[\\/]ui[\\/]select[\\/]/ },
								{ name: 'app', priority: 0, minShareCount: 6 }
							]
						}
					}
				}
			}
		}
	},

	test: {
		projects: [
			{ extends: true, test: { name: 'node', exclude: [...configDefaults.exclude, clientTests] } },
			{
				extends: true,
				resolve: { conditions: ['browser'] },
				test: { name: 'client', include: [clientTests], environment: './src/lib/testing/client-environment.ts' }
			}
		]
	},

	server: {
		port,
		strictPort: true,
		// A plain key matches by string prefix, so '/api' also took the SPA's
		// own /apis page and a reload there got the backend's build instead.
		// A key starting with ^ is a RegExp: each prefix matches only as a whole
		// path segment.
		proxy: Object.fromEntries(
			proxied.map((path) => [`^${path.replace(/\./g, '\\.')}(/|\\?|$)`, { target: backend, changeOrigin: true }])
		)
	}
});
