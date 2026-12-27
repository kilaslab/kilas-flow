import { existsSync, readFileSync } from 'node:fs';
import { join, dirname, resolve } from 'node:path';
import { fileURLToPath } from 'node:url';

import type { FrameLocator, Page } from '@playwright/test';

import type { Hunt } from './hunt';

const SDK = resolve(dirname(fileURLToPath(import.meta.url)), '..', '..', 'sdk', 'dist');

export interface Mount {
	kind: 'editor' | 'executions' | 'datastore';
	id: string;
	session: any;
	style?: string;
	options?: Record<string, unknown>;
}

/** A host's own page on the allowed origin, with the SDK as npm ships it. window.kf holds the mounts, window.events what they said. */
export async function hostPage(h: Hunt, mounts: Mount[], options: { page?: Page; css?: string; renew?: boolean; before?: string; after?: string } = {}): Promise<Page> {
	const page = options.page ?? h.page;
	const origin = h.stub.origin;
	const pages = ((globalThis as any).__customer ??= new Map());
	// Served by the stub: a page made up by page.route may not frame a local address.
	pages.set(new URL(origin).host, (path: string, response: any) => {
		const send = (type: string, body: string, status = 200) => { response.writeHead(status, { 'content-type': type }); response.end(body); };
		if (path.startsWith('sdk/')) {
			const file = join(SDK, path.slice(4));
			return existsSync(file) ? send('text/javascript', readFileSync(file, 'utf8')) : send('text/plain', 'no', 404);
		}
		const boxes = mounts.map((m, i) => `<div id="m${i}" style="${m.style ?? 'height:640px'}"></div>`).join('\n');
		send('text/html',
			`<!doctype html><html lang="en"><head><meta charset="utf-8"><meta name="viewport" content="width=device-width, initial-scale=1"><title>Customer app</title>
<style>body{margin:0;font:14px system-ui;background:#fff;color:#222}header{padding:10px 16px;border-bottom:1px solid #ddd}${options.css ?? ''}</style></head>
<body><header><b>Customer app</b> <input id="outside" placeholder="Search the app"> <button id="hostsave">Save</button></header>${options.before ?? ''}
${boxes}${options.after ?? ''}
<script type="module">
import { mountWorkflowEditor, mountExecutions, mountDatastore } from '/customer/sdk/browser.js';
const mounts = ${JSON.stringify(mounts)};
window.events = []; window.kf = []; window.asked = 0;
const make = { editor: mountWorkflowEditor, executions: mountExecutions, datastore: mountDatastore };
window.mount = (i, session) => {
	const m = mounts[i];
	window.kf[i] = make[m.kind]({ container: document.getElementById('m' + i), baseUrl: ${JSON.stringify(h.base)}, session: session ?? m.session, ...(m.options ?? {}),
		onEvent: async (e) => { window.events.push({ i, at: Math.round(performance.now()), ...e });
			if (${options.renew === true} && (e.type === 'session-expiring' || e.type === 'unauthorized') && window.newSession) { window.asked += 1; window.kf[i].setSession(await window.newSession(i)); } },
		onError: (error) => window.events.push({ i, type: 'HOST-ERROR', message: String(error) }) });
};
mounts.forEach((m, i) => window.mount(i));
</script></body></html>`
		);
	});
	return page;
}

export async function openHost(h: Hunt, mounts: Mount[], options: Parameters<typeof hostPage>[2] = {}): Promise<{ page: Page; frames: FrameLocator[] }> {
	const page = await hostPage(h, mounts, options);
	await page.goto(`${h.stub.origin}/customer/app`);
	const frames = mounts.map((_, i) => page.frameLocator(`#m${i} iframe`));
	return { page, frames };
}

export const ALL = ['workflow:read', 'workflow:write', 'workflow:run', 'workflow:publish', 'workflow:activate'];

export function mint(h: Hunt, body: Record<string, unknown>): Promise<any> {
	return h.api('POST', '/embed-sessions', { origin: h.stub.origin, ...(body.datastoreId ? { scopes: ['datastore:write'] } : { scopes: ALL }), ...body }, 201);
}

export const events = (page: Page) => page.evaluate(() => (window as any).events as any[]);
