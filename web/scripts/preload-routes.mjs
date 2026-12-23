// @ts-nocheck: a build script, run by node as it is.
/**
 * Writes into the built index.html which files each page needs, so a browser
 * asks for all of them while it reads the document.
 *
 * The document is the same for every address, so SvelteKit can only name the
 * files every page needs. The rest was found one level at a time: the start
 * file, then the app, then the layout, then the page. Every level is a round
 * trip, half a second each on a slow phone connection, spent on a blank page.
 *
 * Runs after `vite build`, on the manifest that build wrote. The script it
 * adds only ever adds <link rel="modulepreload">: a page it does not know, or
 * a wrong guess, loads the way it did before.
 */
import { readFile, writeFile } from 'node:fs/promises';
import { pathToFileURL } from 'node:url';

const ROUTES = 'src/routes';

/** The route files a page is drawn with: its layouts from the root down, then the page. */
export function filesOfRoute(page, known) {
	const folders = page.slice(0, page.lastIndexOf('/')).split('/');
	const files = [];
	for (let depth = ROUTES.split('/').length; depth <= folders.length; depth++) {
		const layout = `${folders.slice(0, depth).join('/')}/+layout.svelte`;
		if (known.has(layout)) files.push(layout);
	}
	return [...files, page];
}

/** The address a page answers, as the source of a regular expression. */
export function addressOf(page) {
	const parts = page
		.slice(ROUTES.length, page.lastIndexOf('/'))
		.split('/')
		.filter((part) => part && !/^\(.*\)$/.test(part))
		.map((part) => (/^\[.*\]$/.test(part) ? '[^/]+' : part));
	return `^/${parts.join('/')}/?$`;
}

/** Every built file `keys` need at once, not what they load later on. */
export function closure(manifest, keys) {
	const seen = new Set();
	const visit = (key) => {
		if (seen.has(key)) return;
		seen.add(key);
		for (const next of manifest[key].imports ?? []) visit(next);
	};
	keys.forEach(visit);
	return new Set([...seen].map((key) => manifest[key].file));
}

/**
 * The inline script: a list of files, and per page its address and the
 * numbers of its files in that list. `extra` are addresses that lead to a page
 * by a redirect.
 */
export function preloadScript(manifest, nodes, already, extra = {}) {
	const files = [];
	const routes = [];
	// SvelteKit builds every layout and page as an entry too; these two are the app.
	const app = Object.keys(manifest).filter((key) => /^entry\/(start|app)$/.test(manifest[key].name ?? ''));
	if (app.length !== 2) throw new Error('preload-routes: the start and app files are not in the manifest.');
	for (const page of nodes.keys()) {
		if (!page.endsWith('/+page.svelte')) continue;
		const keys = filesOfRoute(page, nodes).map((file) => nodes.get(file));
		const numbers = [...closure(manifest, [...app, ...keys])]
			.filter((file) => file.endsWith('.js') && !already.includes(file))
			.map((file) => (files.includes(file) ? files.indexOf(file) : files.push(file) - 1));
		routes.push([[addressOf(page), ...(extra[page] ?? [])].join('|'), numbers]);
	}
	return `<script>(function(f,r){for(var i=0;i<r.length;i++)if(new RegExp(r[i][0]).test(location.pathname)){r[i][1].forEach(function(n){var l=document.createElement('link');l.rel='modulepreload';l.href='/'+f[n];document.head.appendChild(l)});break}})(${JSON.stringify(files)},${JSON.stringify(routes)})</script>`;
}

/** Which route file each built node draws, from the modules SvelteKit generated for them. */
async function readNodes(manifest) {
	const nodes = new Map();
	for (const key of Object.keys(manifest)) {
		if (!/\/nodes\/\d+\.js$/.test(key)) continue;
		const route = (await readFile(key, 'utf8')).match(/default as component \} from "[./]*(src\/routes\/[^"]+)"/)?.[1];
		if (route) nodes.set(route, key);
	}
	return nodes;
}

/**
 * The files the start file needs at once. SvelteKit sets the app's version and
 * base in it and imports its client after that: a client that is evaluated
 * with it reads neither, takes every build for an old one and reloads each
 * error page for ever.
 */
export function filesOfStart(manifest) {
	return closure(manifest, Object.keys(manifest).filter((key) => /^entry\/start$/.test(manifest[key].name ?? '')));
}

async function main() {
	const manifest = JSON.parse(await readFile('.svelte-kit/output/client/.vite/manifest.json', 'utf8'));
	for (const file of filesOfStart(manifest)) {
		if ((await readFile(`build/${file}`, 'utf8')).includes('/version.json')) throw new Error(`preload-routes: ${file} holds SvelteKit's client and is loaded before the version is set; see the "boot" group in vite.config.ts.`);
	}
	const nodes = await readNodes(manifest);
	const list = `${ROUTES}/(dashboard)/app/workflows/+page.svelte`;
	if (!nodes.has(list)) throw new Error(`preload-routes: ${list} is not in the build; SvelteKit's output has changed, and so must this script.`);
	const html = await readFile('build/index.html', 'utf8');
	const script = preloadScript(manifest, nodes, html, { [list]: ['^/$', '^/app/?$'] });
	if (!html.includes('</head>')) throw new Error('preload-routes: build/index.html has no </head>.');
	await writeFile('build/index.html', html.replace('</head>', () => `\t${script}\n\t</head>`));
	console.log(`preload-routes: ${nodes.size} route files, ${script.length} bytes`);
}

if (process.argv[1] && import.meta.url === pathToFileURL(process.argv[1]).href) await main();
