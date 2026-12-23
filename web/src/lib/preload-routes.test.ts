import { describe, expect, it } from 'vitest';

// @ts-expect-error a build script, plain JavaScript
import { addressOf, closure, filesOfRoute, preloadScript } from '../../scripts/preload-routes.mjs';

const manifest = {
	start: { file: 'start.js', isEntry: true, imports: ['core'] },
	core: { file: 'core.js' },
	root: { file: 'root.js', imports: ['core'] },
	shell: { file: 'shell.js', imports: ['core', 'nav'] },
	nav: { file: 'nav.js', imports: ['shell'] },
	list: { file: 'list.js', imports: ['core'], dynamicImports: ['later'] },
	item: { file: 'item.js' },
	later: { file: 'later.js' },
	login: { file: 'login.js' }
};
const LIST = 'src/routes/(dashboard)/app/workflows/+page.svelte';
const nodes = new Map([
	['src/routes/+layout.svelte', 'root'],
	['src/routes/(dashboard)/+layout.svelte', 'shell'],
	[LIST, 'list'],
	['src/routes/(dashboard)/app/workflows/[id]/+page.svelte', 'item'],
	['src/routes/login/+page.svelte', 'login']
]);

/** What the script adds to a document opened at `pathname`. */
function preloaded(pathname: string): string[] {
	const added: string[] = [];
	const source = preloadScript(manifest, nodes, '<link href="/core.js">', { [LIST]: ['^/$'] }).replace(/^<script>|<\/script>$/g, '');
	const document = { createElement: () => ({}), head: { appendChild: (link: { rel: string; href: string }) => added.push(`${link.rel} ${link.href}`) } };
	new Function('location', 'document', source)({ pathname }, document);
	return added.sort();
}

describe('the files a page asks for from the document', () => {
	it('knows the layouts a page is drawn in', () => {
		expect(filesOfRoute(LIST, nodes)).toEqual(['src/routes/+layout.svelte', 'src/routes/(dashboard)/+layout.svelte', LIST]);
		expect(filesOfRoute('src/routes/login/+page.svelte', nodes)).toEqual(['src/routes/+layout.svelte', 'src/routes/login/+page.svelte']);
	});

	it('reads the address from the folders', () => {
		const item = new RegExp(addressOf('src/routes/(dashboard)/app/workflows/[id]/+page.svelte'));
		expect(item.test('/app/workflows/wf_1')).toBe(true);
		expect(item.test('/app/workflows')).toBe(false);
		expect(item.test('/app/workflows/wf_1/executions')).toBe(false);
	});

	it('follows imports in a circle once and leaves what is loaded later', () => {
		expect([...closure(manifest, ['shell', 'list'])].sort()).toEqual(['core.js', 'list.js', 'nav.js', 'shell.js']);
	});

	it('asks for a page and its layouts, and never twice for what the document names', () => {
		const list = ['modulepreload /list.js', 'modulepreload /nav.js', 'modulepreload /root.js', 'modulepreload /shell.js', 'modulepreload /start.js'];
		expect(preloaded('/app/workflows')).toEqual(list);
		expect(preloaded('/')).toEqual(list);
		expect(preloaded('/login')).toEqual(['modulepreload /login.js', 'modulepreload /root.js', 'modulepreload /start.js']);
		expect(preloaded('/no/such/page')).toEqual([]);
	});
});
